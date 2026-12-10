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
	if r.err == nil || !strings.Contains(r.err.Error(), `required flag(s) "repos" not set`) {
		t.Fatalf("err = %v, want cobra's missing --repos error", r.err)
	}
}

// With another job holding the lock, the real suggest step fails: the error keeps its cause
// under the report prefix and nothing is written into --out.
func TestReportSuggestLockedWrapsErrorAndWritesNothing(t *testing.T) {
	cfgPath, dataDir := writeSuggestConfig(t)
	appendPublicURL(t, cfgPath)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	opts := jobs.ExportOptions{Options: jobs.Options{Now: time.Now().UTC(), ReposDir: t.TempDir()}, OutDir: out}
	err = jobs.WithLock(dataDir, func() error {
		return runReport(context.Background(), cfg, opts, realReportSteps, io.Discard, slog.New(slog.DiscardHandler))
	})
	if !errors.Is(err, jobs.ErrLocked) || !strings.HasPrefix(err.Error(), "report: ") {
		t.Fatalf("runReport err = %v, want jobs.ErrLocked wrapped with %%w under report:", err)
	}
	if _, statErr := os.Stat(out); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatal("report wrote output after a failed step")
	}
}

func TestReportOffersNoWayToSkipReplay(t *testing.T) {
	cmd := newReportCmd(&globals{})
	for _, name := range []string{"skip-replay", "force", "no-replay"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("report must not offer --%s", name)
		}
	}
}

// stepRecorder builds reportSteps that record the order they run in; an error in
// fail, keyed by step name, makes that step fail.
type stepRecorder struct {
	calls []string
	dir   string
	fail  map[string]error
}

func (r *stepRecorder) steps() reportSteps {
	return reportSteps{
		suggest: func(context.Context, config.Config, jobs.Options, io.Writer, *slog.Logger) error {
			r.calls = append(r.calls, "suggest")
			return r.fail["suggest"]
		},
		replay: func(context.Context, config.Config, jobs.Options, string, io.Writer, *slog.Logger) error {
			r.calls = append(r.calls, "replay")
			return r.fail["replay"]
		},
		export: func(context.Context, config.Config, jobs.ExportOptions, io.Writer, *slog.Logger) (jobs.ExportResult, error) {
			r.calls = append(r.calls, "export")
			return jobs.ExportResult{Dir: r.dir}, r.fail["export"]
		},
	}
}

func runReportWith(r *stepRecorder) error {
	return runReport(context.Background(), config.Config{}, jobs.ExportOptions{}, r.steps(), io.Discard, slog.New(slog.DiscardHandler))
}

func TestReportRunsStepsInOrder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "diff.patch"), []byte("--- a\n+++ b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &stepRecorder{dir: dir}
	if err := runReportWith(r); err != nil {
		t.Fatalf("runReport: %v", err)
	}
	if got := strings.Join(r.calls, ","); got != "suggest,replay,export" {
		t.Fatalf("steps = %s, want suggest,replay,export", got)
	}
}

func TestReportFailedReplayStopsBeforeExportAndExitsTwo(t *testing.T) {
	r := &stepRecorder{fail: map[string]error{"replay": fmt.Errorf("%w: 1 calls", errReplayFailed)}}
	err := runReportWith(r)
	if !errors.Is(err, errReplayFailed) || code(err) != 2 {
		t.Fatalf("err = %v (code %d), want errReplayFailed and exit code 2", err, code(err))
	}
	if got := strings.Join(r.calls, ","); got != "suggest,replay" {
		t.Fatalf("steps = %s, want export not to run after a failed replay", got)
	}
}

func TestReportFailedSuggestStopsBeforeReplay(t *testing.T) {
	cause := errors.New("suggest broke")
	r := &stepRecorder{fail: map[string]error{"suggest": cause}}
	err := runReportWith(r)
	if !errors.Is(err, cause) || !strings.HasPrefix(err.Error(), "report: ") {
		t.Fatalf("err = %v, want the cause wrapped under report:", err)
	}
	if got := strings.Join(r.calls, ","); got != "suggest" {
		t.Fatalf("steps = %s, want replay and export not to run after a failed suggest", got)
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
