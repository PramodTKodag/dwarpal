package learn

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

const (
	// maxListedTools caps each drift list: tool names are chosen by whoever sends
	// telemetry, so an unbounded list would let a sender flood the report.
	maxListedTools = 10
	// maxNameRunes caps one printed drift tool name.
	maxNameRunes = 64
)

// RenderText prints the drift summary first, then suggestions, then deny-list conflicts.
// Output is deterministic for golden tests. Every string that comes from a call (samples,
// tool names, repos, reasons, rules) is escaped by safeText, so a hostile sender cannot
// inject terminal escapes or forge report lines.
func RenderText(s SuggestionSet) []byte {
	var b bytes.Buffer
	renderDrift(&b, s.Drift)
	renderSuggestions(&b, s.Suggestions)
	renderConflicts(&b, s.Conflicts)
	return b.Bytes()
}

func renderDrift(b *bytes.Buffer, d Drift) {
	b.WriteString("Drift since last export\n")
	fmt.Fprintf(b, "  New tools: %s\n", orNone(cappedNames(d.NewTools)))

	b.WriteString("  Human-approved prompts by tool:")
	tools := slices.Sorted(maps.Keys(d.PromptsByTool))
	if len(tools) == 0 {
		b.WriteString(" none")
	}
	b.WriteString("\n")
	for _, tool := range tools[:min(len(tools), maxListedTools)] {
		fmt.Fprintf(b, "    %-28s %d\n", driftName(tool), d.PromptsByTool[tool])
	}
	if extra := len(tools) - maxListedTools; extra > 0 {
		fmt.Fprintf(b, "    ... and %d more\n", extra)
	}

	b.WriteString("  Stale rules:")
	if len(d.StaleRules) == 0 {
		b.WriteString(" none")
	}
	b.WriteString("\n")
	for _, sr := range d.StaleRules {
		fmt.Fprintf(b, "    %s\n", scoped(sr))
	}
	fmt.Fprintf(b, "  Unresolved file calls: %d\n", d.UnresolvedCalls)
}

func renderSuggestions(b *bytes.Buffer, suggestions []Suggestion) {
	fmt.Fprintf(b, "\nSuggestions (%d)\n", len(suggestions))
	for _, sg := range suggestions {
		e := sg.Evidence
		samples := make([]string, len(e.Samples))
		for i, sample := range e.Samples {
			samples[i] = safeText(sample)
		}
		fmt.Fprintf(b, "  %s  %s\n", safeText(sg.ID), scoped(sg.Rule))
		fmt.Fprintf(b, "    calls %d, developers %d, repos %d, pop-ups removed %d\n", e.Calls, e.Developers, e.Repos, e.PopupsRemoved)
		fmt.Fprintf(b, "    samples: %s\n", strings.Join(samples, " | "))
	}
}

func renderConflicts(b *bytes.Buffer, conflicts []Conflict) {
	fmt.Fprintf(b, "\nConflicts with the deny list (%d)\n", len(conflicts))
	for _, c := range conflicts {
		fmt.Fprintf(b, "  %s\n", scoped(c.Candidate))
		fmt.Fprintf(b, "    denied by %s: %s\n", safeText(c.DenyRule.String()), safeText(c.Reason))
	}
}

// scoped formats a rule as "<scope> <behavior> <rule>", escaping the repo and the rule text.
func scoped(sr rules.ScopedRule) string {
	scope := string(rules.ScopeCompany)
	if sr.Scope.Kind == rules.ScopeRepo {
		scope = "repo " + safeText(sr.Scope.Repo)
	}
	return fmt.Sprintf("%s %s %s", scope, safeText(string(sr.Behavior)), safeText(sr.Rule.String()))
}

// cappedNames joins up to maxListedTools drift tool names and counts the rest.
func cappedNames(names []string) string {
	shown := make([]string, 0, maxListedTools+1)
	for _, name := range names[:min(len(names), maxListedTools)] {
		shown = append(shown, driftName(name))
	}
	if extra := len(names) - maxListedTools; extra > 0 {
		shown = append(shown, fmt.Sprintf("... and %d more", extra))
	}
	return strings.Join(shown, ", ")
}

// driftName escapes a sender-chosen tool name after cutting it to maxNameRunes characters.
// A character is a rune or one invalid byte, so the cut never splits a rune and an invalid
// byte stays visible as its \xNN escape.
func driftName(name string) string {
	chars, cut := 0, 0
	for end := 0; end < len(name); chars++ {
		if chars == maxNameRunes-1 {
			cut = end
		}
		_, size := utf8.DecodeRuneInString(name[end:])
		end += size
	}
	if chars > maxNameRunes {
		return safeText(name[:cut]) + "…"
	}
	return safeText(name)
}

// safeText makes call-derived text safe to print on one terminal line. Every rune that is
// not graphic (controls, line separators, zero-width and bidi formatting runes) becomes
// \uXXXX, or \UXXXXXXXX above the basic plane; every invalid UTF-8 byte becomes \xNN; and a
// backslash becomes \\, so literal text can never pass for an escape.
func safeText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\\':
			b.WriteString(`\\`)
		case unicode.IsGraphic(r):
			b.WriteRune(r)
		case r > 0xFFFF:
			fmt.Fprintf(&b, `\U%08x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		i += size
	}
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
