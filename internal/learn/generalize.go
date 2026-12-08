package learn

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/PramodTKodag/dwarpal/internal/bashcmd"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var (
	readTools = []string{"Read", "Grep", "Glob"}
	editTools = []string{"Edit", "Write", "NotebookEdit", "MultiEdit"}

	// webHost is the only host shape learned: lowercase DNS labels with at least one dot and
	// a last label that starts with a letter. It keeps masked ("***"), wildcard, malformed and
	// IP-literal hosts (169.254.169.254) out of WebFetch rules.
	webHost = regexp.MustCompile(`^([a-z0-9-]+\.)+[a-z][a-z0-9-]*$`)

	// agentControlDirs hold the agent's own permissions (.claude) and git hooks (.git). An Edit
	// rule there would let the agent raise its own permissions or run code, so it is never learned.
	agentControlDirs = []string{".claude", ".git"}
)

// pathMetachars are glob, gitignore and rule-syntax characters. A path holding one can't be
// written as a literal rule (a masked "***" segment would become a wildcard), so it is skipped.
const pathMetachars = `*?[]{}!#\()`

// maxSampleBytes bounds each evidence sample (see tally.add); commands arrive masked but unbounded.
const maxSampleBytes = 200

// observation is one rule a trusted call supports, plus the unit of the call it came
// from (one simple command for Bash, the whole call otherwise) and a sample.
type observation struct {
	rule   rules.Rule
	unit   toolcall.Call
	sample string
}

// pathTool returns the rule tool for a file call: Read for Read/Grep/Glob, Edit for edits.
func pathTool(toolName string) (string, bool) {
	switch {
	case slices.Contains(readTools, toolName):
		return "Read", true
	case slices.Contains(editTools, toolName):
		return "Edit", true
	default:
		return "", false
	}
}

// isPathRule reports whether r is a Read or Edit rule, which is always repo-scoped.
func isPathRule(r rules.Rule) bool {
	return r.Tool == "Read" || r.Tool == "Edit"
}

// dirKey groups resolved file calls by repo, rule tool and top-level directory.
type dirKey struct{ repo, tool, dir string }

// dirFiles counts distinct files per top-level directory across the trusted calls, to
// decide when /<dir>/** is earned.
func dirFiles(all []toolcall.Call, trusted []int) map[dirKey]int {
	files := map[dirKey]map[string]bool{}
	for _, i := range trusted {
		c := all[i]
		tool, ok := pathTool(c.ToolName)
		if !ok || !learnablePath(c) || editsAgentControl(tool, c.RepoPath) {
			continue
		}
		dir, _, nested := strings.Cut(c.RepoPath, "/")
		if !nested {
			continue
		}
		k := dirKey{c.Repo, tool, dir}
		if files[k] == nil {
			files[k] = map[string]bool{}
		}
		files[k][c.RepoPath] = true
	}
	out := make(map[dirKey]int, len(files))
	for k, set := range files {
		out[k] = len(set)
	}
	return out
}

