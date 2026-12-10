package ingest

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/redact"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const testToken = "dwp_test-token-0123456789abcdefghijklmnopqrstuv"

type fixture struct {
	store    *store.Store
	dataDir  string
	handler  http.Handler
	logs     *bytes.Buffer
	redactor *redact.Redactor
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixtureWithoutToken(t)
	if err := f.store.SetIngestTokenHash(context.Background(), HashToken(testToken)); err != nil {
		t.Fatal(err)
	}
	return f
}

// newFixtureWithoutToken is a handler over a store where no ingest token was ever created.
func newFixtureWithoutToken(t *testing.T) *fixture {
	t.Helper()
	return newFixtureFor(t, config.Defaults())
}

// newFixtureFor is a handler built from cfg over a store with no ingest token. Callers that
// need the token create it, as newFixture does.
func newFixtureFor(t *testing.T, cfg config.Config) *fixture {
	t.Helper()
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := redact.New(key)
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return &fixture{store: st, dataDir: dataDir, handler: NewHandler(cfg, st, r, logger), logs: logs, redactor: r}
}

// newLoopbackRequest is httptest.NewRequest with the Host a local exporter sends. httptest's
// default Host, example.com, is refused with 421.
func newLoopbackRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "127.0.0.1:4318"
	return req
}

func (f *fixture) post(t *testing.T, token, contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := newLoopbackRequest(http.MethodPost, LogsPath, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f *fixture) calls(t *testing.T) []toolcall.Call {
	t.Helper()
	var out []toolcall.Call
	for c, err := range f.store.CallsSince(context.Background(), time.Time{}) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func TestHandlerStoresRedactedCalls(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, testToken, "application/json", readFixture(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Body.String(); got != "{}" {
		t.Errorf("body = %q, want {}", got)
	}
	user, _ := f.redactor.Redact(redact.Event{Attributes: map[string]string{
		"event.name": "tool_result", "tool_use_id": "x", "user.email": "riya@acme.example",
	}})
	want := []toolcall.Call{
		{
			ToolUseID: "toolu_01", OccurredAt: time.Unix(0, 1796202000000000000).UTC(), UserKey: user.UserKey,
			SessionID: "sess-1", Repo: "github.com/acme/frontend", ToolName: "Bash", Command: "npm test",
			Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceUserTemporary, PermissionMode: "default",
		},
		{
			ToolUseID: "toolu_02", OccurredAt: time.Unix(0, 1796202005000000000).UTC(), UserKey: user.UserKey,
			SessionID: "sess-1", Repo: "github.com/acme/frontend", ToolName: "Edit",
			FilePath: "/Users/riya/src/frontend/src/app.ts", RepoPath: "src/app.ts",
			Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceConfig,
		},
		{
			ToolUseID: "toolu_03", OccurredAt: time.Unix(0, 1796202007000000000).UTC(), UserKey: user.UserKey,
			SessionID: "sess-1", Repo: "github.com/acme/frontend", ToolName: "Read",
			Decision: toolcall.DecisionReject, DecisionSource: toolcall.SourceUserReject,
		},
	}
	if diff := cmp.Diff(want, f.calls(t)); diff != "" {
		t.Fatalf("stored calls mismatch (-want +got):\n%s", diff)
	}
}

func TestHandlerProtobufSuccessBody(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, testToken, "application/x-protobuf", protoPayload(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("protobuf success body = %q, want empty", rec.Body.Bytes())
	}
}

func TestHandlerStatuses(t *testing.T) {
	f := newFixture(t)
	fixtureBody := readFixture(t)
	tests := []struct {
		name        string
		method      string
		token       string
		contentType string
		body        []byte
		want        int
	}{
		{"no token", http.MethodPost, "", "application/json", fixtureBody, http.StatusUnauthorized},
		{"wrong token", http.MethodPost, "dwp_wrong", "application/json", fixtureBody, http.StatusUnauthorized},
		{"get", http.MethodGet, testToken, "application/json", nil, http.StatusMethodNotAllowed},
		{"bad media type", http.MethodPost, testToken, "text/plain", fixtureBody, http.StatusUnsupportedMediaType},
		{"malformed", http.MethodPost, testToken, "application/json", []byte("{"), http.StatusBadRequest},
		{"too large", http.MethodPost, testToken, "application/json", bytes.Repeat([]byte{' '}, MaxBodyBytes+1), http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newLoopbackRequest(tt.method, LogsPath, bytes.NewReader(tt.body))
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			req.Header.Set("Content-Type", tt.contentType)
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("rejected requests stored %d calls", len(got))
	}
}

func TestHandlerUnauthorizedWhenNoTokenCreated(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	r, err := redact.New(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(config.Defaults(), st, r, slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := newLoopbackRequest(http.MethodPost, LogsPath, bytes.NewReader(readFixture(t)))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestHandlerStoreFailureIs503(t *testing.T) {
	f := newFixture(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	rec := f.post(t, testToken, "application/json", readFixture(t))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestHealthz(t *testing.T) {
	f := newFixture(t)
	get := func(method string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, newLoopbackRequest(method, HealthPath, nil))
		return rec
	}

	rec := get(http.MethodGet)
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("GET healthz without auth = %d %q, want 200 \"ok\\n\"", rec.Code, rec.Body.String())
	}
	if rec := get(http.MethodHead); rec.Code != http.StatusOK {
		t.Fatalf("HEAD healthz = %d, want 200", rec.Code)
	}
	if rec := get(http.MethodPost); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST healthz = %d, want 405", rec.Code)
	}

	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	rec = get(http.MethodGet)
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != "Service Unavailable\n" {
		t.Fatalf("GET healthz on closed store = %d %q, want 503 with status text only", rec.Code, rec.Body.String())
	}
}
