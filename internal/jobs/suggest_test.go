package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var fixtureNow = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

// loadTrace reads a shared fixture trace: one JSON-encoded toolcall.Call per line.
func loadTrace(t *testing.T, name string) []toolcall.Call {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "traces", name))
	if err != nil {
		t.Fatal(err)
	}
	var calls []toolcall.Call
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var c toolcall.Call
		if err := json.Unmarshal(line, &c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		calls = append(calls, c)
	}
	return calls
}

// seededStore opens a store in a fresh data dir and loads the basic trace into it.
func seededStore(t *testing.T) (*store.Store, config.Config) {
	t.Helper()
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.UpsertCalls(ctx, loadTrace(t, "basic.jsonl")); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir: dataDir,
		Learn:   config.Learn{WindowDays: 30, MinDevelopers: 2, MinCalls: 3, MinFilesForDirGlob: 3, CompanyFloorMinRepos: 2},
	}
	return st, cfg
}

func ruleStrings(rs []rules.ScopedRule) []string {
	var out []string
	for _, sr := range rs {
		out = append(out, string(sr.Behavior)+" "+sr.Rule.String())
	}
	return out
}

func suggestedRules(set learn.SuggestionSet) []string {
	var got []rules.ScopedRule
	for _, s := range set.Suggestions {
		got = append(got, s.Rule)
	}
	return ruleStrings(got)
}

func TestSuggest(t *testing.T) {
	ctx := context.Background()
	st, cfg := seededStore(t)

	set, id, err := Suggest(ctx, st, cfg, Options{Now: fixtureNow})
	if err != nil {
		t.Fatalf("Suggest error = %v", err)
	}
	// mcp__github__create_pr is not suggested: web holds 2 calls from 2 developers (below
	// MinCalls) and api's single call does not count toward the company floor (ruling O2).
	want := []string{
		"allow Bash(npm run test *)",
		"allow WebFetch(domain:docs.github.com)",
		"ask Bash(make deploy *)",
		"allow Bash(git status *)",
		"allow Edit(/src/**)",
	}
	if diff := cmp.Diff(want, suggestedRules(set)); diff != "" {
		t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
	}
	if len(set.Conflicts) != 1 || set.Conflicts[0].DenyRule.String() != "Read(.env)" {
		t.Errorf("conflicts = %+v, want one Read(.env) conflict", set.Conflicts)
	}

	saved, savedID, err := st.LatestSuggestionSet(ctx)
	if err != nil {
		t.Fatalf("LatestSuggestionSet error = %v", err)
	}
	if savedID != id {
		t.Errorf("saved id = %d, want %d", savedID, id)
	}
	if diff := cmp.Diff(set, saved); diff != "" {
		t.Errorf("saved set mismatch (-want +got):\n%s", diff)
	}
}

func TestSuggestWindow(t *testing.T) {
	st, cfg := seededStore(t)
	set, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow.AddDate(0, 2, 0)})
	if err != nil {
		t.Fatalf("Suggest error = %v", err)
	}
	if len(set.Suggestions) != 0 {
		t.Errorf("calls outside the window were learned: %+v", set.Suggestions)
	}
}

func TestSuggestDenyListConfig(t *testing.T) {
	st, cfg := seededStore(t)
	extra := filepath.Join(t.TempDir(), "deny-extra.yaml")
	if err := os.WriteFile(extra, []byte("- rule: \"Bash(git status *)\"\n  reason: Fixture extra entry.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.DenyList = config.DenyList{
		ExtraFile: extra,
		Disable:   []config.DisabledBuiltin{{Rule: "Read(.env)", Reason: "Fixture: allow reading .env."}},
	}
	set, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow})
	if err != nil {
		t.Fatalf("Suggest error = %v", err)
	}
	var conflicts, suggested []string
	for _, c := range set.Conflicts {
		conflicts = append(conflicts, c.Candidate.Rule.String()+" by "+c.DenyRule.String())
	}
	for _, s := range set.Suggestions {
		suggested = append(suggested, s.Rule.Rule.String())
	}
	if diff := cmp.Diff([]string{"Bash(git status *) by Bash(git status *)"}, conflicts); diff != "" {
		t.Errorf("conflicts mismatch (-want +got):\n%s", diff)
	}
	if !slices.Contains(suggested, "Read(/.env)") {
		t.Errorf("disabled builtin still blocks Read(/.env); suggestions = %v", suggested)
	}
}

func TestSuggestDenyListExtraFileErrors(t *testing.T) {
	st, cfg := seededStore(t)
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("not: [a list"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, extra := range map[string]string{"missing": filepath.Join(dir, "absent.yaml"), "malformed": bad} {
		t.Run(name, func(t *testing.T) {
			cfg.DenyList = config.DenyList{ExtraFile: extra}
			if _, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow}); err == nil {
				t.Error("want error")
			}
			if _, _, err := st.LatestSuggestionSet(context.Background()); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("a failed run saved a set: error = %v", err)
			}
		})
	}
}

