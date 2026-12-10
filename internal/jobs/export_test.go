package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const frontendSettingsPath = "repos/github.com/acme/frontend/.claude/settings.json"

// removedWarning is the start of the warning for a suggestion dropped as human-removed.
const removedWarning = "was not exported: a human removed the same rule"

// exportFixture returns a store and config, a repos dir with a frontend checkout that already
// has a human-written settings file, and an output path that does not exist yet.
func exportFixture(t *testing.T) (st *store.Store, cfg config.Config, reposDir, out string) {
	t.Helper()
	st, cfg = jobFixture(t)
	reposDir = t.TempDir()
	fe := checkout(t, reposDir, "frontend", "https://github.com/acme/frontend.git")
	writeFile(t, filepath.Join(fe, ".claude", "settings.json"),
		`{"model": "sonnet", "permissions": {"allow": ["Bash(make build *)"]}}`+"\n")
	out = filepath.Join(t.TempDir(), "dwarpal-out")
	return st, cfg, reposDir, out
}

func renderTree(tree map[string]string) []byte {
	var b bytes.Buffer
	for _, path := range slices.Sorted(maps.Keys(tree)) {
		fmt.Fprintf(&b, "=== %s ===\n%s", path, tree[path])
	}
	return b.Bytes()
}

// requireNoOutput fails if out exists or an export was recorded.
func requireNoOutput(t *testing.T, st *store.Store, out string) {
	t.Helper()
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("output written despite refusal (stat err %v)", err)
	}
	if _, err := st.LatestExport(t.Context()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("export recorded despite refusal (err %v)", err)
	}
}

func TestExportWritesTreeByteIdenticalOnRerun(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := exportFixture(t)
	setID := saveSet(t, st,
		suggestion("c1", companyAllow("git status *")),
		suggestion("f1", repoAllow(frontendRepo, "npm test *")),
		suggestion("b1", repoAllow(backendRepo, "go test *")),
	)
	passReplay(t, st, setID)
	opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IncludeCompany: true}

	res, err := Export(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if want := filepath.Join(out, "export-20261208T120000Z"); res.Dir != want {
		t.Errorf("Dir = %s, want %s", res.Dir, want)
	}
	wantFiles := []string{"company/managed-settings.json", "diff.patch", "report.md", frontendSettingsPath}
	if diff := cmp.Diff(wantFiles, res.Files); diff != "" {
		t.Errorf("Files (-want +got):\n%s", diff)
	}
	for _, want := range []string{"Repo `github.com/acme/backend` has suggestions but no checkout", "No existing company file was merged"} {
		if !hasWarning(res.Warnings, want) {
			t.Errorf("no %q warning in %q", want, res.Warnings)
		}
	}

	first := readTree(t, res.Dir)
	wantRepo := `{
  "model": "sonnet",
  "permissions": {
    "allow": [
      "Bash(make build *)",
      "Bash(npm test *)"
    ]
  }
}
`
	if diff := cmp.Diff(wantRepo, first[frontendSettingsPath]); diff != "" {
		t.Errorf("frontend settings (-want +got):\n%s", diff)
	}
	if strings.Contains(first["report.md"], "go test") {
		t.Errorf("report.md lists the unexported backend rule:\n%s", first["report.md"])
	}
	checkGolden(t, "export_tree.golden", renderTree(first))

	// A second run a second later writes a second folder with the same bytes and keeps the first.
	opts.Now = jobNow.Add(time.Second)
	again, err := Export(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("second Export: %v", err)
	}
	if again.Dir == res.Dir {
		t.Fatalf("second export reused %s", res.Dir)
	}
	if diff := cmp.Diff(first, readTree(t, again.Dir)); diff != "" {
		t.Errorf("second export is not byte-identical (-first +second):\n%s", diff)
	}
	if diff := cmp.Diff(first, readTree(t, res.Dir)); diff != "" {
		t.Errorf("second export changed the first folder (-before +after):\n%s", diff)
	}

	rec, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	written := map[string][]byte{}
	for path, content := range first {
		written[path] = []byte(content)
	}
	if rec.SetID != setID || !rec.CreatedAt.Equal(opts.Now) || rec.ContentSHA != contentSHA(written) {
		t.Errorf("export record = %+v; want set %d, created %v, sha %s", rec, setID, opts.Now, contentSHA(written))
	}
	wantExported := rules.Layers{}.Add(companyAllow("git status *")).Add(repoAllow(frontendRepo, "npm test *"))
	if diff := cmp.Diff(wantExported, rec.Exported, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("recorded rules (-want +got):\n%s", diff)
	}
}

