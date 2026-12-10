package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	soloJourneyTimeout = 10 * time.Second
	soloRepoFile       = "repos/github.com/acme/frontend/.claude/settings.json"
)

// allowedDoctorSidecars are the SQLite WAL files a read-only open may create next to either
// database while no server is running. Anything else doctor leaves behind is a bug.
var allowedDoctorSidecars = []string{"state.db-shm", "state.db-wal", "events.db-shm", "events.db-wal"}

// storedCallsLine matches doctor's OK events line. The zero-events warning reads "no tool calls
// stored yet", so a bare substring check would also pass with nothing stored.
var storedCallsLine = regexp.MustCompile(`(?m)^ok   events: [1-9]\d* tool calls stored,`)

// requireStoredEvents fails unless doctor's stdout shows an OK events line with a positive count.
func requireStoredEvents(t *testing.T, when, stdout string) {
	t.Helper()
	if !storedCallsLine.MatchString(stdout) || strings.Contains(stdout, "no tool calls stored") {
		t.Fatalf("doctor %s did not report stored events:\n%s", when, stdout)
	}
}

// freeLoopbackAddr returns a 127.0.0.1 address whose port was free a moment ago, so the journey
// never touches the default 4318.
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// dataDirFiles lists every entry under dir (relative, slash-separated) with its mode.
func dataDirFiles(t *testing.T, dir string) map[string]fs.FileMode {
	t.Helper()
	files := map[string]fs.FileMode{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = info.Mode().Perm()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestSoloJourney(t *testing.T) {
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatalf("init: %v\n%s", r.err, r.stderr)
	}
	// Move the server off 4318 so the test never collides with a real one.
	cfgPath := soloConfigPath(dirs)
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	addr := freeLoopbackAddr(t)
	if !strings.Contains(string(raw), "127.0.0.1:4318") {
		t.Fatal("init config does not carry the default listen address")
	}
	writeTestFile(t, cfgPath, strings.Replace(string(raw), "127.0.0.1:4318", addr, 1))

	if r := runCLI(t, env, "client", "setup", "--yes"); r.err != nil {
		t.Fatalf("client setup: %v\n%s", r.err, r.stderr)
	}
	settingsEnv, ok := readJSON(t, settingsPathIn(env))["env"].(map[string]any)
	if !ok {
		t.Fatal("client setup wrote no env block")
	}
	endpoint, _ := settingsEnv["OTEL_EXPORTER_OTLP_ENDPOINT"].(string)
	if endpoint != "http://"+addr {
		t.Fatalf("endpoint %q, want http://%s", endpoint, addr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*soloJourneyTimeout)
	defer cancel()
	serveCtx, stopServe := context.WithCancel(ctx)
	defer stopServe()
	var serveOut, serveErr syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- run(serveCtx, []string{"serve"}, func(k string) string { return env[k] }, strings.NewReader(""), &serveOut, &serveErr)
	}()
	stopped := false
	stopAndWait := func() error {
		stopped = true
		stopServe()
		select {
		case err := <-done:
			return err
		case <-time.After(soloJourneyTimeout):
			t.Fatal("serve did not stop after its context was cancelled")
			return nil
		}
	}
	defer func() {
		if !stopped {
			_ = stopAndWait()
		}
	}()

	deadline := time.Now().Add(soloJourneyTimeout)
	for runCLI(t, env, "healthcheck").err != nil {
		select {
		case err := <-done:
			stopped = true
			t.Fatalf("serve exited before it came up: %v\n%s", err, serveErr.String())
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("serve did not come up: %s", serveErr.String())
		}
	}

	// One event, sent exactly as Claude Code would: headers from the helper, body to the endpoint.
	tokenRun := runCLI(t, env, "client", "token")
	if tokenRun.err != nil {
		t.Fatalf("client token: %v", tokenRun.err)
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(tokenRun.stdout), &headers); err != nil || len(headers) == 0 {
		t.Fatalf("client token printed no header JSON (err %v)", err)
	}
	body, err := os.ReadFile(filepath.Join("..", "..", "testdata", "traces", "claude_code_tool_events.json"))
	if err != nil {
		t.Fatal(err)
	}
	post := func(payload []byte, withHeaders bool) int {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/v1/logs", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if withHeaders {
			for k, v := range headers {
				req.Header.Set(k, v)
			}
		}
		client := &http.Client{Timeout: soloJourneyTimeout}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("ingest request: %v", err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if status := post(body, false); status != http.StatusUnauthorized {
		t.Fatalf("ingest without the helper headers: status %d, want %d", status, http.StatusUnauthorized)
	}
	// The fixture holds one human-approved Bash call; the solo config learns from three. Send it
	// three times with distinct tool_use_ids, as three Claude Code sessions would.
	for _, prefix := range []string{"toolu_a", "toolu_b", "toolu_c"} {
		payload := bytes.ReplaceAll(body, []byte("toolu_0"), []byte(prefix))
		if status := post(payload, true); status != http.StatusOK {
			t.Fatalf("ingest with the helper headers: status %d, want %d", status, http.StatusOK)
		}
	}

	doctor := runCLI(t, env, "doctor")
	if doctor.err != nil || strings.Contains(doctor.stdout, "FAIL") {
		t.Fatalf("doctor with the server up failed (err %v):\n%s", doctor.err, doctor.stdout)
	}
	requireStoredEvents(t, "with the server up", doctor.stdout)

	reposDir := t.TempDir()
	writeCheckout(t, reposDir, "frontend", "git@github.com:acme/frontend.git")
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	r := runCLI(t, env, "report", "--repos", reposDir, "--out", out)
	if r.err != nil {
		t.Fatalf("report: %v\n%s\n%s", r.err, r.stdout, r.stderr)
	}
	files := readExportDir(t, out)
	token, err := readTokenFile(tokenFilePath(cfgPath))
	if err != nil {
		t.Fatalf("read the per-user ingest token: %v", err)
	}
	for path, content := range files {
		if strings.Contains(content, token) {
			t.Fatalf("export file %s holds the per-user ingest token", path)
		}
	}
	repoRules, ok := files[soloRepoFile]
	if !ok {
		t.Fatalf("export has no %s; files: %v", soloRepoFile, slices.Sorted(maps.Keys(files)))
	}
	if !strings.Contains(repoRules, "Bash(npm test *)") {
		t.Fatalf("learned repo rules lack the rule the ingested calls support:\n%s", repoRules)
	}
	if reportMD := files["report.md"]; !strings.Contains(reportMD, "Bash(npm test *)") || !strings.Contains(reportMD, "acme/frontend") {
		t.Fatalf("report.md does not list the learned rule and repo:\n%s", reportMD)
	}

	if err := stopAndWait(); err != nil {
		t.Fatalf("serve: %v\n%s", err, serveErr.String())
	}

	// With the server stopped, doctor opens the WAL database read-only and may create sidecars.
	before := dataDirFiles(t, dirs.Data)
	after := runCLI(t, env, "doctor")
	// The only expected failure is the server probe: the server is stopped on purpose.
	if !errors.Is(after.err, errDoctorFailed) {
		t.Fatalf("doctor with the server stopped: err %v, want %v", after.err, errDoctorFailed)
	}
	var failLines []string
	for line := range strings.SplitSeq(after.stdout, "\n") {
		if strings.HasPrefix(line, "FAIL ") {
			failLines = append(failLines, line)
		}
	}
	if len(failLines) != 1 || !strings.HasPrefix(failLines[0], "FAIL server:") {
		t.Fatalf("doctor with the server stopped: want exactly one FAIL, on server; got %q\n%s", failLines, after.stdout)
	}
	requireStoredEvents(t, "with the server stopped", after.stdout)
	for name, perm := range dataDirFiles(t, dirs.Data) {
		if _, existed := before[name]; existed {
			continue
		}
		if !slices.Contains(allowedDoctorSidecars, name) {
			t.Errorf("doctor created %q in the data dir", name)
			continue
		}
		t.Logf("doctor created sidecar %s (mode %v)", name, perm)
		if perm != 0o600 {
			t.Errorf("doctor-created sidecar %s has mode %v, want 0600", name, perm)
		}
	}
}
