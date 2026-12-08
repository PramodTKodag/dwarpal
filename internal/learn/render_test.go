package learn

import (
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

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

// hostile is a sender-chosen string that would clear the screen and forge a new line.
const hostile = "a\x1b[2J\n  fake"

func TestRenderTextEscapesSampleOnOneLine(t *testing.T) {
	set := SuggestionSet{Suggestions: []Suggestion{{
		ID:       "abc",
		Rule:     rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeCompany}, Behavior: rules.Allow, Rule: rules.Rule{Tool: "Bash", Specifier: "a *"}},
		Evidence: Evidence{Samples: []string{hostile}},
	}}}
	out := string(RenderText(set))
	want := `    samples: a\u001b[2J\u000a  fake` + "\n"
	if !strings.Contains(out, want) {
		t.Errorf("sample not rendered escaped on one line; output:\n%q", out)
	}
	assertNoControl(t, out)
}

// payload is a sender-chosen string that clears the screen and forges a line; escaped is
// what RenderText must print for it. Each field gets its own tag so a leak is attributable.
func payload(tag string) string { return tag + "\x1b[2J\nforged" }
func escaped(tag string) string { return tag + `\u001b[2J\u000aforged` }

func TestRenderTextEscapesEveryCallDerivedField(t *testing.T) {
	rule := rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: payload("repo")},
		Behavior: rules.Behavior(payload("behavior")),
		Rule:     rules.Rule{Tool: payload("tool"), Specifier: payload("spec")},
	}
	set := SuggestionSet{
		Suggestions: []Suggestion{{
			ID:       payload("id"),
			Rule:     rule,
			Evidence: Evidence{Calls: 1, Developers: 2, Repos: 3, PopupsRemoved: 4, Samples: []string{payload("sample1"), payload("sample2")}},
		}},
		Conflicts: []Conflict{{
			Candidate: rule,
			DenyRule:  rules.Rule{Tool: payload("denytool"), Specifier: payload("denyspec")},
			Reason:    payload("reason"),
		}},
		Drift: Drift{
			NewTools:        []string{payload("newtool")},
			PromptsByTool:   map[string]int{payload("prompttool"): 2},
			StaleRules:      []rules.ScopedRule{rule},
			UnresolvedCalls: 5,
		},
	}
	scopedRule := "repo " + escaped("repo") + " " + escaped("behavior") + " " + escaped("tool") + "(" + escaped("spec") + ")"
	want := strings.Join([]string{
		"Drift since last export",
		"  New tools: " + escaped("newtool"),
		"  Human-approved prompts by tool:",
		"    " + fmt.Sprintf("%-28s", escaped("prompttool")) + " 2",
		"  Stale rules:",
		"    " + scopedRule,
		"  Unresolved file calls: 5",
		"",
		"Suggestions (1)",
		"  " + escaped("id") + "  " + scopedRule,
		"    calls 1, developers 2, repos 3, pop-ups removed 4",
		"    samples: " + escaped("sample1") + " | " + escaped("sample2"),
		"",
		"Conflicts with the deny list (1)",
		"  " + scopedRule,
		"    denied by " + escaped("denytool") + "(" + escaped("denyspec") + "): " + escaped("reason"),
		"",
	}, "\n")

	got := string(RenderText(set))
	if lines, wantLines := strings.Count(got, "\n"), strings.Count(want, "\n"); lines != wantLines {
		t.Errorf("output has %d lines, want %d: a field forged or merged lines:\n%q", lines, wantLines, got)
	}
	if got != want {
		t.Errorf("output mismatch:\n got %q\nwant %q", got, want)
	}
	assertNoControl(t, got)
}

// assertNoControl fails when any line holds a non-graphic rune or an invalid byte. The
// line breaks RenderText writes itself separate the lines and are the only ones allowed.
func assertNoControl(t *testing.T, text string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if !utf8.ValidString(line) {
			t.Fatalf("line holds invalid UTF-8: %q", line)
		}
		for _, r := range line {
			if !unicode.IsGraphic(r) {
				t.Fatalf("line holds raw non-graphic rune %U: %q", r, line)
			}
		}
	}
}

func TestDriftNameTruncatesOnRuneBoundaries(t *testing.T) {
	name := "\xff" + strings.Repeat("é", 3*maxNameRunes)
	got := driftName(name)
	want := `\xff` + strings.Repeat("é", maxNameRunes-2) + "…"
	if got != want {
		t.Errorf("driftName = %q, want %q", got, want)
	}
	if strings.ContainsRune(got, utf8.RuneError) {
		t.Errorf("driftName %q holds U+FFFD instead of the escaped invalid byte", got)
	}
}

func TestRenderTextCapsDriftLists(t *testing.T) {
	long := strings.Repeat("t", 3*maxNameRunes)
	d := Drift{PromptsByTool: map[string]int{}}
	for i := range maxListedTools + 5 {
		d.NewTools = append(d.NewTools, fmt.Sprintf("tool%02d", i))
		d.PromptsByTool[fmt.Sprintf("tool%02d", i)] = 1
	}
	d.NewTools[0] = long
	out := string(RenderText(SuggestionSet{Drift: d}))

	if strings.Contains(out, long) {
		t.Error("over-long tool name printed in full")
	}
	if !strings.Contains(out, strings.Repeat("t", maxNameRunes-1)+"…") {
		t.Error("over-long tool name not truncated with an ellipsis")
	}
	if got := strings.Count(out, "and 5 more"); got != 2 {
		t.Errorf("want the 5 uncounted tools reported in both drift lists, got %d mentions:\n%s", got, out)
	}
	if strings.Contains(out, fmt.Sprintf("tool%02d", maxListedTools+4)) {
		t.Error("tool past the cap was printed")
	}
}

func TestRenderTextEmptySet(t *testing.T) {
	out := string(RenderText(SuggestionSet{}))
	for _, want := range []string{"New tools: none", "prompts by tool: none", "Stale rules: none", "Suggestions (0)", "Conflicts with the deny list (0)"} {
		if !strings.Contains(out, want) {
			t.Errorf("empty set output lacks %q:\n%s", want, out)
		}
	}
}