// A solo export (IncludeCompany false) writes the repo files, diff.patch and report.md, and
// none of the company file or the warnings about it. The deny list still takes part in the
// fresh replay: it is just not written to a file.
func TestExportWithoutCompanyWritesOnlyRepoFiles(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st,
		suggestion("f1", repoAllow(frontendRepo, "npm test *")),
		suggestion("b1", repoAllow(backendRepo, "go test *")),
	))
	res, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"diff.patch", "report.md", frontendSettingsPath}, res.Files); diff != "" {
		t.Errorf("Files (-want +got):\n%s", diff)
	}
	tree := readTree(t, res.Dir)
	if _, ok := tree[companyOutPath]; ok {
		t.Error("solo export wrote the company file")
	}
	for _, text := range []string{"company/managed-settings.json", "OTEL_EXPORTER_OTLP"} {
		if strings.Contains(tree[diffOutPath], text) {
			t.Errorf("diff.patch mentions %q:\n%s", text, tree[diffOutPath])
		}
	}
	for _, gone := range []string{"No existing company file was merged", "No ingest token was given", "Server-managed settings"} {
		if hasWarning(res.Warnings, gone) || strings.Contains(tree[reportOutPath], gone) {
			t.Errorf("solo export warns %q: %q", gone, res.Warnings)
		}
	}
	wantWarnings := []string{
		"Repo `github.com/acme/backend` has suggestions but no checkout under --repos; its rules were not exported.",
		"Claude Code permission rules for Bash, Read and Edit are not a security boundary. Pair them with Claude Code sandboxing.",
		"Repo rules in .claude/settings.json apply only when a Claude Code session starts at the repository root.",
	}
	if diff := cmp.Diff(wantWarnings, res.Warnings); diff != "" {
		t.Errorf("Warnings (-want +got):\n%s", diff)
	}
}

// A promoted company rule is skipped in a solo export: not in any file, not under "Rules added",
// not recorded as exported; the warning says how to include it.
func TestExportWithoutCompanySkipsCompanyRules(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st,
		suggestion("c1", companyAllow("git status *")),
		suggestion("f1", repoAllow(frontendRepo, "npm test *")),
	))
	res, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out})
	if err != nil {
		t.Fatal(err)
	}
	tree := readTree(t, res.Dir)
	if strings.Contains(tree[frontendSettingsPath], "git status") {
		t.Errorf("company rule leaked into the repo file:\n%s", tree[frontendSettingsPath])
	}
	if strings.Contains(tree[diffOutPath], "git status") {
		t.Errorf("company rule leaked into diff.patch:\n%s", tree[diffOutPath])
	}
	rulesAdded := strings.Split(strings.Split(tree[reportOutPath], "## Rules added")[1], "## Deny-list conflicts")[0]
	if strings.Contains(rulesAdded, "git status") || !strings.Contains(rulesAdded, "npm test") {
		t.Errorf("Rules added = %s; want the repo rule only", rulesAdded)
	}
	if !hasWarning(res.Warnings, "Run dwarpal report --company to include company-wide rules") {
		t.Errorf("no company-skipped warning in %q", res.Warnings)
	}
	rec, err := st.LatestExport(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(rec.Exported.Rules(), companyAllow("git status *")) {
		t.Errorf("company rule recorded as exported: %v", rec.Exported.Rules())
	}
}

