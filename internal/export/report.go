package export

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// RenderReport renders report.md: replay results, evidence per rule, deny-list conflicts,
// drift, warnings and where to ship each file. It lists every suggestion in set; the caller
// passes only the suggestions it wrote. includeCompany says whether the export wrote the company
// file: without it, shipping covers only the repo files and the next run is dwarpal report. Every rule, tool, repo, reason and warning string is
// escaped by safeText, so a hostile value cannot inject terminal control sequences, forge
// report lines or reorder text with bidi runes.
func RenderReport(set learn.SuggestionSet, rep replay.Report, warnings []string, includeCompany bool) []byte {
	var b bytes.Buffer
	b.WriteString("# Dwarpal export report\n\n")
	fmt.Fprintf(&b, "Suggestion set created %s.\n", set.CreatedAt.UTC().Format(time.RFC3339))
	writeReplay(&b, rep)
	writeSuggestions(&b, set.Suggestions)
	writeConflicts(&b, set.Conflicts)
	writeDrift(&b, set.Drift)
	writeWarnings(&b, warnings)
	writeShipping(&b, includeCompany)
	return b.Bytes()
}

func writeReplay(b *bytes.Buffer, rep replay.Report) {
	result := "Passed"
	if !rep.Passed() {
		result = "Failed"
	}
	b.WriteString("\n## Replay\n\n| Check | Result |\n|---|---|\n")
	fmt.Fprintf(b, "| Calls replayed | %d |\n", rep.TotalCalls)
	fmt.Fprintf(b, "| Pop-ups removed | %d |\n", rep.PopupsRemoved)
	fmt.Fprintf(b, "| Over-broad rules | %d |\n", len(rep.OverBroad))
	fmt.Fprintf(b, "| Newly blocked calls | %d |\n", len(rep.NewlyBlocked))
	fmt.Fprintf(b, "| Stale rules | %d |\n", len(rep.Stale))
	fmt.Fprintf(b, "| Unverifiable rules | %d |\n", len(rep.Unverifiable))
	fmt.Fprintf(b, "| Result | %s |\n", result)
	if len(rep.NewlyBlocked) > 0 {
		b.WriteString("\nRun `dwarpal replay` to list the newly blocked calls.\n")
	}
	writeRuleList(b, "Stale rules (matched no call; never removed automatically)", rep.Stale)
	writeRuleList(b, "Unverifiable rules (relative paths; telemetry has no working directory)", rep.Unverifiable)
}

func writeRuleList(b *bytes.Buffer, title string, rs []rules.ScopedRule) {
	if len(rs) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s:\n\n", title)
	for _, r := range rs {
		fmt.Fprintf(b, "- %s %s %s\n", scopeLabel(r.Scope), safeText(string(r.Behavior)), codeSpan(r.Rule.String()))
	}
}

func writeSuggestions(b *bytes.Buffer, suggestions []learn.Suggestion) {
	b.WriteString("\n## Rules added\n\n")
	if len(suggestions) == 0 {
		b.WriteString("None.\n")
		return
	}
	b.WriteString("| ID | Scope | Behavior | Rule | Calls | Developers | Repos | Pop-ups removed |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|\n")
	for _, s := range suggestions {
		fmt.Fprintf(b, "| %s | %s | %s | %s | %d | %d | %d | %d |\n",
			tableCell(s.ID), escapePipes(scopeLabel(s.Rule.Scope)), tableCell(string(s.Rule.Behavior)), tableCodeSpan(s.Rule.Rule.String()),
			s.Evidence.Calls, s.Evidence.Developers, s.Evidence.Repos, s.Evidence.PopupsRemoved)
	}
}

func writeConflicts(b *bytes.Buffer, conflicts []learn.Conflict) {
	b.WriteString("\n## Deny-list conflicts (never suggested)\n\n")
	if len(conflicts) == 0 {
		b.WriteString("None.\n")
		return
	}
	b.WriteString("| Candidate | Deny rule | Reason |\n|---|---|---|\n")
	for _, c := range conflicts {
		fmt.Fprintf(b, "| %s | %s | %s |\n",
			tableCodeSpan(c.Candidate.Rule.String()), tableCodeSpan(c.DenyRule.String()), tableCell(c.Reason))
	}
}

