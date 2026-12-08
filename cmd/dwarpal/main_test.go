package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"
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