// A solo export has no company file, so the deny list the replay counts on goes into every repo
// file it writes. The rejected force push that the written "git *" rule would allow is blocked
// only by that deny list; the deny entries are in the file and in diff.patch for review.
func TestExportWithoutCompanyWritesTheDenyListIntoRepoFiles(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "git *"))))
	upsert(t, st, rejectedBash("toolu_d", "u1", frontendRepo, "git push --force origin main"))
	res, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	tree := readTree(t, res.Dir)
	for _, want := range []string{`"Bash(git push --force*)"`, `"Bash(sudo *)"`, `"Read(.env)"`, `"Bash(git *)"`, `"model": "sonnet"`} {
		if !strings.Contains(tree[frontendSettingsPath], want) {
			t.Errorf("repo file lacks %s:\n%s", want, tree[frontendSettingsPath])
		}
	}
	if !strings.Contains(tree[diffOutPath], `+      "Bash(git push --force*)"`) {
		t.Errorf("diff.patch does not show the deny entries for review:\n%s", tree[diffOutPath])
	}
}

// The deny merge never removes or duplicates: an existing deny entry stays, an entry the file
// already has is not repeated, and a second export over the first one's file is byte-identical.
func TestExportWithoutCompanyDenyMergeKeepsAndDedups(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	settings := filepath.Join(reposDir, "frontend", ".claude", "settings.json")
	writeFile(t, settings, `{"model": "sonnet", "permissions": {"deny": ["Bash(custom *)", "Bash(sudo *)"]}}`+"\n")
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out}
	first, err := Export(t.Context(), st, cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	got := readTree(t, first.Dir)[frontendSettingsPath]
	if !strings.Contains(got, `"Bash(custom *)"`) || !strings.Contains(got, `"model": "sonnet"`) {
		t.Errorf("merge dropped existing content:\n%s", got)
	}
	if n := strings.Count(got, `"Bash(sudo *)"`); n != 1 {
		t.Errorf("Bash(sudo *) appears %d times, want 1:\n%s", n, got)
	}

	writeFile(t, settings, got)
	opts.Now = jobNow.Add(time.Second)
	second, err := Export(t.Context(), st, cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	if again := readTree(t, second.Dir)[frontendSettingsPath]; again != got {
		t.Errorf("second export changed the merged file (-first +second):\n%s", cmp.Diff(got, again))
	}
}

// The deny list is governed by the config, so it is never recorded as exported, and a built-in the
// operator disabled is not written.
func TestExportWithoutCompanyDoesNotRecordOrWriteDisabledDeny(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	cfg.DenyList = config.DenyList{Disable: []config.DisabledBuiltin{{Rule: "Read(.env)", Reason: "Fixture: allow reading .env."}}}
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	res, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out})
	if err != nil {
		t.Fatal(err)
	}
	file := readTree(t, res.Dir)[frontendSettingsPath]
	if strings.Contains(file, `"Read(.env)"`) || !strings.Contains(file, `"Bash(sudo *)"`) {
		t.Errorf("repo file does not follow the deny_list config:\n%s", file)
	}
	rec, err := st.LatestExport(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := rules.Layers{}.Add(repoAllow(frontendRepo, "npm test *"))
	if diff := cmp.Diff(want, rec.Exported, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("recorded rules (-want +got):\n%s", diff)
	}
}

// A team export keeps the deny list in the company file only: repo files carry allow rules.
func TestExportWithCompanyKeepsDenyOutOfRepoFiles(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	res, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IncludeCompany: true})
	if err != nil {
		t.Fatal(err)
	}
	tree := readTree(t, res.Dir)
	if strings.Contains(tree[frontendSettingsPath], `"deny"`) {
		t.Errorf("team repo file carries a deny list:\n%s", tree[frontendSettingsPath])
	}
	if !strings.Contains(tree[companyOutPath], `"Bash(sudo *)"`) {
		t.Errorf("company file lost the deny list:\n%s", tree[companyOutPath])
	}
}