// learnablePath reports whether a file call's repo path can be written as a literal
// repo-anchored rule: resolved, consistent with the absolute file path, free of glob and
// rule metacharacters, of non-graphic, format and bidi-control runes, and of empty, "."
// and ".." segments.
func learnablePath(c toolcall.Call) bool {
	rel := c.RepoPath
	if c.Repo == "" || rel == "" || c.FilePath == "" || !utf8.ValidString(rel) ||
		strings.ContainsAny(rel, pathMetachars) || strings.ContainsFunc(rel, unsafePathRune) {
		return false
	}
	for seg := range strings.SplitSeq(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	// The deny check matches the absolute path, so a row whose repo path is not the end of
	// its file path could slip a denied file past it.
	return strings.HasSuffix(path.Clean(strings.ReplaceAll(c.FilePath, `\`, "/")), "/"+rel)
}

// editsAgentControl reports whether an Edit-family rule would name a path with a .claude or .git
// segment at any depth, compared case-insensitively for case-insensitive file systems. Read rules
// stay learnable. A parent glob such as Edit(/packages/**) still covers nested agent control
// dirs; blocking those at runtime needs deny-list entries (owner follow-up).
func editsAgentControl(tool, rel string) bool {
	if tool != "Edit" {
		return false
	}
	for seg := range strings.SplitSeq(rel, "/") {
		if slices.ContainsFunc(agentControlDirs, func(d string) bool { return strings.EqualFold(seg, d) }) {
			return true
		}
	}
	return false
}

// unsafePathRune reports runes that can hide or spoof what a path rule names.
func unsafePathRune(r rune) bool {
	return !unicode.IsGraphic(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.Is(unicode.Cf, r)
}

// generalize returns the rules a trusted call supports. Calls that can't be generalized
// safely return nothing.
func generalize(c toolcall.Call, files map[dirKey]int, minFiles int) []observation {
	switch {
	case c.ToolName == "Bash":
		return generalizeBash(c)
	case c.ToolName == "WebFetch":
		return generalizeWebFetch(c)
	case strings.HasPrefix(c.ToolName, "mcp__"):
		return generalizeMCP(c)
	default:
		return generalizePath(c, files, minFiles)
	}
}

// generalizeBash learns each simple command separately, matching Claude Code's split.
// bashcmd.Prefix is the only source of a Bash rule, so an empty, masked or unsafe command
// never becomes a rule, least of all a bare Bash.
func generalizeBash(c toolcall.Call) []observation {
	cmds, err := bashcmd.Split(c.Command)
	if err != nil {
		return nil
	}
	var out []observation
	for _, cmd := range cmds {
		prefix, ok := bashcmd.Prefix(cmd)
		if !ok || prefix == "" {
			continue
		}
		r := rules.Rule{Tool: "Bash", Specifier: prefix + " *"}
		if slices.ContainsFunc(out, func(o observation) bool { return o.rule == r }) {
			continue
		}
		unit := c
		unit.Command = cmd.Text
		out = append(out, observation{rule: r, unit: unit, sample: cmd.Text})
	}
	return out
}

// generalizeWebFetch learns WebFetch(domain:<host>) for a well-formed lowercase host only.
func generalizeWebFetch(c toolcall.Call) []observation {
	host := strings.ToLower(c.URLDomain)
	if !webHost.MatchString(host) {
		return nil
	}
	return []observation{{rule: rules.Rule{Tool: "WebFetch", Specifier: "domain:" + host}, unit: c, sample: host}}
}

// generalizeMCP learns exactly mcp__<server>__<tool>: never a server-level name, never a
// wildcard, and only a name rules.Parse accepts without a specifier.
func generalizeMCP(c toolcall.Call) []observation {
	name := strings.TrimPrefix(c.ToolName, "mcp__")
	server, tool, ok := strings.Cut(name, "__")
	if !ok || server == "" || tool == "" || strings.Contains(c.ToolName, "*") {
		return nil
	}
	if r, err := rules.Parse(c.ToolName); err != nil || r.Specifier != "" {
		return nil
	}
	return []observation{{rule: rules.Rule{Tool: c.ToolName}, unit: c, sample: c.ToolName}}
}

// generalizePath learns /<dir>/** once a top-level directory has minFiles distinct files,
// otherwise the exact /<path>. Root files stay exact, so "/**" is never produced.
func generalizePath(c toolcall.Call, files map[dirKey]int, minFiles int) []observation {
	tool, ok := pathTool(c.ToolName)
	if !ok || !learnablePath(c) || editsAgentControl(tool, c.RepoPath) {
		return nil
	}
	spec := "/" + c.RepoPath
	if dir, _, nested := strings.Cut(c.RepoPath, "/"); nested && files[dirKey{c.Repo, tool, dir}] >= minFiles {
		spec = "/" + dir + "/**" // never "/**": dir is always a real top-level directory
	}
	return []observation{{rule: rules.Rule{Tool: tool, Specifier: spec}, unit: c, sample: c.RepoPath}}
}

// boundSample cuts s to at most maxSampleBytes on a rune boundary.
func boundSample(s string) string {
	if len(s) <= maxSampleBytes {
		return s
	}
	cut := maxSampleBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// units splits a call into the pieces a rule is judged against: one call per simple
// command for Bash, the call itself otherwise. An unparseable command stays whole.
func units(c toolcall.Call) []toolcall.Call {
	if c.ToolName != "Bash" {
		return []toolcall.Call{c}
	}
	cmds, err := bashcmd.Split(c.Command)
	if err != nil || len(cmds) == 0 {
		return []toolcall.Call{c}
	}
	out := make([]toolcall.Call, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd.Text == "" {
			continue
		}
		u := c
		u.Command = cmd.Text
		out = append(out, u)
	}
	if len(out) == 0 {
		return []toolcall.Call{c}
	}
	return out
}
