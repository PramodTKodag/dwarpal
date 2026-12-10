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

// Text of the export warnings the report tests look for, and the company file's path.
const (
	companyFilePath = "company/managed-settings.json"
	warnNoCompany   = "No existing company file was merged"
	warnNoToken     = "No ingest token was given"
	warnServer      = "Server-managed settings outrank MDM"
	warnBoundary    = "are not a security boundary"
	warnRepoRoot    = "Repo rules in .claude/settings.json apply only when"
)

// reportFixture is a suggest-ready config with public_url, a repos dir holding one checkout, and
// an --out path that does not exist yet.
func reportFixture(t *testing.T) (cfg, reposDir, out string) {
	t.Helper()
	cfg, _ = writeSuggestConfig(t)
	appendPublicURL(t, cfg)
	reposDir = t.TempDir()
	writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	return cfg, reposDir, filepath.Join(t.TempDir(), "dwarpal-out")
}

// A solo report writes the repo rules, report.md and diff.patch: no company file, and none of
// the warnings about it, on the terminal or in report.md. The two warnings that apply to repo
// rules stay.
func TestReportDefaultWritesNoCompanyFile(t *testing.T) {
	cfg, reposDir, out := reportFixture(t)
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", out)
	if r.err != nil {
		t.Fatalf("report: %v\n%s", r.err, r.stderr)
	}
	files := readExportDir(t, out)
	if _, ok := files[companyFilePath]; ok {
		t.Error("solo report wrote the company file")
	}
	for _, name := range []string{"diff.patch", "report.md"} {
		if _, ok := files[name]; !ok {
			t.Errorf("solo report wrote no %s", name)
		}
	}
	for _, gone := range []string{warnNoCompany, warnNoToken, warnServer} {
		if strings.Contains(r.stdout, gone) || strings.Contains(files["report.md"], gone) {
			t.Errorf("solo report still warns %q", gone)
		}
	}
	for _, kept := range []string{warnBoundary, warnRepoRoot} {
		if !strings.Contains(r.stdout, kept) || !strings.Contains(files["report.md"], kept) {
			t.Errorf("solo report lacks the warning %q", kept)
		}
	}
	if strings.Contains(r.stdout, companyFilePath) {
		t.Errorf("stdout names the company file:\n%s", r.stdout)
	}
}

// --company is the team opt-in: the company file and its warnings come back, as export writes them.
func TestReportCompanyFlagWritesCompanyFileWithWarnings(t *testing.T) {
	cfg, reposDir, out := reportFixture(t)
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", out, "--company")
	if r.err != nil {
		t.Fatalf("report --company: %v\n%s", r.err, r.stderr)
	}
	files := readExportDir(t, out)
	if !strings.Contains(files[companyFilePath], "OTEL_EXPORTER_OTLP_ENDPOINT") {
		t.Errorf("--company did not write the company file:\n%v", files)
	}
	for _, want := range []string{warnNoCompany, warnNoToken, warnServer, warnBoundary, warnRepoRoot} {
		if !strings.Contains(r.stdout, want) || !strings.Contains(files["report.md"], want) {
			t.Errorf("report --company lacks the warning %q", want)
		}
	}
}

// The token goes into the company file, so without --company it has nowhere to go: refuse before
// any job runs.
func TestReportIngestTokenFileWithoutCompanyIsRefused(t *testing.T) {
	cfg, reposDir, out := reportFixture(t)
	tokenFile := filepath.Join(t.TempDir(), "team-token")
	writeTestFile(t, tokenFile, fileToken+"\n")
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", out, "--ingest-token-file", tokenFile)
	if r.err == nil || r.err.Error() != "--ingest-token-file requires --company" {
		t.Fatalf("err = %v, want %q", r.err, "--ingest-token-file requires --company")
	}
	if code(r.err) != 1 {
		t.Errorf("exit code = %d, want 1", code(r.err))
	}
	if r.stdout != "" {
		t.Errorf("a job ran before the refusal:\n%s", r.stdout)
	}
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("--out exists after the refusal (stat err %v)", err)
	}
}

func TestReportOffersCompanyFlagOffByDefault(t *testing.T) {
	flag := newReportCmd(&globals{}).Flags().Lookup("company")
	if flag == nil || flag.DefValue != "false" {
		t.Fatalf("report --company = %+v, want a bool flag defaulting to false", flag)
	}
}

// A solo install has ingest-token next to dwarpal.yaml. Its plaintext lives only there: report
// must not copy it into the export unless --ingest-token-file is passed.
func TestReportDoesNotExportThePerUserToken(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	appendPublicURL(t, cfg)
	if err := writeFileAtomic(tokenFilePath(cfg), []byte(fileToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reposDir := t.TempDir()
	writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	out := filepath.Join(t.TempDir(), "out")
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", out)
	if r.err != nil {
		t.Fatalf("report: %v\n%s", r.err, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, fileToken) {
		t.Fatal("report printed the per-user ingest token")
	}
	for path, content := range readExportDir(t, out) {
		if strings.Contains(content, fileToken) {
			t.Errorf("export file %s holds the per-user ingest token", path)
		}
	}
}

// With --ingest-token-file the company file carries the header, as export does.
func TestReportExplicitTokenFileGoesIntoCompanyFile(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	appendPublicURL(t, cfg)
	tokenFile := filepath.Join(t.TempDir(), "team-token")
	writeTestFile(t, tokenFile, fileToken+"\n")
	reposDir := t.TempDir()
	writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	out := filepath.Join(t.TempDir(), "out")
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", out, "--company", "--ingest-token-file", tokenFile)
	if r.err != nil {
		t.Fatalf("report: %v\n%s", r.err, r.stderr)
	}
	if !strings.Contains(readExportDir(t, out)["company/managed-settings.json"], fileToken) {
		t.Fatal("company file lacks the token from --ingest-token-file")
	}
	if strings.Contains(r.stdout+r.stderr, fileToken) {
		t.Fatal("report printed the ingest token")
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

// The closing line is true for both modes: both write repo files to copy through a pull request.
func TestPrintExportDiffClosingLine(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "diff.patch"), []byte("--- a\n+++ b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := printExportDiff(&b, dir); err != nil {
		t.Fatal(err)
	}
	if want := "Review the files, then copy each repo file into its repository through a pull request.\n"; !strings.HasSuffix(b.String(), want) {
		t.Errorf("output %q does not end with %q", b.String(), want)
	}
}