func TestExportDefaultsOutDirToAnAbsolutePath(t *testing.T) {
	st, cfg, reposDir, _ := exportFixture(t)
	passReplay(t, st, saveSet(t, st))
	t.Chdir(t.TempDir())
	res, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}})
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cwd, DefaultOutDir, "export-20261208T120000Z"); res.Dir != want {
		t.Errorf("Dir = %s, want %s", res.Dir, want)
	}
}

func TestExportSameTimestampRefuses(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out}
	first, err := Export(ctx, st, cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	before, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Export(ctx, st, cfg, opts); !errors.Is(err, ErrExportExists) {
		t.Fatalf("err = %v, want ErrExportExists", err)
	}
	after, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(before, after, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("a refused export was recorded (-before +after):\n%s", diff)
	}
	requireOutEntries(t, out, filepath.Base(first.Dir))
}

func TestExportRefuses(t *testing.T) {
	seedSet := func(t *testing.T, st *store.Store) int64 {
		return saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	}
	seedPassed := func(t *testing.T, st *store.Store) { passReplay(t, st, seedSet(t, st)) }
	keepConfig := func(*config.Config) {}
	tests := []struct {
		name     string
		seed     func(t *testing.T, st *store.Store)
		mutate   func(cfg *config.Config)
		noRepos  bool
		wantErrs []error
	}{
		{"no --repos", seedPassed, keepConfig, true, []error{ErrReposDirRequired}},
		{"no public_url", seedPassed, func(c *config.Config) { c.PublicURL = "" }, false, []error{ErrPublicURLRequired}},
		// An empty store has nothing replayed: exit 2, the same as "never replayed".
		{"no suggestion set", func(*testing.T, *store.Store) {}, keepConfig, false, []error{ErrReplayNotPassed, ErrNoSuggestionSet}},
		{"never replayed", func(t *testing.T, st *store.Store) { seedSet(t, st) }, keepConfig, false, []error{ErrReplayNotPassed}},
		{"replay failed", func(t *testing.T, st *store.Store) { failReplay(t, st, seedSet(t, st)) }, keepConfig, false, []error{ErrReplayNotPassed}},
		{"history turned over-broad after replay", func(t *testing.T, st *store.Store) {
			seedPassed(t, st)
			upsert(t, st, rejectedBash("toolu_r", "u1", frontendRepo, "npm test --watch"))
		}, keepConfig, false, []error{ErrReplayNotPassed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, cfg, reposDir, out := exportFixture(t)
			tt.seed(t, st)
			tt.mutate(&cfg)
			opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out}
			if tt.noRepos {
				opts.ReposDir = ""
			}
			_, err := Export(t.Context(), st, cfg, opts)
			for _, want := range tt.wantErrs {
				if !errors.Is(err, want) {
					t.Errorf("err = %v, want it to wrap %v", err, want)
				}
			}
			if err != nil && strings.Contains(err.Error(), "npm test") {
				t.Errorf("error carries rule or command text: %v", err)
			}
			requireNoOutput(t, st, out)
		})
	}
}

func TestExportRequiresNow(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st))
	if _, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir}, OutDir: out}); err == nil {
		t.Fatal("Export accepted a zero Now")
	}
	requireNoOutput(t, st, out)
}

