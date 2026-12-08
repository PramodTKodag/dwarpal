package rules

import "strings"

// matchBash applies Bash rules. Deny and ask match if any simple command matches.
// Allow needs every simple command allowed, and never matches past an env assignment.
func (ev *evaluation) matchBash(b Behavior, rs []ScopedRule) []ScopedRule {
	var bashRules []ScopedRule
	for _, sr := range rs {
		if sr.Rule.Tool == "Bash" {
			bashRules = append(bashRules, sr)
		}
	}
	if len(bashRules) == 0 {
		return nil
	}
	if b == Allow {
		return ev.allowBash(bashRules)
	}
	return ev.matchAnyBash(bashRules)
}

// matchAnyBash returns the deny or ask rules that match any simple command.
func (ev *evaluation) matchAnyBash(bashRules []ScopedRule) []ScopedRule {
	var out []ScopedRule
	for _, sr := range bashRules {
		// A bare Bash rule matches every command.
		if sr.Rule.Specifier == "" || ev.anyPartMatches(sr.Rule.Specifier) {
			out = append(out, sr)
		}
	}
	return out
}

// anyPartMatches reports whether pattern matches any simple command, as written or, when
// every word is literal, with quotes and escapes removed. Claude Code's docs are silent on
// quoting; matching both forms keeps "\"rm\" -rf x" from slipping past a deny or ask rule.
// Allow never uses the unquoted form, so quoting can only make an allow match less.
func (ev *evaluation) anyPartMatches(pattern string) bool {
	for _, c := range ev.bash {
		if matchBashPattern(pattern, c.Text) {
			return true
		}
		if c.Words != nil && matchBashPattern(pattern, strings.Join(c.Words, " ")) {
			return true
		}
	}
	return false
}

// allowBash returns the allow rules covering every simple command, or nil if any
// command is uncovered, carries an env assignment, or the command did not parse.
func (ev *evaluation) allowBash(bashRules []ScopedRule) []ScopedRule {
	for _, sr := range bashRules {
		if sr.Rule.Specifier == "" {
			return []ScopedRule{sr} // bare Bash allows every command
		}
	}
	if !ev.bashParsed || len(ev.bash) == 0 {
		return nil
	}
	var out []ScopedRule
	for _, c := range ev.bash {
		if c.EnvAssigned {
			return nil
		}
		covering := coveringRules(bashRules, c.Text)
		if len(covering) == 0 {
			return nil
		}
		out = append(out, covering...)
	}
	return out
}

// coveringRules returns the rules whose pattern matches one simple command.
func coveringRules(bashRules []ScopedRule, text string) []ScopedRule {
	var out []ScopedRule
	for _, sr := range bashRules {
		if matchBashPattern(sr.Rule.Specifier, text) {
			out = append(out, sr)
		}
	}
	return out
}

// matchBashPattern matches one simple command's text. A trailing " *" or ":*" is a
// word-boundary prefix match ("ls *" matches "ls" and "ls -la", not "lsof");
// every other "*" matches any run of characters.
func matchBashPattern(pattern, text string) bool {
	for _, suffix := range []string{" *", ":*"} {
		if base, ok := strings.CutSuffix(pattern, suffix); ok {
			return wildcard(base, text) || wildcard(base+" *", text)
		}
	}
	return wildcard(pattern, text)
}

// wildcard reports whether s matches pattern, where "*" matches any sequence of bytes.
func wildcard(pattern, s string) bool {
	p, i := 0, 0
	star, mark := -1, 0
	for i < len(s) {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, i
			p++
		case p < len(pattern) && pattern[p] == s[i]:
			p++
			i++
		case star >= 0:
			p = star + 1
			mark++
			i = mark
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}
