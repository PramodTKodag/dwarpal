package main

import (
	"bytes"
	"context"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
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