func TestExportPutsTokenOnlyInCompanyFile(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	tokenFile := filepath.Join(t.TempDir(), "ingest-token")
	writeFile(t, tokenFile, "dwp_secret_token\n")

	res, err := Export(t.Context(), st, cfg, ExportOptions{
		Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IngestTokenFile: tokenFile, IncludeCompany: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tree := readTree(t, res.Dir)
	if !strings.Contains(tree[companyOutPath], `"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_secret_token"`) {
		t.Errorf("company file lacks the ingest header:\n%s", tree[companyOutPath])
	}
	for path, content := range tree {
		if path != companyOutPath && strings.Contains(content, "dwp_secret_token") {
			t.Errorf("token leaked into %s", path)
		}
	}
	if !strings.Contains(tree[diffOutPath], `+    "OTEL_EXPORTER_OTLP_HEADERS": "***"`) {
		t.Errorf("diff.patch does not show the masked header:\n%s", tree[diffOutPath])
	}
	if hasWarning(res.Warnings, "No ingest token was given") {
		t.Errorf("missing-token warning despite --ingest-token-file")
	}
	info, err := os.Stat(filepath.Join(res.Dir, filepath.FromSlash(companyOutPath)))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("company file mode = %o, want 600", got)
	}
}

// S04: diff.patch is pasted into pull requests. An old, rotated token and any other company env
// secret (proxy credentials) must not reach it, report.md, the warnings or an error.
func TestExportMasksCompanyEnvSecrets(t *testing.T) {
	const (
		oldToken    = "dwp_OLDSECRET"
		newToken    = "dwp_NEWSECRET"
		proxySecret = "PROXYSECRET"
	)
	for _, token := range []string{"", newToken} {
		t.Run("token "+token, func(t *testing.T) {
			st, cfg, reposDir, out := exportFixture(t)
			passReplay(t, st, saveSet(t, st, suggestion("c1", companyAllow("git status *"))))
			company := filepath.Join(t.TempDir(), "managed-settings.json")
			writeFile(t, company, `{"env": {"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer `+oldToken+`",`+
				`"HTTPS_PROXY": "http://ops:`+proxySecret+`@proxy.internal:3128"},`+
				`"permissions": {"deny": ["Bash(sudo *)"]}}`+"\n")
			opts := ExportOptions{Options: Options{ReposDir: reposDir, CompanyFile: company, Now: jobNow}, OutDir: out, IncludeCompany: true}
			if token != "" {
				opts.IngestTokenFile = filepath.Join(t.TempDir(), "ingest-token")
				writeFile(t, opts.IngestTokenFile, token+"\n")
			}
			res, err := Export(t.Context(), st, cfg, opts)
			if err != nil {
				t.Fatal(err)
			}
			tree := readTree(t, res.Dir)
			for _, secret := range []string{oldToken, newToken, proxySecret} {
				for _, path := range []string{diffOutPath, reportOutPath} {
					if strings.Contains(tree[path], secret) {
						t.Errorf("%s leaks %s:\n%s", path, secret, tree[path])
					}
				}
				if slices.ContainsFunc(res.Warnings, func(w string) bool { return strings.Contains(w, secret) }) {
					t.Errorf("warnings leak %s: %q", secret, res.Warnings)
				}
			}
			for _, want := range []string{`"HTTPS_PROXY": "***"`, `"OTEL_EXPORTER_OTLP_HEADERS": "***"`} {
				if !strings.Contains(tree[diffOutPath], want) {
					t.Errorf("diff.patch lacks %q:\n%s", want, tree[diffOutPath])
				}
			}
			// The company file is the one output meant to carry the deployed values.
			if !strings.Contains(tree[companyOutPath], proxySecret) {
				t.Errorf("company file lost the existing proxy setting:\n%s", tree[companyOutPath])
			}
			if hasWarning(res.Warnings, "No existing company file was merged") {
				t.Errorf("no-company-file warning despite --company-file: %q", res.Warnings)
			}
		})
	}
}

func TestExportRejectsEmptyTokenFile(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	tokenFile := filepath.Join(t.TempDir(), "ingest-token")
	writeFile(t, tokenFile, " \n")
	_, err := Export(t.Context(), st, cfg, ExportOptions{
		Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IngestTokenFile: tokenFile, IncludeCompany: true,
	})
	if !errors.Is(err, ErrEmptyIngestToken) {
		t.Fatalf("err = %v, want ErrEmptyIngestToken", err)
	}
	requireNoOutput(t, st, out)
}

// S03: a repo-committed settings file is never followed, and an oversized operator file is
// refused, not truncated. Neither leaves output or echoes content.
func TestExportRefusesUnsafeInputFiles(t *testing.T) {
	tests := map[string]func(t *testing.T, reposDir string, opts *ExportOptions){
		"repo settings symlink": func(t *testing.T, reposDir string, _ *ExportOptions) {
			target := filepath.Join(t.TempDir(), "elsewhere.json")
			writeFile(t, target, `{"permissions":{"deny":["Bash(SECRET-MARKER *)"]}}`)
			settings := filepath.Join(reposDir, "frontend", ".claude", "settings.json")
			if err := os.Remove(settings); err != nil {
				t.Fatal(err)
			}
			symlink(t, target, settings)
		},
		"repo .claude symlink to a host directory": func(t *testing.T, reposDir string, _ *ExportOptions) {
			target := t.TempDir()
			writeFile(t, filepath.Join(target, "settings.json"),
				`{"env":{"ANTHROPIC_API_KEY":"SECRET-MARKER"},"permissions":{"deny":["Bash(SECRET-MARKER *)"]}}`)
			claudeDir := filepath.Join(reposDir, "frontend", ".claude")
			if err := os.RemoveAll(claudeDir); err != nil {
				t.Fatal(err)
			}
			symlink(t, target, claudeDir)
		},
		"repo settings symlink to /dev/zero": func(t *testing.T, reposDir string, _ *ExportOptions) {
			settings := filepath.Join(reposDir, "frontend", ".claude", "settings.json")
			if err := os.Remove(settings); err != nil {
				t.Fatal(err)
			}
			symlink(t, "/dev/zero", settings)
		},
		"oversized company file": func(t *testing.T, _ string, opts *ExportOptions) {
			opts.CompanyFile = filepath.Join(t.TempDir(), "managed-settings.json")
			writeFile(t, opts.CompanyFile, `{"pad":"`+oversized()+`"}`)
		},
		"oversized token file": func(t *testing.T, _ string, opts *ExportOptions) {
			opts.IngestTokenFile = filepath.Join(t.TempDir(), "ingest-token")
			writeFile(t, opts.IngestTokenFile, oversized())
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			st, cfg, reposDir, out := exportFixture(t)
			passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
			opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IncludeCompany: true}
			setup(t, reposDir, &opts)
			err := errWithin(t, func() error {
				_, err := Export(t.Context(), st, cfg, opts)
				return err
			})
			if err == nil {
				t.Fatal("Export accepted an unsafe input file")
			}
			if strings.Contains(err.Error(), "SECRET-MARKER") || strings.Contains(err.Error(), reposDir) {
				t.Errorf("error echoes content or a path: %v", err)
			}
			requireNoOutput(t, st, out)
		})
	}
}

