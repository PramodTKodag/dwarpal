package replay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// repoRootNote is printed with every report: Claude Code loads a repo's .claude/settings.json
// only when the session starts at the repository root.
const repoRootNote = "Repo rules apply only when a Claude Code session starts at the repository root."

// maxListed caps the calls listed per section in the text report. JSON lists all of them.
const maxListed = 20

// RenderText renders the report for a terminal. Every call- and rule-derived string (command,
// path, domain, tool name, repo, rule) is escaped by safeText, so a hostile value cannot inject
// terminal control sequences, forge report lines or reorder text with bidi runes.
func RenderText(r Report) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "Replayed %d calls.\n\n", r.TotalCalls)
	fmt.Fprintf(&b, "Pop-ups removed: %d\n", r.PopupsRemoved)
	writeItems(&b, "Over-broad", r.OverBroad)
	writeItems(&b, "Newly blocked", r.NewlyBlocked)
	writeRules(&b, "Stale rules", r.Stale)
	writeRules(&b, "Unverifiable rules", r.Unverifiable)
	if r.Passed() {
		b.WriteString("\nResult: PASSED\n")
	} else {
		b.WriteString("\nResult: FAILED (over-broad rules allow calls a human rejected)\n")
	}
	fmt.Fprintf(&b, "\nNote: %s\n", repoRootNote)
	return b.Bytes()
}

func writeItems(b *bytes.Buffer, title string, items []Item) {
	fmt.Fprintf(b, "%s: %d\n", title, len(items))
	for i, it := range items {
		if i == maxListed {
			fmt.Fprintf(b, "  ... and %d more\n", len(items)-maxListed)
			return
		}
		fmt.Fprintf(b, "  - %s: %s", safeText(it.Call.ToolName), safeText(target(it.Call)))
		if it.Call.Repo != "" {
			fmt.Fprintf(b, " (%s)", safeText(it.Call.Repo))
		}
		b.WriteString("\n")
		for _, r := range it.Rules {
			fmt.Fprintf(b, "      by %s\n", ruleLabel(r))
		}
	}
}

func writeRules(b *bytes.Buffer, title string, rs []rules.ScopedRule) {
	fmt.Fprintf(b, "%s: %d\n", title, len(rs))
	for _, r := range rs {
		fmt.Fprintf(b, "  - %s\n", ruleLabel(r))
	}
}

// target is the most specific thing the call acted on. It is raw: escape it for a terminal.
func target(c toolcall.Call) string {
	switch {
	case c.Command != "":
		return c.Command
	case c.RepoPath != "":
		return c.RepoPath
	case c.FilePath != "":
		return c.FilePath
	case c.URLDomain != "":
		return c.URLDomain
	default:
		return "(no target)"
	}
}

// ruleLabel renders a scoped rule for a terminal, escaped.
func ruleLabel(r rules.ScopedRule) string {
	return fmt.Sprintf("%s %s %s", scopeLabel(r.Scope), safeText(string(r.Behavior)), safeText(r.Rule.String()))
}

func scopeLabel(s rules.Scope) string {
	if s.Kind == rules.ScopeRepo {
		return "repo " + safeText(s.Repo)
	}
	return "company"
}

// safeText makes call- and rule-derived text safe to print on one terminal line. Every rune that
// is not graphic (controls, line separators, zero-width, bidi and other format runes) becomes
// \uXXXX, or \UXXXXXXXX above the basic plane; every invalid UTF-8 byte becomes \xNN; and a
// backslash becomes \\, so literal text can never pass for an escape. It matches the learn
// package's escaper; replay may not import learn.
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

type jsonReport struct {
	Passed        bool       `json:"passed"`
	TotalCalls    int        `json:"total_calls"`
	PopupsRemoved int        `json:"popups_removed"`
	OverBroad     []jsonItem `json:"over_broad"`
	NewlyBlocked  []jsonItem `json:"newly_blocked"`
	Stale         []jsonRule `json:"stale"`
	Unverifiable  []jsonRule `json:"unverifiable"`
	Notes         []string   `json:"notes"`
}

type jsonItem struct {
	ToolUseID      string     `json:"tool_use_id"`
	OccurredAt     string     `json:"occurred_at"`
	Repo           string     `json:"repo,omitempty"`
	ToolName       string     `json:"tool_name"`
	Target         string     `json:"target"`
	Decision       string     `json:"decision"`
	DecisionSource string     `json:"decision_source"`
	Rules          []jsonRule `json:"rules"`
}

type jsonRule struct {
	Scope    string `json:"scope"`
	Repo     string `json:"repo,omitempty"`
	Behavior string `json:"behavior"`
	Rule     string `json:"rule"`
}

// RenderJSON renders the report as indented JSON with a trailing newline. Lists are never null.
// Strings stay raw: encoding/json escapes control runes. The user pseudonym is left out: the
// report is for reviewing rules, not people.
func RenderJSON(r Report) ([]byte, error) {
	out := jsonReport{
		Passed:        r.Passed(),
		TotalCalls:    r.TotalCalls,
		PopupsRemoved: r.PopupsRemoved,
		OverBroad:     toJSONItems(r.OverBroad),
		NewlyBlocked:  toJSONItems(r.NewlyBlocked),
		Stale:         toJSONRules(r.Stale),
		Unverifiable:  toJSONRules(r.Unverifiable),
		Notes:         []string{repoRootNote},
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("render replay json: %w", err)
	}
	return append(data, '\n'), nil
}

func toJSONItems(items []Item) []jsonItem {
	out := make([]jsonItem, 0, len(items))
	for _, it := range items {
		out = append(out, jsonItem{
			ToolUseID:      it.Call.ToolUseID,
			OccurredAt:     it.Call.OccurredAt.UTC().Format(time.RFC3339Nano),
			Repo:           it.Call.Repo,
			ToolName:       it.Call.ToolName,
			Target:         target(it.Call),
			Decision:       string(it.Call.Decision),
			DecisionSource: string(it.Call.DecisionSource),
			Rules:          toJSONRules(it.Rules),
		})
	}
	return out
}

func toJSONRules(rs []rules.ScopedRule) []jsonRule {
	out := make([]jsonRule, 0, len(rs))
	for _, r := range rs {
		out = append(out, jsonRule{
			Scope:    string(r.Scope.Kind),
			Repo:     r.Scope.Repo,
			Behavior: string(r.Behavior),
			Rule:     r.Rule.String(),
		})
	}
	return out
}
