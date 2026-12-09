package main

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

const (
	e2eIngestToken = "dwp_e2e_export_token"
	e2eRepoFile    = "repos/github.com/acme/web/.claude/settings.json"
)

// writeCheckout creates <reposDir>/<name>/.git/config with an origin remote, the only part of a
// checkout that repo discovery reads.
func writeCheckout(t *testing.T, reposDir, name, url string) string {
	t.Helper()
	dir := filepath.Join(reposDir, name)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitConfig := "[remote \"origin\"]\n\turl = " + url + "\n"
	writeTestFile(t, filepath.Join(dir, ".git", "config"), gitConfig)
	return dir
}

// exportFolder returns the single export-* folder under out.
func exportFolder(t *testing.T, out string) string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(out, "export-*"))
	if err != nil || len(dirs) != 1 {
		t.Fatalf("export folders under %s = %v (err %v), want exactly one", out, dirs, err)
	}
	return dirs[0]
}

// readExportDir returns the files of the single export-* folder under out.
func readExportDir(t *testing.T, out string) map[string]string {
	t.Helper()
	dir := exportFolder(t, out)
	tree := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		tree[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// allowRules parses a settings file and returns its allow rules.
func allowRules(t *testing.T, settings string) []rules.Rule {
	t.Helper()
	set, err := rules.FromSettingsJSON([]byte(settings))
	if err != nil {
		t.Fatalf("settings file does not parse: %v\n%s", err, settings)
	}
	return set.Allow
}

// TestEndToEndSuggestReplayExport drives the real CLI path (run and code) from the basic trace:
// suggest, export refused before replay, replay, two identical exports, then a human deletes a
// learned rule from the repo file and a third export warns and does not add it back.
func TestEndToEndSuggestReplayExport(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	appendPublicURL(t, cfg)

	// web has a checkout with a human-written settings file; api has none.
	reposDir := t.TempDir()
	web := writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	humanSettings := `{"model": "sonnet", "permissions": {"allow": ["Bash(make build *)"]}}` + "\n"
	writeTestFile(t, filepath.Join(web, ".claude", "settings.json"), humanSettings)
	tokenFile := filepath.Join(t.TempDir(), "ingest-token")
	writeTestFile(t, tokenFile, e2eIngestToken+"\n")
	outs := []string{
		filepath.Join(t.TempDir(), "dwarpal-out"),
		filepath.Join(t.TempDir(), "dwarpal-out"),
		filepath.Join(t.TempDir(), "dwarpal-out"),
	}
	export := func(out string) result {
		return runCLI(t, nil, exportArgs(cfg, reposDir, out, "--ingest-token-file", tokenFile)...)
	}

	if r := runCLI(t, nil, "--config", cfg, "suggest", "--repos", reposDir); r.err != nil {
		t.Fatalf("suggest: %v\n%s", r.err, r.stderr)
	}

	r := export(outs[0])
	if !errors.Is(r.err, jobs.ErrReplayNotPassed) || code(r.err) != 2 {
		t.Fatalf("export before replay: err = %v, code %d; want ErrReplayNotPassed, 2", r.err, code(r.err))
	}
	if _, err := os.Stat(outs[0]); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("export before replay wrote output (stat err %v)", err)
	}

	r = runCLI(t, nil, "--config", cfg, "replay", "--repos", reposDir)
	if r.err != nil || !strings.Contains(r.stdout, "Result: PASSED") {
		t.Fatalf("replay: err %v\n%s", r.err, r.stdout)
	}

	// Two exports into two --out folders: same bytes, one export-* folder each.
	var first result
	for i, out := range outs[:2] {
		r := export(out)
		if r.err != nil || code(r.err) != 0 {
			t.Fatalf("export #%d: %v\n%s", i+1, r.err, r.stderr)
		}
		if i == 0 {
			first = r
		}
	}
	tree := readExportDir(t, outs[0])
	if diff := cmp.Diff(tree, readExportDir(t, outs[1])); diff != "" {
		t.Errorf("second export is not byte-identical (-first +second):\n%s", diff)
	}
	wantFiles := []string{"company/managed-settings.json", "diff.patch", "report.md", e2eRepoFile}
	if diff := cmp.Diff(wantFiles, slices.Sorted(maps.Keys(tree))); diff != "" {
		t.Fatalf("output files (-want +got):\n%s", diff)
	}

	// stdout: one wrote line per file, then the warnings; the token never appears.
	folder := exportFolder(t, outs[0])
	for _, f := range wantFiles {
		if want := "wrote " + filepath.Join(folder, filepath.FromSlash(f)) + "\n"; !strings.Contains(first.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, first.stdout)
		}
	}
	for _, want := range []string{"warning: ", "Repo `github.com/acme/api` has suggestions but no checkout"} {
		if !strings.Contains(first.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, first.stdout)
		}
	}
	requireNoRawUnsafeRunes(t, "stdout", first.stdout)
	if !strings.Contains(first.stderr, "export written") {
		t.Errorf("no summary log line on stderr:\n%s", first.stderr)
	}
	if strings.Contains(first.stdout+first.stderr, e2eIngestToken) {
		t.Error("ingest token leaked to the terminal")
	}
	for _, leaked := range []string{"github.com/acme", "npm run test"} {
		if strings.Contains(first.stderr, leaked) {
			t.Errorf("stderr leaks %q:\n%s", leaked, first.stderr)
		}
	}

	if !strings.HasPrefix(tree[e2eRepoFile], "{\n  \"model\": \"sonnet\",\n") {
		t.Errorf("repo file lost key order:\n%s", tree[e2eRepoFile])
	}
	humanRule := rules.Rule{Tool: "Bash", Specifier: "make build *"}
	statusRule := rules.Rule{Tool: "Bash", Specifier: "git status *"} // learned for web (suggest.golden)
	editRule := rules.Rule{Tool: "Edit", Specifier: "/src/**"}
	for _, want := range []rules.Rule{humanRule, statusRule, editRule} {
		if !slices.Contains(allowRules(t, tree[e2eRepoFile]), want) {
			t.Errorf("repo allow list lacks %v:\n%s", want, tree[e2eRepoFile])
		}
	}
	company := tree["company/managed-settings.json"]
	for _, want := range []string{
		`"Bash(npm run test *)"`,
		`"OTEL_EXPORTER_OTLP_ENDPOINT": "https://dwarpal.example.test"`,
		`"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer ` + e2eIngestToken + `"`,
	} {
		if !strings.Contains(company, want) {
			t.Errorf("company file lacks %s:\n%s", want, company)
		}
	}
	if strings.Contains(tree["diff.patch"], e2eIngestToken) {
		t.Error("ingest token leaked into diff.patch")
	}
	if !strings.Contains(tree["diff.patch"], "+++ b/"+e2eRepoFile) {
		t.Errorf("diff.patch lacks the repo diff:\n%s", tree["diff.patch"])
	}
	if !strings.Contains(tree["report.md"], "Repo `github.com/acme/api` has suggestions but no checkout") {
		t.Errorf("report.md does not list the undiscovered api repo:\n%s", tree["report.md"])
	}

	// The team merges the export without the Edit rule. The next export must say so and keep it out.
	adopted := `{"model": "sonnet", "permissions": {"allow": ["Bash(make build *)", "Bash(git status *)"]}}` + "\n"
	writeTestFile(t, filepath.Join(web, ".claude", "settings.json"), adopted)
	third := export(outs[2])
	if third.err != nil {
		t.Fatalf("export after human removal: %v\n%s", third.err, third.stderr)
	}
	if !strings.Contains(third.stdout, "a human removed the same rule after an earlier export") ||
		!strings.Contains(third.stdout, "Edit(/src/**)") {
		t.Errorf("stdout lacks the human-removed warning:\n%s", third.stdout)
	}
	thirdRepoFile := readExportDir(t, outs[2])[e2eRepoFile]
	if got := allowRules(t, thirdRepoFile); slices.Contains(got, editRule) || !slices.Contains(got, statusRule) {
		t.Errorf("third export allow list = %v, want git status kept and Edit(/src/**) not re-added", got)
	}
}