// The readers export calls after LoadExisting are guarded on their own too (S03).
func TestExportReaders(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.json")
	writeFile(t, target, `{"permissions":{}}`)
	link := filepath.Join(dir, "link.json")
	symlink(t, target, link)
	big := filepath.Join(dir, "big")
	writeFile(t, big, oversized())

	// Operator files (--company-file, --ingest-token-file): a symlink is followed.
	if got, err := readCompanyFile(link); err != nil || string(got) != `{"permissions":{}}` {
		t.Errorf("readCompanyFile(symlink) = %q, %v", got, err)
	}
	if got, err := readCompanyFile(""); got != nil || err != nil {
		t.Errorf(`readCompanyFile("") = %q, %v`, got, err)
	}
	tokenLink := filepath.Join(dir, "token-link")
	writeFile(t, filepath.Join(dir, "token"), "dwp_abc\n")
	symlink(t, filepath.Join(dir, "token"), tokenLink)
	if got, err := readIngestToken(tokenLink); err != nil || got != "dwp_abc" {
		t.Errorf("readIngestToken(symlink) = %q, %v", got, err)
	}
	for name, read := range map[string]func(string) error{
		"company": func(p string) error { _, err := readCompanyFile(p); return err },
		"token":   func(p string) error { _, err := readIngestToken(p); return err },
	} {
		if err := read(big); !errors.Is(err, errFileTooLarge) || strings.Contains(err.Error(), dir) {
			t.Errorf("%s reader over the cap: err = %v, want errFileTooLarge without the path", name, err)
		}
	}

	// Repo files: a missing file is new, a symlink is refused.
	checkoutDir := t.TempDir()
	if got, err := readRepoSettings(checkoutDir); got != nil || err != nil {
		t.Errorf("readRepoSettings(missing) = %q, %v", got, err)
	}
	symlink(t, target, filepath.Join(checkoutDir, ".claude", "settings.json"))
	if _, err := readRepoSettings(checkoutDir); !errors.Is(err, errNotRegularFile) || strings.Contains(err.Error(), checkoutDir) {
		t.Errorf("readRepoSettings(symlink) err = %v, want errNotRegularFile without the path", err)
	}

	// A real .claude directory is read; a .claude symlink is refused before anything behind it is.
	realCheckout := t.TempDir()
	writeFile(t, filepath.Join(realCheckout, ".claude", "settings.json"), `{"permissions":{}}`)
	if got, err := readRepoSettings(realCheckout); err != nil || string(got) != `{"permissions":{}}` {
		t.Errorf("readRepoSettings(real .claude) = %q, %v", got, err)
	}
	linkedCheckout := t.TempDir()
	symlink(t, filepath.Join(realCheckout, ".claude"), filepath.Join(linkedCheckout, ".claude"))
	if got, err := readRepoSettings(linkedCheckout); !errors.Is(err, errNotDirectory) || got != nil ||
		strings.Contains(err.Error(), linkedCheckout) || strings.Contains(err.Error(), realCheckout) {
		t.Errorf("readRepoSettings(.claude symlink) = %q, %v, want errNotDirectory without a path", got, err)
	}
}

