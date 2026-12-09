package rules

import (
	"path"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var (
	readTools = []string{"Read", "Grep", "Glob"}
	editTools = []string{"Edit", "Write", "NotebookEdit", "MultiEdit"}
)

// matchPathRule applies a Read or Edit rule. Read rules cover Read, Grep and Glob;
// Edit rules cover Edit, Write, NotebookEdit and MultiEdit; a Read deny also blocks edits.
func matchPathRule(sr ScopedRule, c toolcall.Call) matchResult {
	if !pathRuleCovers(sr.Rule, sr.Behavior, c.ToolName) {
		return matchNo
	}
	if sr.Rule.Specifier == "" {
		return matchYes
	}
	if c.FilePath == "" {
		return matchNo
	}
	return matchPathSpec(sr, c)
}

// pathRuleCovers reports whether a Read or Edit rule with behavior b applies to tool.
func pathRuleCovers(r Rule, b Behavior, tool string) bool {
	switch r.Tool {
	case "Read":
		return slices.Contains(readTools, tool) || (b == Deny && slices.Contains(editTools, tool))
	case "Edit":
		return slices.Contains(editTools, tool)
	default:
		return false
	}
}

// matchPathSpec resolves the specifier's anchor and matches the call's path against it.
func matchPathSpec(sr ScopedRule, c toolcall.Call) matchResult {
	spec := sr.Rule.Specifier
	switch {
	case strings.HasPrefix(spec, "//"), strings.HasPrefix(spec, "~/"):
		return matchFromRoot(spec, c.FilePath)
	case strings.HasPrefix(spec, "/"):
		return matchRepoRoot(sr, c.RepoPath)
	case strings.HasPrefix(spec, "./"):
		return matchUnknown // relative to the session cwd, which telemetry does not carry
	case sr.Behavior != Allow:
		// Deny and ask: a bare name or "src/**" matches at any depth of the absolute path.
		return boolMatch(matchAnywhere(spec, splitPath(normalizeAbs(c.FilePath))))
	case !strings.Contains(strings.TrimSuffix(spec, "/"), "/"):
		return matchBareNameAllow(sr, c.RepoPath)
	default:
		return matchUnknown // allow "src/**" is anchored to the session cwd
	}
}

// matchBareNameAllow applies an allow rule with a bare name ("config", "*.json"). A bare name
// is relative to the cwd and matches at any depth below it. A repo rule's file loads only when
// the session starts at the repo root, so the cwd is the repo root and the name is matched
// against the repo path. Elsewhere the cwd is unknown and the rule is unverifiable.
func matchBareNameAllow(sr ScopedRule, repoPath string) matchResult {
	segs, ok := repoSegments(sr, repoPath)
	if !ok {
		return matchUnknown
	}
	return boolMatch(matchAnywhere(sr.Rule.Specifier, segs))
}

// matchFromRoot applies a "//p" (absolute) or "~/p" (home) rule. The call path must be
// absolute; a relative one cannot be placed, so the rule is unverifiable.
func matchFromRoot(spec, filePath string) matchResult {
	p := normalizeAbs(filePath)
	if !strings.HasPrefix(p, "/") {
		return matchUnknown
	}
	segs := splitPath(p)
	if rest, isHome := strings.CutPrefix(spec, "~/"); isHome {
		home, ok := underHome(segs)
		return boolMatch(ok && matchAnchored(rest, home))
	}
	return boolMatch(matchAnchored(spec[2:], segs))
}

// matchRepoRoot applies a "/p" rule. "/p" is relative to the settings source: for a repo's
// .claude/settings.json that is the repo root (the file only loads when the session starts
// there). For the company file it is not a repo, so the rule is unverifiable, as it is when
// the call's repo path is unknown or escapes the repo.
func matchRepoRoot(sr ScopedRule, repoPath string) matchResult {
	segs, ok := repoSegments(sr, repoPath)
	if !ok {
		return matchUnknown
	}
	return boolMatch(matchAnchored(sr.Rule.Specifier[1:], segs))
}

// repoSegments returns the call's repo-relative path segments for a repo-scoped rule.
// ok is false for a company rule, an unresolved repo path, or a path that leaves the repo.
func repoSegments(sr ScopedRule, repoPath string) ([]string, bool) {
	if sr.Scope.Kind != ScopeRepo || repoPath == "" {
		return nil, false
	}
	rel := path.Clean(strings.ReplaceAll(repoPath, `\`, "/"))
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, false
	}
	return splitPath(rel), true
}

// normalizeAbs turns "C:\Users\x\f" into "/c/Users/x/f", leaves POSIX paths alone, and
// resolves "." and ".." so "/tmp/../home/u/.ssh/id" is matched as "/home/u/.ssh/id".
func normalizeAbs(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if len(p) >= 3 && p[1] == ':' && p[2] == '/' {
		p = "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return path.Clean(p)
}

func splitPath(p string) []string {
	var segs []string
	for s := range strings.SplitSeq(p, "/") {
		if s != "" && s != "." {
			segs = append(segs, s)
		}
	}
	return segs
}

// underHome strips /Users/<x>, /home/<x> or /c/Users/<x> from an absolute path.
func underHome(segs []string) ([]string, bool) {
	switch {
	case len(segs) > 2 && (segs[0] == "Users" || segs[0] == "home"):
		return segs[2:], true
	case len(segs) > 3 && segs[0] == "c" && segs[1] == "Users":
		return segs[3:], true
	default:
		return nil, false
	}
}

// matchAnchored matches a gitignore pattern anchored at the start of segs.
// A pattern ending in "/" names a directory and matches everything inside it; an empty
// pattern ("~/", "//", "/") names the anchor directory itself.
func matchAnchored(pattern string, segs []string) bool {
	pat := splitPath(pattern)
	if pattern == "" || strings.HasSuffix(pattern, "/") {
		pat = append(pat, "**")
	}
	return matchSegments(pat, segs)
}

// matchAnywhere matches an unanchored pattern starting at any segment.
func matchAnywhere(pattern string, segs []string) bool {
	for i := range segs {
		if matchAnchored(pattern, segs[i:]) {
			return true
		}
	}
	return false
}

// matchSegments matches pattern segments against path segments. "**" matches zero or
// more segments, except a trailing "**", which needs at least one. Results are memoized per
// (pattern, path) position, so a hostile pattern with many "**" stays polynomial.
func matchSegments(pat, segs []string) bool {
	m := segmentMatcher{pat: pat, segs: segs, memo: make([]matchMemo, (len(pat)+1)*(len(segs)+1))}
	return m.at(0, 0)
}

type matchMemo uint8

const (
	memoUnknown matchMemo = iota
	memoMatch
	memoNoMatch
)

type segmentMatcher struct {
	pat, segs []string
	memo      []matchMemo // index p*(len(segs)+1)+s
}

// at reports whether pat[p:] matches segs[s:].
func (m *segmentMatcher) at(p, s int) bool {
	key := p*(len(m.segs)+1) + s
	if m.memo[key] == memoUnknown {
		m.memo[key] = memoNoMatch
		if m.compute(p, s) {
			m.memo[key] = memoMatch
		}
	}
	return m.memo[key] == memoMatch
}

func (m *segmentMatcher) compute(p, s int) bool {
	pat, segs := m.pat[p:], m.segs[s:]
	switch {
	case len(pat) == 0:
		return len(segs) == 0
	case pat[0] == "**" && len(pat) == 1:
		return len(segs) > 0
	case pat[0] == "**":
		for i := s; i <= len(m.segs); i++ {
			if m.at(p+1, i) {
				return true
			}
		}
		return false
	case len(segs) == 0:
		return false
	}
	ok, err := path.Match(pat[0], segs[0])
	return err == nil && ok && m.at(p+1, s+1)
}