func TestSuggestReadsExistingRules(t *testing.T) {
	const repo = "github.com/acme/web"
	tests := []struct {
		name     string
		existing func(t *testing.T) Options
		dropped  string
	}{
		{
			name: "company file",
			existing: func(t *testing.T) Options {
				company := filepath.Join(t.TempDir(), "managed-settings.json")
				writeFile(t, company, `{"permissions":{"allow":["Bash(npm run test:*)"]}}`)
				return Options{CompanyFile: company}
			},
			dropped: "allow Bash(npm run test *)",
		},
		{
			name: "repo settings",
			existing: func(t *testing.T) Options {
				reposDir := t.TempDir()
				dir := checkout(t, reposDir, "web", "https://"+repo+".git")
				writeFile(t, filepath.Join(dir, ".claude", "settings.json"), `{"permissions":{"allow":["Edit(/src/**)"]}}`)
				return Options{ReposDir: reposDir}
			},
			dropped: "allow Edit(/src/**)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, cfg := seededStore(t)
			baseline, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow})
			if err != nil {
				t.Fatalf("baseline Suggest error = %v", err)
			}
			want := suggestedRules(baseline)
			if !slices.Contains(want, tt.dropped) {
				t.Fatalf("baseline lacks %q: %v", tt.dropped, want)
			}

			opts := tt.existing(t)
			opts.Now = fixtureNow
			set, _, err := Suggest(context.Background(), st, cfg, opts)
			if err != nil {
				t.Fatalf("Suggest error = %v", err)
			}
			got := suggestedRules(set)
			if len(got) == 0 {
				t.Fatal("no suggestions")
			}
			want = slices.DeleteFunc(want, func(r string) bool { return r == tt.dropped })
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("only the existing rule should be suppressed (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSuggestExistingRulesFailure(t *testing.T) {
	st, cfg := seededStore(t)
	opts := Options{Now: fixtureNow, CompanyFile: filepath.Join(t.TempDir(), "absent.json")}
	if _, _, err := Suggest(context.Background(), st, cfg, opts); err == nil {
		t.Fatal("unreadable company file: want error")
	}
	if _, _, err := st.LatestSuggestionSet(context.Background()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a failed run saved a set: error = %v", err)
	}
}

func TestSuggestErrors(t *testing.T) {
	st, cfg := seededStore(t)
	if _, _, err := Suggest(context.Background(), st, cfg, Options{}); err == nil {
		t.Error("zero Now: want error")
	}

	held := flock.New(filepath.Join(cfg.DataDir, "jobs.lock"))
	if ok, err := held.TryLock(); !ok || err != nil {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	defer func() { _ = held.Unlock() }()
	if _, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow}); !errors.Is(err, ErrLocked) {
		t.Errorf("Suggest while locked: error = %v, want ErrLocked", err)
	}
}

const extraDenyEntry = "- rule: \"Bash(git status *)\"\n  reason: Fixture extra entry.\n"

func hasExtraDenyEntry(entries []denylist.Entry) bool {
	return slices.ContainsFunc(entries, func(e denylist.Entry) bool {
		return !e.Builtin && e.Rule.String() == "Bash(git status *)"
	})
}

func TestEffectiveDenyListExtraFileErrorsKeepPathsOut(t *testing.T) {
	dir := t.TempDir()
	_, err := effectiveDenyList(config.DenyList{ExtraFile: filepath.Join(dir, "absent.yaml")})
	if err == nil {
		t.Fatal("want error for a missing extra file")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want fs.ErrNotExist", err)
	}
	if strings.Contains(err.Error(), dir) {
		t.Errorf("error leaks the file path: %v", err)
	}
	if !strings.Contains(err.Error(), "absent.yaml") {
		t.Errorf("error lacks the base name: %v", err)
	}
}

func TestEffectiveDenyListExtraFileOverCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.yaml")
	writeFile(t, path, strings.Repeat("#", maxReadBytes+1))
	if _, err := effectiveDenyList(config.DenyList{ExtraFile: path}); !errors.Is(err, errFileTooLarge) {
		t.Fatalf("err = %v, want errFileTooLarge", err)
	}
}

func TestEffectiveDenyListExtraFileAtCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.yaml")
	body := extraDenyEntry + strings.Repeat("#", maxReadBytes-len(extraDenyEntry))
	writeFile(t, path, body)
	entries, err := effectiveDenyList(config.DenyList{ExtraFile: path})
	if err != nil {
		t.Fatalf("effectiveDenyList error = %v", err)
	}
	if !hasExtraDenyEntry(entries) {
		t.Error("a file of exactly 1 MiB was not read")
	}
}

func TestEffectiveDenyListExtraFileFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real", "deny.yaml")
	writeFile(t, target, extraDenyEntry)
	link := filepath.Join(dir, "deny-link.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"regular file": target, "symlink": link} {
		t.Run(name, func(t *testing.T) {
			entries, err := effectiveDenyList(config.DenyList{ExtraFile: path})
			if err != nil {
				t.Fatalf("effectiveDenyList error = %v", err)
			}
			if !hasExtraDenyEntry(entries) {
				t.Error("extra entry missing from the effective deny list")
			}
		})
	}
}

func TestEffectiveDenyListExtraFileRefusesDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "deny.d")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := effectiveDenyList(config.DenyList{ExtraFile: path})
	if !errors.Is(err, errNotRegularFile) {
		t.Fatalf("err = %v, want errNotRegularFile", err)
	}
	if strings.Contains(err.Error(), dir) {
		t.Errorf("error leaks the file path: %v", err)
	}
}