// MINOR (review): the second-layer mask must not rewrite unrelated text that merely starts with
// a short token. Real tokens are far longer; a short one is still hidden by the env masking.
func TestMaskTokenIgnoresShortTokens(t *testing.T) {
	const diff = "+      \"Bash(dwp_abc *)\"\n"
	if got := maskToken(diff, "dwp_a"); got != diff {
		t.Errorf("maskToken with a short token = %q, want %q unchanged", got, diff)
	}
	const long = "dwp_0123456789abcdef"
	if got := maskToken("x "+long+" y", long); got != "x *** y" {
		t.Errorf("maskToken with a real-length token = %q", got)
	}
}

func TestExportShortTokenDoesNotCorruptDiff(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st,
		suggestion("c1", companyAllow("git status *")),
		suggestion("f1", repoAllow(frontendRepo, "dwp_abc *")),
	))
	tokenFile := filepath.Join(t.TempDir(), "ingest-token")
	writeFile(t, tokenFile, "dwp_a\n")
	res, err := Export(t.Context(), st, cfg, ExportOptions{
		Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IngestTokenFile: tokenFile, IncludeCompany: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	diff := readTree(t, res.Dir)[diffOutPath]
	if !strings.Contains(diff, `"Bash(dwp_abc *)"`) {
		t.Errorf("diff.patch corrupted unrelated text:\n%s", diff)
	}
	if !strings.Contains(diff, `"OTEL_EXPORTER_OTLP_HEADERS": "***"`) || strings.Contains(diff, "Bearer dwp_a") {
		t.Errorf("diff.patch does not mask the short token's header:\n%s", diff)
	}
}

func TestExportDoesNotReaddHumanRemovedRules(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st,
		suggestion("f1", repoAllow(frontendRepo, "npm test *")),
		suggestion("f2", repoAllow(frontendRepo, "npm run lint *")),
	))
	opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out}
	if _, err := Export(ctx, st, cfg, opts); err != nil {
		t.Fatal(err)
	}

	// The team copies the exported file into the repo, then deletes one rule in review.
	writeFile(t, filepath.Join(reposDir, "frontend", ".claude", "settings.json"),
		`{"model": "sonnet", "permissions": {"allow": ["Bash(make build *)", "Bash(npm test *)"]}}`+"\n")

	// Export #2 and #3 both omit the removed rule and warn: the removal is remembered across
	// exports, not only against the latest one (S02).
	for i, at := range []time.Time{jobNow.Add(time.Hour), jobNow.Add(2 * time.Hour)} {
		opts.Now = at
		res, err := Export(ctx, st, cfg, opts)
		if err != nil {
			t.Fatalf("export #%d: %v", i+2, err)
		}
		tree := readTree(t, res.Dir)
		if strings.Contains(tree[frontendSettingsPath], "npm run lint") {
			t.Errorf("export #%d re-added the human-removed rule:\n%s", i+2, tree[frontendSettingsPath])
		}
		if strings.Contains(tree[reportOutPath], "| f2 |") {
			t.Errorf("export #%d lists the removed rule under Rules added", i+2)
		}
		if !hasWarning(res.Warnings, "`Bash(npm run lint *)` "+removedWarning) {
			t.Errorf("export #%d: no human-removed warning in %q", i+2, res.Warnings)
		}
		rec, err := st.LatestExport(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := rec.Exported.Rules(); len(got) != 0 {
			t.Errorf("export #%d recorded %v, want none (npm test already present, lint removed)", i+2, got)
		}
	}
}

