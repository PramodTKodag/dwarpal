package export

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

var update = flag.Bool("update", false, "update golden files")

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch (run with -update after review)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestRenderReport(t *testing.T) {
	const fe = "github.com/acme/frontend"
	set := learn.SuggestionSet{
		CreatedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
		Suggestions: []learn.Suggestion{
			{
				ID:       "a1b2c3d4e5f6",
				Rule:     companyAllow("git status *"),
				Evidence: learn.Evidence{Calls: 40, Developers: 6, Repos: 4, PopupsRemoved: 38},
			},
			{
				ID:       "0f9e8d7c6b5a",
				Rule:     repoAllow(fe, "npm test *"),
				Evidence: learn.Evidence{Calls: 12, Developers: 3, Repos: 1, PopupsRemoved: 12},
			},
			{
				ID:       "123456abcdef",
				Rule:     repoAllow(fe, "grep a|b *"),
				Evidence: learn.Evidence{Calls: 5, Developers: 2, Repos: 1, PopupsRemoved: 5},
			},
		},
		Conflicts: []learn.Conflict{{
			Candidate: repoAllow(fe, "rm -rf dist *"),
			DenyRule:  bash("rm -rf *"),
			Reason:    "destructive",
		}},
		Drift: learn.Drift{
			NewTools:        []string{"mcp__github__create_pr"},
			PromptsByTool:   map[string]int{"Bash": 9, "Edit": 2},
			UnresolvedCalls: 3,
		},
	}
	rep := replay.Report{
		TotalCalls:    120,
		PopupsRemoved: 55,
		Stale:         []rules.ScopedRule{repoAllow(fe, "make lint *")},
	}
	warnings := []string{
		"Repo github.com/acme/backend has suggestions but no checkout under --repos; its rules were not exported.",
		warnRepoRoot,
	}
	checkGolden(t, "report.md.golden", RenderReport(set, rep, warnings, true))
	checkGolden(t, "report_empty.md.golden", RenderReport(learn.SuggestionSet{}, replay.Report{}, nil, true))
}

// A report without the company file ships only repo files and points at dwarpal report for the
// next run: no company file to deploy, and not the team export command.
func TestRenderReportWithoutCompanyShipsOnlyRepoFiles(t *testing.T) {
	got := string(RenderReport(learn.SuggestionSet{}, replay.Report{}, nil, false))
	for _, want := range []string{
		"- Repo files: copy each `repos/<host>/<owner>/<repo>/.claude/settings.json` into that repository and open a pull request.",
		"Run `dwarpal report --repos ~/code --out ./dwarpal-out` to build the next report.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("solo report lacks %q:\n%s", want, got)
		}
	}
	for _, gone := range []string{"managed-settings.json", "MDM", "dwarpal export", "dwarpal suggest", "docker compose"} {
		if strings.Contains(got, gone) {
			t.Errorf("solo report still mentions %q:\n%s", gone, got)
		}
	}
}