func writeDrift(b *bytes.Buffer, d learn.Drift) {
	b.WriteString("\n## Drift since the last export\n\n")
	newTools := "none"
	if len(d.NewTools) > 0 {
		spans := make([]string, 0, len(d.NewTools))
		for _, tool := range d.NewTools {
			spans = append(spans, codeSpan(tool))
		}
		newTools = strings.Join(spans, ", ")
	}
	fmt.Fprintf(b, "- New tools: %s\n", newTools)
	prompts := "none"
	if len(d.PromptsByTool) > 0 {
		parts := make([]string, 0, len(d.PromptsByTool))
		for _, tool := range slices.Sorted(maps.Keys(d.PromptsByTool)) {
			parts = append(parts, fmt.Sprintf("%s %d", codeSpan(tool), d.PromptsByTool[tool]))
		}
		prompts = strings.Join(parts, ", ")
	}
	fmt.Fprintf(b, "- Human-approved prompts by tool: %s\n", prompts)
	fmt.Fprintf(b, "- Stale rules: %d\n", len(d.StaleRules))
	fmt.Fprintf(b, "- Calls with no resolved repo path: %d\n", d.UnresolvedCalls)
}

func writeWarnings(b *bytes.Buffer, warnings []string) {
	b.WriteString("\n## Warnings\n\n")
	if len(warnings) == 0 {
		b.WriteString("None.\n")
		return
	}
	for _, w := range warnings {
		fmt.Fprintf(b, "- %s\n", safeText(w))
	}
}

func writeShipping(b *bytes.Buffer, includeCompany bool) {
	b.WriteString(`
## Shipping

Review ` + "`diff.patch`" + ` first. Dwarpal never writes outside this export folder.

- Repo files: copy each ` + "`repos/<host>/<owner>/<repo>/.claude/settings.json`" + ` into that repository and open a pull request.
`)
	if !includeCompany {
		b.WriteString(`
## Running the next report

Run ` + "`" + BinaryReportCommand + "`" + ` to build the next report.
`)
		return
	}
	b.WriteString(`- Company file: deploy ` + "`company/managed-settings.json`" + ` through MDM to:
  - macOS: ` + "`/Library/Application Support/ClaudeCode/managed-settings.json`" + `
  - Linux: ` + "`/etc/claude-code/managed-settings.json`" + `
  - Windows: ` + "`C:\\Program Files\\ClaudeCode\\managed-settings.json`" + `

## Running the next export

Run ` + "`dwarpal suggest`" + ` and ` + "`dwarpal replay`" + ` first, then export:

- Binary: ` + "`" + BinaryExportCommand + "`" + `
- Docker Compose: ` + "`" + ComposeExportCommand + "`" + `
`)
}

// BinaryReportCommand is the solo run shown in a report without the company file.
const BinaryReportCommand = "dwarpal report --repos ~/code --out ./dwarpal-out"

// Example export invocations, shown in report.md and in the export command help.
const (
	BinaryExportCommand  = "dwarpal export --repos ~/code --out ./dwarpal-out"
	ComposeExportCommand = "docker compose run --rm -v ~/code:/repos:ro -v ./dwarpal-out:/out dwarpal export --repos /repos --out /out"
)

func scopeLabel(s rules.Scope) string {
	if s.Kind == rules.ScopeRepo {
		return "repo " + codeSpan(s.Repo)
	}
	return "company"
}

// codeSpan wraps s, escaped by safeText, in a Markdown code span that survives backticks in s.
// safeText already turns CR and LF into \u000d and \u000a, so the span stays on one line.
func codeSpan(s string) string {
	return CodeSpan(safeText(s))
}

// CodeSpan wraps s in a Markdown code span that survives backticks in s, so a repo name or rule
// interpolated into a warning cannot render as a link or emphasis in report.md. It does not
// escape unsafe runes: RenderReport escapes every warning, and any other display of the result
// must escape it too.
func CodeSpan(s string) string {
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	if fence == "`" {
		return fence + s + fence
	}
	return fence + " " + s + " " + fence
}

// tableCell escapes plain text for a Markdown table cell: safeText, then pipes.
func tableCell(s string) string {
	return escapePipes(safeText(s))
}

// tableCodeSpan is codeSpan for a Markdown table cell. codeSpan already applied safeText, so
// only pipes are escaped here; escaping twice would double every backslash.
func tableCodeSpan(s string) string {
	return escapePipes(codeSpan(s))
}

// escapePipes escapes pipes so a value cannot break a Markdown table row. GitHub Flavored
// Markdown needs the escape inside code spans too, and renders it as a plain pipe.
func escapePipes(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}

// SafeText escapes s for one line of a terminal exactly as report.md is escaped (see safeText).
// It is for callers outside this package that print call- or rule-derived text, such as the
// warnings and file names of an export, so they never need a second copy of the escaper.
func SafeText(s string) string { return safeText(s) }

// safeText makes call- and rule-derived text safe to show on one line of a terminal or editor.
// Every rune that is not graphic (controls, line separators, zero-width, bidi and other format
// runes) becomes \uXXXX, or \UXXXXXXXX above the basic plane; every invalid UTF-8 byte becomes
// \xNN; and a backslash becomes \\, so literal text can never pass for an escape. It matches the
// replay and learn escapers rune for rune; theirs are unexported, so export keeps its own copy.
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