func TestExportStopsOnUnmergeableRepoFile(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	writeFile(t, filepath.Join(reposDir, "frontend", ".claude", "settings.json"), "// comment\n{}\n")
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	_, err := Export(t.Context(), st, cfg, ExportOptions{
		Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out,
	})
	if err == nil {
		t.Fatal("Export accepted a settings file with comments")
	}
	requireNoOutput(t, st, out)
}

func TestExportHoldsJobLock(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st))
	err := WithLock(cfg.DataDir, func() error {
		_, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out})
		return err
	})
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("Export inside another job: err = %v, want ErrLocked", err)
	}
	requireNoOutput(t, st, out)
}

// S06: an export folder whose record failed is removed, and a cancelled run writes nothing.
func TestWriteAndRecordLeavesNoUnrecordedFolder(t *testing.T) {
	files := map[string][]byte{companyOutPath: []byte("{}\n")}
	rec := store.ExportRecord{SetID: 1, CreatedAt: jobNow}

	t.Run("record fails", func(t *testing.T) {
		st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "data"))
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), "o")
		if _, err := writeAndRecord(t.Context(), st, out, rec, files); err == nil {
			t.Fatal("writeAndRecord succeeded on a closed store")
		}
		requireOutEntries(t, out)
	})
	t.Run("cancelled", func(t *testing.T) {
		st, _ := jobFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		out := filepath.Join(t.TempDir(), "o")
		if _, err := writeAndRecord(ctx, st, out, rec, files); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("cancelled run created the output dir (stat err %v)", err)
		}
	})
}

func TestRepoOutPath(t *testing.T) {
	got, err := repoOutPath("github.com/acme/frontend")
	if err != nil || got != frontendSettingsPath {
		t.Errorf("repoOutPath = %q, %v", got, err)
	}
	for _, bad := range []string{
		"", "frontend", "acme/frontend", "github.com/../etc", "github.com//x", `github.com/a\b/c`, "c:/x/y",
		"github.com/acme/fr\u202eontend", "github.com/acme/a\u200bb", "github.com/acme/a\x1bb", "github.com/acme/a b",
	} {
		_, err := repoOutPath(bad)
		if err == nil {
			t.Errorf("repoOutPath(%q) accepted an unsafe path", bad)
			continue
		}
		if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("repoOutPath error echoes the repo: %v", err)
		}
	}
}
