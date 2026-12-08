package rules

import (
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/bashcmd"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// Result is the outcome of evaluating rules against one call.
type Result struct {
	Outcome Outcome
	Matched []ScopedRule // rules that decided the outcome
	// Unverifiable holds the path rules that could not be evaluated: "./p" and cwd-relative
	// allow rules (bare names outside a resolved repo path, "src/**"), "/p" rules from the company
	// file or on an unresolved repo path or one leaving the repo, and "//p" or "~/p" rules
	// against a relative file path. They never match. An unverifiable deny or ask does not
	// block an allow, so replay must surface them next to the outcome.
	Unverifiable []ScopedRule
}

// Evaluate applies company + the call's repo layer to one call, with Claude Code semantics:
// deny, then ask, then allow; the first category with a match decides.
func Evaluate(l Layers, c toolcall.Call) Result {
	ev := newEvaluation(c)
	candidates := applicable(l, c.Repo)
	order := []struct {
		behavior Behavior
		outcome  Outcome
	}{{Deny, OutcomeDeny}, {Ask, OutcomeAsk}, {Allow, OutcomeAllow}}
	for _, o := range order {
		var rs []ScopedRule
		for _, sr := range candidates {
			if sr.Behavior == o.behavior {
				rs = append(rs, sr)
			}
		}
		if matched := ev.match(o.behavior, rs); len(matched) > 0 {
			return Result{Outcome: o.outcome, Matched: sortedUnique(matched), Unverifiable: sortedUnique(ev.unverifiable)}
		}
	}
	return Result{Outcome: OutcomeNoMatch, Unverifiable: sortedUnique(ev.unverifiable)}
}

// applicable returns the company rules plus the rules of the call's repo.
func applicable(l Layers, repo string) []ScopedRule {
	var out []ScopedRule
	add := func(scope Scope, s Set) {
		for _, b := range behaviors {
			for _, r := range s.list(b) {
				out = append(out, ScopedRule{Scope: scope, Behavior: b, Rule: r})
			}
		}
	}
	add(Scope{Kind: ScopeCompany}, l.Company)
	if repo != "" {
		if s, ok := l.Repos[repo]; ok {
			add(Scope{Kind: ScopeRepo, Repo: repo}, s)
		}
	}
	return out
}

func sortedUnique(rs []ScopedRule) []ScopedRule {
	if len(rs) == 0 {
		return nil
	}
	out := slices.Clone(rs)
	slices.SortFunc(out, CompareScoped)
	return slices.CompactFunc(out, func(a, b ScopedRule) bool { return a == b })
}

// evaluation holds per-call state shared across behaviors.
type evaluation struct {
	call         toolcall.Call
	bash         []bashcmd.Command
	bashParsed   bool
	unverifiable []ScopedRule
}

func newEvaluation(c toolcall.Call) *evaluation {
	ev := &evaluation{call: c}
	if c.ToolName == "Bash" {
		cmds, err := bashcmd.Split(c.Command)
		ev.bashParsed = err == nil
		if err != nil {
			// Unparseable: deny and ask still match the raw text; allow never does.
			cmds = []bashcmd.Command{{Text: strings.TrimSpace(c.Command)}}
		}
		ev.bash = cmds
	}
	return ev
}

// match returns the rules of one behavior that match the call.
func (ev *evaluation) match(b Behavior, rs []ScopedRule) []ScopedRule {
	if ev.call.ToolName == "Bash" {
		return ev.matchBash(b, rs)
	}
	var out []ScopedRule
	for _, sr := range rs {
		switch matchOne(sr, ev.call) {
		case matchYes:
			out = append(out, sr)
		case matchUnknown:
			ev.unverifiable = append(ev.unverifiable, sr)
		}
	}
	return out
}

type matchResult int

const (
	matchNo matchResult = iota
	matchYes
	matchUnknown
)

// matchOne evaluates one non-Bash rule against a call.
func matchOne(sr ScopedRule, c toolcall.Call) matchResult {
	r := sr.Rule
	switch {
	case r.Tool == "Read" || r.Tool == "Edit":
		return matchPathRule(sr, c)
	case r.Tool == "WebFetch":
		return boolMatch(c.ToolName == "WebFetch" && matchWebFetch(r.Specifier, sr.Behavior, c.URLDomain))
	case strings.HasPrefix(r.Tool, "mcp__"):
		return boolMatch(r.Specifier == "" && matchMCP(r.Tool, c.ToolName))
	default:
		// Write(...), Grep(...), Glob(...) and other specifiers never match; bare tool names match exactly.
		return boolMatch(r.Specifier == "" && r.Tool == c.ToolName)
	}
}

func boolMatch(ok bool) matchResult {
	if ok {
		return matchYes
	}
	return matchNo
}

// matchWebFetch applies domain: rules. Matching is case-insensitive; "*.x.com" covers
// subdomains at any depth but not the apex. A trailing dot (a fully qualified name) names
// the same host, so it is ignored on both sides. "domain:*" is not documented: deny and ask
// take it to cover every host (the safe direction); allow takes it to cover none.
func matchWebFetch(spec string, b Behavior, host string) bool {
	if spec == "" {
		return true
	}
	domain, ok := strings.CutPrefix(spec, "domain:")
	domain, host = canonicalHost(domain), canonicalHost(host)
	if !ok || domain == "" || host == "" {
		return false
	}
	if domain == "*" {
		return b != Allow
	}
	if suffix, wild := strings.CutPrefix(domain, "*"); wild {
		return strings.HasPrefix(suffix, ".") && strings.HasSuffix(host, suffix) && len(host) > len(suffix)
	}
	return host == domain
}

func canonicalHost(h string) string {
	return strings.TrimSuffix(strings.ToLower(h), ".")
}

// matchMCP accepts mcp__s, mcp__s__* and mcp__s__t. A rule must name a server: "mcp__*"
// and "mcp__" match nothing, so no rule covers every MCP tool.
func matchMCP(ruleTool, callTool string) bool {
	name, _ := strings.CutPrefix(ruleTool, "mcp__")
	server, tool, hasTool := strings.Cut(name, "__")
	if server == "" || strings.Contains(server, "*") {
		return false
	}
	if !hasTool || tool == "*" {
		return strings.HasPrefix(callTool, "mcp__"+server+"__")
	}
	return ruleTool == callTool
}
