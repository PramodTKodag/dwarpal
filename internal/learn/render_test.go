package learn

import (
	"fmt"
	"strings"
	"testing"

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

func TestRenderTextEscapesEveryCallDerivedField(t *testing.T) {
	bad := rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: "r\x1b]0;x\x07"},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash\r", Specifier: "x\u202ey"},
	}
	set := SuggestionSet{
		Suggestions: []Suggestion{{ID: "i", Rule: bad}},
		Conflicts:   []Conflict{{Candidate: bad, DenyRule: rules.Rule{Tool: "Read", Specifier: "\x1b"}, Reason: "why\nforged"}},
		Drift: Drift{
			NewTools:      []string{"tool\x1b[0m"},
			PromptsByTool: map[string]int{"other\r\ntool": 2},
			StaleRules:    []rules.ScopedRule{bad},
		},
	}
	assertNoControl(t, string(RenderText(set)))
}

// assertNoControl fails when text holds anything but newline, or a bidi or other
// non-graphic rune: only RenderText's own line breaks may reach the terminal.
func assertNoControl(t *testing.T, text string) {
	t.Helper()
	for _, r := range strings.ReplaceAll(text, "\n", "") {
		if safeText(string(r)) != string(r) {
			t.Fatalf("output holds raw non-graphic rune %U:\n%q", r, text)
		}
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
