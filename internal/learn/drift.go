package learn

import (
	"maps"
	"slices"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// drift summarizes the window against the last export. With no export yet, every tool
// is new and every human-approved prompt counts. Calls without a tool name are no tool.
func drift(all []toolcall.Call, p Params) Drift {
	since := func(t time.Time) bool { return p.LastExportAt.IsZero() || t.After(p.LastExportAt) }

	firstSeen := map[string]time.Time{}
	d := Drift{PromptsByTool: map[string]int{}}
	matched := map[rules.ScopedRule]bool{}
	for _, c := range all {
		if c.ToolName != "" {
			if first, ok := firstSeen[c.ToolName]; !ok || c.OccurredAt.Before(first) {
				firstSeen[c.ToolName] = c.OccurredAt
			}
			if c.HumanApproved() && since(c.OccurredAt) {
				d.PromptsByTool[c.ToolName]++
			}
		}
		if _, isFile := pathTool(c.ToolName); isFile && c.FilePath != "" && c.RepoPath == "" {
			d.UnresolvedCalls++
		}
		for _, sr := range rules.Evaluate(p.Existing, c).Matched {
			matched[sr] = true
		}
	}
	d.NewTools = newTools(firstSeen, since)
	d.StaleRules = staleRules(p.Existing, matched)
	return d
}

// newTools lists, sorted, the tools whose first call passes since.
func newTools(firstSeen map[string]time.Time, since func(time.Time) bool) []string {
	var out []string
	for _, tool := range slices.Sorted(maps.Keys(firstSeen)) {
		if since(firstSeen[tool]) {
			out = append(out, tool)
		}
	}
	return out
}

// staleRules lists existing allow and ask rules that decided no call in the window.
// Deny rules are never stale; they guard against calls that should not happen.
func staleRules(existing rules.Layers, matched map[rules.ScopedRule]bool) []rules.ScopedRule {
	var out []rules.ScopedRule
	for _, sr := range existing.Rules() {
		if sr.Behavior != rules.Deny && !matched[sr] {
			out = append(out, sr)
		}
	}
	return out
}
