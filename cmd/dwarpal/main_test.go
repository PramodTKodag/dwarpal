package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// syncBuffer is a bytes.Buffer safe for a writer goroutine and a reader goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type result struct {
	err    error
	stdout string
	stderr string
}

func runCLI(t *testing.T, env map[string]string, args ...string) result {
	t.Helper()
	var stdout, stderr syncBuffer
	err := run(context.Background(), args, func(k string) string { return env[k] }, strings.NewReader(""), &stdout, &stderr)
	return result{err: err, stdout: stdout.String(), stderr: stderr.String()}
}

func TestVersionNeverLoadsConfig(t *testing.T) {
	r := runCLI(t, map[string]string{"DWARPAL_CONFIG": "/nonexistent/dwarpal.yaml"}, "version")
	if r.err != nil {
		t.Fatalf("version: %v", r.err)
	}
	if !regexp.MustCompile(`^dwarpal \S+ \(\S+, \S+\)\n$`).MatchString(r.stdout) {
		t.Fatalf("version output %q", r.stdout)
	}
}

func TestVersionLine(t *testing.T) {
	info := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "abc123"},
			{Key: "vcs.time", Value: "2026-12-08T10:00:00Z"},
		},
	}
	tests := []struct {
		name    string
		v, c, d string
		info    *debug.BuildInfo
		ok      bool
		want    string
	}{
		{"ldflags win", "1.2.3", "abc123", "2026-12-08T10:00:00Z", info, true, "dwarpal 1.2.3 (abc123, 2026-12-08T10:00:00Z)"},
		{"build info fallback", "dev", "", "", info, true, "dwarpal v0.1.0 (abc123, 2026-12-08T10:00:00Z)"},
		{"devel module", "dev", "", "", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, "dwarpal dev (unknown, unknown)"},
		{"no build info", "dev", "", "", nil, false, "dwarpal dev (unknown, unknown)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionLine(tt.v, tt.c, tt.d, tt.info, tt.ok); got != tt.want {
				t.Fatalf("versionLine = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUnknownCommandExitsOne(t *testing.T) {
	r := runCLI(t, nil, "frobnicate")
	if code(r.err) != 1 || !strings.HasPrefix(r.stderr, "dwarpal: ") {
		t.Fatalf("code %d, stderr %q", code(r.err), r.stderr)
	}
}

func TestGlobalFlagsParse(t *testing.T) {
	r := runCLI(t, nil, "--config", "x.yaml", "--log-level", "debug", "version")
	if r.err != nil {
		t.Fatalf("global flags: %v", r.err)
	}
}

// writeConfig writes a loopback config with a fresh data dir and returns its path and the data dir.
func writeConfig(t *testing.T) (path, dataDir string) {
	t.Helper()
	dir := t.TempDir()
	dataDir = filepath.Join(dir, "data")
	path = filepath.Join(dir, "dwarpal.yaml")
	body := "listen: 127.0.0.1:0\ndata_dir: " + dataDir + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, dataDir
}

func TestBadLogLevel(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	r := runCLI(t, nil, "--config", cfgPath, "--log-level", "loud", "serve")
	if r.err == nil || !strings.Contains(r.err.Error(), "--log-level") {
		t.Fatalf("err = %v", r.err)
	}
}

func TestServeStopsOnContextCancel(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"--config", cfgPath, "serve"}, func(string) string { return "" },
			strings.NewReader(""), &stdout, &stderr)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(stderr.String(), "dwarpal serving") {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("server did not start; stderr %q", stderr.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(stderr.String(), "no ingest token yet") {
		t.Errorf("missing no-token warning; stderr %q", stderr.String())
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func storedTokenHash(t *testing.T, dataDir string) [32]byte {
	t.Helper()
	st, err := store.Open(context.Background(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	h, err := st.IngestTokenHash(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

var tokenFormat = regexp.MustCompile(`^dwp_[A-Za-z0-9_-]{43}$`)

func TestTokenCreateAndRotate(t *testing.T) {
	cfgPath, dataDir := writeConfig(t)

	created := runCLI(t, nil, "--config", cfgPath, "token", "create")
	if created.err != nil {
		t.Fatalf("token create: %v (stderr %q)", created.err, created.stderr)
	}
	first := strings.TrimSpace(created.stdout)
	if !tokenFormat.MatchString(first) {
		t.Fatalf("token %q does not match %s", first, tokenFormat)
	}
	if strings.Contains(created.stderr, first) {
		t.Fatal("token leaked to stderr")
	}
	if storedTokenHash(t, dataDir) != ingest.HashToken(first) {
		t.Fatal("stored hash does not match printed token")
	}

	again := runCLI(t, nil, "--config", cfgPath, "token", "create")
	if !errors.Is(again.err, errTokenExists) {
		t.Fatalf("second create err = %v, want errTokenExists", again.err)
	}
	if code(again.err) != 1 || !strings.Contains(again.stderr, "token rotate") {
		t.Fatalf("second create: code %d, stderr %q", code(again.err), again.stderr)
	}
	if again.stdout != "" {
		t.Fatalf("refused create wrote to stdout: %q", again.stdout)
	}
	if storedTokenHash(t, dataDir) != ingest.HashToken(first) {
		t.Fatal("refused create changed the stored hash")
	}

	rotated := runCLI(t, nil, "--config", cfgPath, "token", "rotate")
	if rotated.err != nil {
		t.Fatalf("token rotate: %v", rotated.err)
	}
	second := strings.TrimSpace(rotated.stdout)
	if second == first || !tokenFormat.MatchString(second) {
		t.Fatalf("rotated token %q invalid or unchanged", second)
	}
	if storedTokenHash(t, dataDir) != ingest.HashToken(second) {
		t.Fatal("stored hash does not match rotated token")
	}
}

func TestTokenRotateAsFirstCommandCreatesTheToken(t *testing.T) {
	cfgPath, dataDir := writeConfig(t)
	r := runCLI(t, nil, "--config", cfgPath, "token", "rotate")
	if r.err != nil {
		t.Fatalf("token rotate with no token stored: %v (stderr %q)", r.err, r.stderr)
	}
	token := strings.TrimSpace(r.stdout)
	if !tokenFormat.MatchString(token) {
		t.Fatalf("token %q does not match %s", token, tokenFormat)
	}
	if storedTokenHash(t, dataDir) != ingest.HashToken(token) {
		t.Fatal("stored hash does not match printed token")
	}
}

func TestConfigFromEnvAndFlagPrecedence(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	env := map[string]string{"DWARPAL_CONFIG": cfgPath}
	if r := runCLI(t, env, "token", "create"); r.err != nil {
		t.Fatalf("token create via env: %v", r.err)
	}
	missing := filepath.Join(t.TempDir(), "absent.yaml")
	r := runCLI(t, env, "--config", missing, "token", "rotate")
	if r.err == nil || !strings.Contains(r.err.Error(), "absent.yaml") {
		t.Fatalf("flag must win over env; err = %v", r.err)
	}
}

func TestTokenStdoutIsOnlyTheToken(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	for _, sub := range []string{"create", "rotate"} {
		r := runCLI(t, nil, "--config", cfgPath, "token", sub)
		if r.err != nil {
			t.Fatalf("token %s: %v", sub, r.err)
		}
		token := strings.TrimSuffix(r.stdout, "\n")
		if !tokenFormat.MatchString(token) {
			t.Fatalf("token %s stdout is not exactly one token and a newline: %q", sub, r.stdout)
		}
		if strings.TrimSpace(r.stderr) == "" || strings.Contains(r.stderr, token) {
			t.Fatalf("token %s stderr must hold a reminder without the token: %q", sub, r.stderr)
		}
	}
}

func TestTokenRejectsArguments(t *testing.T) {
	cfgPath, dataDir := writeConfig(t)
	for _, sub := range []string{"create", "rotate"} {
		r := runCLI(t, nil, "--config", cfgPath, "token", sub, "dwp_supplied-by-mistake")
		if r.err == nil || r.stdout != "" {
			t.Fatalf("token %s with an argument: err %v, stdout %q", sub, r.err, r.stdout)
		}
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rejected arguments must not touch the data dir: %v", err)
	}
}

func TestNewTokenIsUniqueAndWellFormed(t *testing.T) {
	seen := make(map[string]struct{})
	for range 1000 {
		token := newToken()
		if !tokenFormat.MatchString(token) {
			t.Fatalf("token %q does not match %s", token, tokenFormat)
		}
		if _, dup := seen[token]; dup {
			t.Fatal("newToken repeated a token")
		}
		seen[token] = struct{}{}
	}
}

func TestTokenIsNeverStoredInPlaintext(t *testing.T) {
	cfgPath, dataDir := writeConfig(t)
	var tokens []string
	for _, sub := range []string{"create", "rotate"} {
		r := runCLI(t, nil, "--config", cfgPath, "token", sub)
		if r.err != nil {
			t.Fatalf("token %s: %v", sub, r.err)
		}
		tokens = append(tokens, strings.TrimSpace(r.stdout))
	}
	err := filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, token := range tokens {
			if bytes.Contains(body, []byte(token)) {
				t.Errorf("%s holds a plaintext token", filepath.Base(path))
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s mode %v is group or world accessible", filepath.Base(path), info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// ingestStatus posts an empty JSON body with the bearer token straight to the real ingest handler.
// An accepted token reaches payload decoding (400); a refused one is 401 before the body is read.
func ingestStatus(t *testing.T, h http.Handler, token string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, ingest.LogsPath, strings.NewReader(""))
	req.Host = "127.0.0.1:4318"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestRotateStopsTheOldTokenAtOnceWhileServing(t *testing.T) {
	ctx := context.Background()
	cfgPath, dataDir := writeConfig(t)
	first := strings.TrimSpace(runCLI(t, nil, "--config", cfgPath, "token", "create").stdout)

	// The handler holds its own Store, as a running `dwarpal serve` does.
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	h := ingest.NewHandler(config.Defaults(), st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if got := ingestStatus(t, h, first); got != http.StatusBadRequest {
		t.Fatalf("created token: status %d, want 400 (authenticated, empty payload)", got)
	}
	second := strings.TrimSpace(runCLI(t, nil, "--config", cfgPath, "token", "rotate").stdout)
	if got := ingestStatus(t, h, first); got != http.StatusUnauthorized {
		t.Fatalf("old token after rotate: status %d, want 401", got)
	}
	if got := ingestStatus(t, h, second); got != http.StatusBadRequest {
		t.Fatalf("new token after rotate: status %d, want 400 (authenticated, empty payload)", got)
	}
}

func TestTokenFailuresPrintNothingToStdout(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, dataDir string)
	}{
		{"data dir is a file", func(t *testing.T, dataDir string) {
			if err := os.WriteFile(dataDir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"data dir open to group and others", func(t *testing.T, dataDir string) {
			if err := os.Mkdir(dataDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dataDir, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		for _, sub := range []string{"create", "rotate"} {
			t.Run(tt.name+"/"+sub, func(t *testing.T) {
				cfgPath, dataDir := writeConfig(t)
				tt.setup(t, dataDir)
				r := runCLI(t, nil, "--config", cfgPath, "token", sub)
				if r.err == nil || code(r.err) != 1 {
					t.Fatalf("err = %v, want exit 1", r.err)
				}
				if r.stdout != "" {
					t.Fatalf("stdout must stay empty on failure: %q", r.stdout)
				}
				if strings.Contains(r.stderr, "dwp_") || strings.Contains(r.stderr, "Save this token") {
					t.Fatalf("failure stderr shows token material or the save reminder: %q", r.stderr)
				}
			})
		}
	}
}

// failingWriter stands for a closed pipe on stdout.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestTokenThatCannotBeWrittenIsReportedNotReminded(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	var stderr syncBuffer
	err := run(context.Background(), []string{"--config", cfgPath, "token", "create"},
		func(string) string { return "" }, strings.NewReader(""), failingWriter{}, &stderr)
	if err == nil || code(err) != 1 {
		t.Fatalf("err = %v, want exit 1", err)
	}
	if !strings.Contains(err.Error(), "token rotate") {
		t.Fatalf("error must say how to recover: %v", err)
	}
	if strings.Contains(stderr.String(), "Save this token") {
		t.Fatalf("reminder printed although the token was not delivered: %q", stderr.String())
	}
}

func TestConcurrentTokenCreateHasOneWinner(t *testing.T) {
	cfgPath, dataDir := writeConfig(t)
	// Open the store once so the concurrent runs race on the token, not on first-time migrations.
	if st, err := store.Open(context.Background(), dataDir); err != nil {
		t.Fatal(err)
	} else if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	const runs = 8
	results := make([]result, runs)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i] = runCLI(t, nil, "--config", cfgPath, "token", "create")
		}()
	}
	close(start)
	wg.Wait()

	winner := -1
	for i, r := range results {
		switch {
		case r.err == nil:
			if winner != -1 {
				t.Fatalf("runs %d and %d both created a token", winner, i)
			}
			winner = i
		case !errors.Is(r.err, errTokenExists):
			t.Fatalf("run %d err = %v, want nil or errTokenExists", i, r.err)
		case r.stdout != "":
			t.Fatalf("run %d lost the race but printed to stdout: %q", i, r.stdout)
		}
	}
	if winner == -1 {
		t.Fatal("no run created a token")
	}
	if storedTokenHash(t, dataDir) != ingest.HashToken(strings.TrimSpace(results[winner].stdout)) {
		t.Fatal("the stored hash does not belong to the token the winner printed")
	}
}

func TestConfigDefaultsToPerUserDir(t *testing.T) {
	env := map[string]string{"HOME": t.TempDir()}
	dirs, err := config.ResolveUserDirs(runtime.GOOS, func(k string) string { return env[k] })
	if errors.Is(err, config.ErrNoUserDirs) {
		t.Skip("no per-user directories on " + runtime.GOOS)
	}
	if err := os.MkdirAll(dirs.Config, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dirs.Config, config.ConfigFileName),
		"listen: 127.0.0.1:0\ndata_dir: "+filepath.Join(t.TempDir(), "data")+"\n")
	if r := runCLI(t, env, "token", "create"); r.err != nil {
		t.Fatalf("token create with the per-user config: %v", r.err)
	}
}

func TestConfigWithoutHomeOrFlagFails(t *testing.T) {
	r := runCLI(t, nil, "token", "create")
	if !errors.Is(r.err, config.ErrNoUserDirs) {
		t.Fatalf("err = %v, want ErrNoUserDirs", r.err)
	}
}

// testGlobals is a globals for an OS other than the host's; root has no --config flag set.
func testGlobals(goos string, env map[string]string) *globals {
	return &globals{goos: goos, getenv: func(k string) string { return env[k] }, root: &cobra.Command{},
		stdout: io.Discard, stderr: io.Discard}
}

func TestConfigFileOnWindowsNeedsExplicitPath(t *testing.T) {
	if _, err := config.ResolveUserDirs("windows", func(string) string { return "/home/a" }); !errors.Is(err, config.ErrNoUserDirs) {
		t.Fatalf("ResolveUserDirs(windows) = %v, want ErrNoUserDirs", err)
	}
	_, err := testGlobals("windows", map[string]string{"HOME": t.TempDir()}).configFile()
	if !errors.Is(err, config.ErrNoUserDirs) || !strings.Contains(err.Error(), "pass --config") {
		t.Fatalf("configFile on windows = %v, want ErrNoUserDirs telling the user to pass --config", err)
	}
	got, err := testGlobals("windows", map[string]string{configEnv: `C:\dwarpal\dwarpal.yaml`}).configFile()
	if err != nil || got != `C:\dwarpal\dwarpal.yaml` {
		t.Fatalf("configFile with DWARPAL_CONFIG on windows = %q, %v", got, err)
	}
}
