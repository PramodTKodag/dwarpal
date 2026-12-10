package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
)

func TestReportRunsSuggestReplayExport(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	appendPublicURL(t, cfg)
	reposDir := t.TempDir()
	writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", out)
	if r.err != nil {
		t.Fatalf("report: %v\n%s", r.err, r.stderr)
	}
	folder := exportFolder(t, out)
	for _, want := range []string{"Suggestion set ", "Result: PASSED", "wrote " + filepath.Join(folder, "report.md"), "--- ", "+++ "} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
}

// A solo install has ingest-token next to dwarpal.yaml; report uses it, so export's
// "No ingest token was given ... --ingest-token-file" warning never appears.
func TestReportUsesTokenFileNextToConfig(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	appendPublicURL(t, cfg)
	if err := writeFileAtomic(tokenFilePath(cfg), []byte(fileToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reposDir := t.TempDir()
	writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", filepath.Join(t.TempDir(), "out"))
	if r.err != nil {
		t.Fatalf("report: %v\n%s", r.err, r.stderr)
	}
	if out := r.stdout + r.stderr; strings.Contains(out, "No ingest token was given") || strings.Contains(out, fileToken) {
		t.Fatalf("report warned about a missing token or printed it:\n%s", out)
	}
}

func TestReportNeedsRepos(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	r := runCLI(t, nil, "--config", cfg, "report")
	if r.err == nil || !strings.Contains(r.err.Error(), "repos") {
		t.Fatalf("err = %v, want a missing --repos error", r.err)
	}
}

func TestReportWrapsStepErrorsAndStops(t *testing.T) {
	cfgPath, dataDir := writeSuggestConfig(t)
	appendPublicURL(t, cfgPath)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	opts := jobs.ExportOptions{Options: jobs.Options{Now: time.Now().UTC(), ReposDir: t.TempDir()}, OutDir: out}
	err = jobs.WithLock(dataDir, func() error { // another job holds the lock: suggest fails
		return runReport(context.Background(), cfg, opts, io.Discard, slog.New(slog.DiscardHandler))
	})
	if !errors.Is(err, jobs.ErrLocked) || !strings.HasPrefix(err.Error(), "report: ") {
		t.Fatalf("runReport err = %v, want jobs.ErrLocked wrapped with %%w under report:", err)
	}
	if _, statErr := os.Stat(out); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatal("report wrote output after a failed step")
	}
	// runReport wraps the replay step the same way, so a failed replay exits 2.
	if got := code(fmt.Errorf("report: %w", fmt.Errorf("%w: 1 calls", errReplayFailed))); got != 2 {
		t.Fatalf("code = %d, want 2", got)
	}
	cmd := newReportCmd(&globals{})
	for _, name := range []string{"skip-replay", "force", "no-replay"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("report must not offer --%s", name)
		}
	}
}

func TestPrintExportDiffErrorHidesPath(t *testing.T) {
	dir := t.TempDir() // holds no diff.patch
	err := printExportDiff(io.Discard, dir)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want the cause kept for errors.Is", err)
	}
	if strings.Contains(err.Error(), dir) {
		t.Fatalf("error carries a path: %v", err)
	}
}