func TestCodeSpan(t *testing.T) {
	tests := map[string]string{
		"Bash(ls *)":        "`Bash(ls *)`",
		"Bash(echo `x`)":    "`` Bash(echo `x`) ``",
		"a\nb":              "`" + `a\u000ab` + "`",
		"Bash(a\u202e b *)": "`" + `Bash(a\u202e b *)` + "`",
		`Bash(echo a\b)`:    "`" + `Bash(echo a\\b)` + "`",
	}
	for in, want := range tests {
		if got := codeSpan(in); got != want {
			t.Errorf("codeSpan(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCodeSpanInWarnings checks that callers can fence call-derived values in a warning, and
// that RenderReport escapes the warning once: no Markdown link, one-line output, a backslash
// doubled once.
func TestCodeSpanInWarnings(t *testing.T) {
	for in, want := range map[string]string{
		"[x](https://evil.example)": "`[x](https://evil.example)`",
		"Bash(echo `x`)":            "`` Bash(echo `x`) ``",
		"a\x1bb":                    "`a\x1bb`",
	} {
		if got := CodeSpan(in); got != want {
			t.Errorf("CodeSpan(%q) = %q, want %q", in, got, want)
		}
	}
	warning := "Repo " + CodeSpan("[x](https://evil.example)\x1b[2J") + " rule " + CodeSpan(`Bash(echo a\b)`)
	got := string(RenderReport(learn.SuggestionSet{}, replay.Report{}, []string{warning}, true))
	want := "- Repo `[x](https://evil.example)\\u001b[2J` rule `Bash(echo a\\\\b)`\n"
	if !strings.Contains(got, want) {
		t.Errorf("report warning not escaped once inside code spans; want line %q in:\n%s", want, got)
	}
}

func TestTableCell(t *testing.T) {
	tests := map[string]string{
		"destructive": "destructive",
		"a|b":         `a\|b`,
		"x\x1b[31m":   `x\u001b[31m`,
		"a\r\nb":      `a\u000d\u000ab`,
		`a\b`:         `a\\b`,
	}
	for in, want := range tests {
		if got := tableCell(in); got != want {
			t.Errorf("tableCell(%q) = %q, want %q", in, got, want)
		}
	}
}

// safeText must match the replay and learn escapers rune for rune.
func TestSafeText(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain", "npm run test -- --watch", "npm run test -- --watch"},
		{"unicode letters", "café/日本", "café/日本"},
		{"escape sequence", "a\x1b[2J", `a\u001b[2J`},
		{"newline and carriage return", "a\r\nb", `a\u000d\u000ab`},
		{"tab", "a\tb", `a\u0009b`},
		{"line separator", "a\u2028b", `a\u2028b`},
		{"right-to-left override", "a\u202eb", `a\u202eb`},
		{"bidi isolate", "a\u2066b\u2069", `a\u2066b\u2069`},
		{"zero width joiner", "a\u200db", `a\u200db`},
		{"invalid utf-8", "a\xffb", `a\xffb`},
		{"astral non-graphic", "a\U000e0001b", `a\U000e0001b`},
		{"nul", "a\x00b", `a\u0000b`},
		{"delete", "a\x7fb", `a\u007fb`},
		{"next line", "a\u0085b", `a\u0085b`},
		{"backslash", `a\b`, `a\\b`},
		{"literal escape text stays distinct from an escaped rune", `\u001b` + "\x1b", `\\u001b\u001b`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := safeText(tc.in); got != tc.want {
				t.Errorf("safeText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// Rule, tool, repo and warning text comes from telemetry and repo-committed settings, and
// report.md is read in a terminal or editor. A hostile value must not inject control
// sequences, reorder text with bidi runes, forge a line or break a table row.
func TestRenderReportEscapesCallDerivedText(t *testing.T) {
	const hostileRepo = "github.com/acme/fr\u202eontend"
	set := learn.SuggestionSet{
		Suggestions: []learn.Suggestion{
			{ID: "aaaaaaaaaaaa", Rule: repoAllow(hostileRepo, "a\u202e b *")},
			{ID: "bbbbbbbbbbbb", Rule: companyAllow(`echo a\b *`)},
		},
		Conflicts: []learn.Conflict{{
			Candidate: companyAllow("rm\x1b[2J *"),
			DenyRule:  bash("rm *"),
			Reason:    "r\x1b[0m|x\nforged",
		}},
		Drift: learn.Drift{
			NewTools:      []string{"mcp__x\x1b]0;title\x07"},
			PromptsByTool: map[string]int{"T\u2066": 1},
		},
	}
	hostileBehavior := companyAllow("cat *")
	hostileBehavior.Behavior = "allow\x1b[2J"
	set.Suggestions = append(set.Suggestions, learn.Suggestion{ID: "cccccccccccc", Rule: hostileBehavior})
	rep := replay.Report{Stale: []rules.ScopedRule{companyAllow("ls\u200b *"), hostileBehavior}}
	got := RenderReport(set, rep, []string{"x\x1b[31m", "two\nlines"}, true)

	for _, r := range string(got) {
		if r != '\n' && !unicode.IsGraphic(r) {
			t.Fatalf("report contains raw rune %U:\n%q", r, got)
		}
	}
	wants := []string{
		"| aaaaaaaaaaaa | repo `" + `github.com/acme/fr\u202eontend` + "` | allow | `" + `Bash(a\u202e b *)` + "` |",
		"| bbbbbbbbbbbb | company | allow | `" + `Bash(echo a\\b *)` + "` |",
		"| `" + `Bash(rm\u001b[2J *)` + "` | `Bash(rm *)` | " + `r\u001b[0m\|x\u000aforged` + " |\n",
		"- New tools: `" + `mcp__x\u001b]0;title\u0007` + "`\n",
		"- Human-approved prompts by tool: `" + `T\u2066` + "` 1\n",
		"- company allow `" + `Bash(ls\u200b *)` + "`\n",
		"| cccccccccccc | company | " + `allow\u001b[2J` + " | `Bash(cat *)` |",
		"- company " + `allow\u001b[2J` + " `Bash(cat *)`\n",
		"- " + `x\u001b[31m` + "\n",
		"- " + `two\u000alines` + "\n",
	}
	for _, want := range wants {
		if !bytes.Contains(got, []byte(want)) {
			t.Errorf("report lacks escaped text %q:\n%s", want, got)
		}
	}
}

// SafeText is the exported entry point for callers that print call-derived text to a terminal.
func TestSafeTextExported(t *testing.T) {
	bidi := string(rune(0x202e)) // right-to-left override
	in := "\x1b[31m a" + bidi + "b `Bash(rm \\ *)`"
	want := `\u001b[31m a\u202eb ` + "`Bash(rm \\\\ *)`"
	if got := SafeText(in); got != want {
		t.Errorf("SafeText(%q) = %q, want %q", in, got, want)
	}
}
