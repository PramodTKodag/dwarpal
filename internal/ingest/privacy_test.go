package ingest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Privacy canaries (ADR 0007): none of these may reach the database files, the logs or a
// response body. The session id canary is free text, which the keep-list refuses as an identifier.
const (
	canarySecret    = "ghp_CANARYsecret0123456789abcdefghijklmn"
	canaryEmail     = "canary.person@acme.example"
	canaryContent   = "CANARY_FILE_BODY_51b7"
	canaryURLPath   = "canary-private-path-3e9d"
	canarySession   = "canary session text 77aa"
	canaryExtraAttr = "CANARY_UNLISTED_ATTRIBUTE_88c1"
	wrongToken      = "dwp_wrong-token-canary-5d2f"
	// canaryRepoCredential sits in the userinfo of a repository URL attribute. It matches no token
	// pattern, so only the credential stripping in toolcall keeps it out of the stored repo key.
	canaryRepoCredential = "canary-repo-credential-9c4e"
	credentialedRepoID   = "toolu_credentialed_repo"
)

func canaryAttr(k, v string) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"stringValue": v}}
}

func canaryPayload(t *testing.T) []byte {
	t.Helper()
	// Every record carries the free-text canaries in attributes that are not on the keep-list.
	record := func(id, tool, session string, extra ...map[string]any) map[string]any {
		attrs := []map[string]any{
			canaryAttr("event.name", "tool_result"), canaryAttr("tool_use_id", id), canaryAttr("tool_name", tool),
			canaryAttr("decision_type", "accept"), canaryAttr("decision_source", "config"),
			canaryAttr("session.id", session),
			canaryAttr("custom.note", canaryExtraAttr), canaryAttr("organization.id", canaryContent),
			canaryAttr("terminal.type", canaryURLPath), canaryAttr("error", canaryEmail),
		}
		return map[string]any{"timeUnixNano": "1796202000000000000", "attributes": append(attrs, extra...)}
	}
	payload := map[string]any{"resourceLogs": []any{map[string]any{
		"resource": map[string]any{"attributes": []any{
			canaryAttr("user.email", canaryEmail),
			canaryAttr("host.name", canaryExtraAttr),
			canaryAttr("vcs.repository.url.full", "https://github.com/acme/frontend"),
		}},
		"scopeLogs": []any{map[string]any{"logRecords": []any{
			record("toolu_bash", "Bash", "sess-canary",
				canaryAttr("tool_parameters", `{"full_command":"GH_TOKEN=`+canarySecret+` gh pr list --author `+canaryEmail+`"}`)),
			record("toolu_edit", "Edit", "sess-canary",
				canaryAttr("tool_input", `{"file_path":"/Users/x/frontend/a.ts","old_string":"`+canaryContent+`","new_string":"`+canaryContent+`"}`)),
			record("toolu_write", "Write", "sess-canary",
				canaryAttr("tool_input", `{"file_path":"/Users/x/frontend/b.ts","content":"`+canaryContent+`"}`)),
			record("toolu_fetch", "WebFetch", "sess-canary",
				canaryAttr("tool_input", `{"url":"https://docs.acme.example/`+canaryURLPath+`?key=`+canarySecret+`"}`)),
			record("toolu_junk", "Bash", "sess-canary", canaryAttr("prompt", canaryContent), canaryAttr("user.email", canaryEmail)),
			record("toolu_session", "Read", canarySession),
			record(canarySecret, "Read", canarySecret),
			map[string]any{"timeUnixNano": "1796202000000000000", "attributes": []map[string]any{
				canaryAttr("event.name", "user_prompt"), canaryAttr("prompt", canaryContent), canaryAttr("user.email", canaryEmail),
			}},
		}}},
	}, map[string]any{
		"resource": map[string]any{"attributes": []any{
			canaryAttr("vcs.repository.url.full", "https://x-access-token:"+canaryRepoCredential+"@github.com/acme/frontend"),
		}},
		"scopeLogs": []any{map[string]any{"logRecords": []any{
			record(credentialedRepoID, "Read", "sess-canary"),
		}}},
	}}}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func canaryProtobuf(t *testing.T, jsonBody []byte) []byte {
	t.Helper()
	var data logspb.LogsData
	if err := protojson.Unmarshal(jsonBody, &data); err != nil {
		t.Fatal(err)
	}
	b, err := proto.Marshal(&data)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// canaryRequest is one request of the privacy run: every sent body carries the canaries.
type canaryRequest struct {
	name        string
	target      string
	token       string
	contentType string
	encoding    string
	body        []byte
	wantStatus  int
}

func canaryRequests(t *testing.T) []canaryRequest {
	t.Helper()
	body := canaryPayload(t)
	protoBody := canaryProtobuf(t, body)
	oversized := append([]byte(`{"a":"`+canarySecret+canaryEmail+canaryContent+`"}`), bytes.Repeat([]byte{' '}, MaxBodyBytes)...)
	return []canaryRequest{
		{"good json", LogsPath, testToken, "application/json", "", body, http.StatusOK},
		{"good protobuf", LogsPath, testToken, "application/x-protobuf", "", protoBody, http.StatusOK},
		{"good gzip json", LogsPath, testToken, "application/json", "gzip", gzipped(t, body), http.StatusOK},
		{"wrong token", LogsPath, wrongToken, "application/json", "", body, http.StatusUnauthorized},
		{"no token", LogsPath, "", "application/json", "", body, http.StatusUnauthorized},
		{"token in query", LogsPath + "?token=" + wrongToken + "&email=" + canaryEmail, "", "application/json", "", body, http.StatusUnauthorized},
		{"wrong content type", LogsPath, testToken, "text/plain", "", body, http.StatusUnsupportedMediaType},
		{"wrong content encoding", LogsPath, testToken, "application/json", "br", body, http.StatusUnsupportedMediaType},
		{"truncated json", LogsPath, testToken, "application/json", "", body[:len(body)/2], http.StatusBadRequest},
		{"truncated protobuf", LogsPath, testToken, "application/x-protobuf", "", protoBody[:len(protoBody)/2], http.StatusBadRequest},
		{"truncated gzip", LogsPath, testToken, "application/json", "gzip", gzipped(t, body)[:40], http.StatusBadRequest},
		{"oversized", LogsPath, testToken, "application/json", "", oversized, http.StatusRequestEntityTooLarge},
		{"unknown path", "/v1/logs/" + canaryURLPath, testToken, "application/json", "", body, http.StatusNotFound},
	}
}

// dataDirSnapshot returns the raw bytes of every file in the data dir and their names, so the
// scan covers the -wal and -shm files too, not only the tables.
func dataDirSnapshot(t *testing.T, dir string) (data []byte, files map[string]int64) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files = map[string]int64{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = int64(len(b))
		data = append(data, b...)
	}
	return data, files
}

// allowedLogKeys are the only attributes a log record may carry besides the slog built-ins.
var allowedLogKeys = map[string]bool{
	"time": true, "level": true, "msg": true,
	"status": true, "events": true, "calls": true, "skipped": true, "clamped": true, "busy": true, "reason": true,
}

func TestPrivacyCanariesNeverPersistOrLeak(t *testing.T) {
	f := newFixture(t)
	var responses bytes.Buffer
	for _, req := range canaryRequests(t) {
		httpReq := httptest.NewRequest(http.MethodPost, req.target, bytes.NewReader(req.body))
		if req.token != "" {
			httpReq.Header.Set("Authorization", "Bearer "+req.token)
		}
		httpReq.Header.Set("Content-Type", req.contentType)
		if req.encoding != "" {
			httpReq.Header.Set("Content-Encoding", req.encoding)
		}
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, httpReq)
		if rec.Code != req.wantStatus {
			t.Errorf("%s: status = %d, want %d", req.name, rec.Code, req.wantStatus)
		}
		responses.Write(rec.Body.Bytes())
		for k, v := range rec.Header() {
			responses.WriteString(k + ": " + strings.Join(v, ",") + "\n")
		}
	}
	calls := f.calls(t)
	if len(calls) != 7 {
		t.Fatalf("stored %d calls, want 7", len(calls))
	}
	// The credentialed repository URL must still resolve to a repo key, without its credential.
	var credentialedRepo string
	for _, c := range calls {
		if c.ToolUseID == credentialedRepoID {
			credentialedRepo = c.Repo
		}
	}
	if credentialedRepo != "github.com/acme/frontend" {
		t.Errorf("credentialed repository url stored as repo %q, want github.com/acme/frontend", credentialedRepo)
	}

	// Scan while the write-ahead log still holds recent writes, then again after Close has
	// checkpointed them into the main files.
	live, liveFiles := dataDirSnapshot(t, f.dataDir)
	if liveFiles["events.db-wal"] == 0 {
		t.Fatalf("no write-ahead log bytes before close (files: %v): the live scan would miss the WAL", liveFiles)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	closed, _ := dataDirSnapshot(t, f.dataDir)

	sinks := map[string][]byte{
		"database files (live, with wal)": live,
		"database files (closed)":         closed,
		"logs":                            f.logs.Bytes(),
		"responses":                       responses.Bytes(),
	}
	secrets := []string{canarySecret, canaryEmail, canaryContent, canaryURLPath, canarySession, canaryExtraAttr, canaryRepoCredential, testToken, wrongToken}
	for sink, data := range sinks {
		if len(data) == 0 {
			t.Errorf("%s are empty; the scan reads nothing", sink)
		}
		for _, canary := range secrets {
			if bytes.Contains(data, []byte(canary)) {
				t.Errorf("%s contain canary %q", sink, canary)
			}
		}
	}
	for _, name := range []string{"database files (live, with wal)", "database files (closed)"} {
		if !bytes.Contains(sinks[name], []byte("gh pr list")) {
			t.Errorf("%s lack the masked command; the canary check may be reading the wrong files", name)
		}
	}
	for _, line := range logLines(t, f.logs) {
		for key := range line {
			if !allowedLogKeys[key] {
				t.Errorf("log record carries unexpected key %q: %v", key, line)
			}
		}
	}
}
