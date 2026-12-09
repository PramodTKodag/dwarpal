// Package rules models Claude Code permission rules and evaluates them against
// tool calls with Claude Code's documented semantics.
package rules

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Behavior is the permissions list a rule lives in.
type Behavior string

const (
	Allow Behavior = "allow"
	Ask   Behavior = "ask"
	Deny  Behavior = "deny"
)

// Outcome is the result of evaluating rules against one call.
type Outcome string

const (
	OutcomeAllow   Outcome = "allow"
	OutcomeAsk     Outcome = "ask"
	OutcomeDeny    Outcome = "deny"
	OutcomeNoMatch Outcome = "no_match"
)

// Rule is one permission rule such as Bash(npm run test *).
type Rule struct {
	Tool      string // "Bash", "Read", "Edit", "WebFetch", "mcp__s__t", "Agent", "Skill", ...
	Specifier string // inside parentheses; "" when none
}

// ErrInvalidRule is returned by Parse for text that is not a rule.
var ErrInvalidRule = errors.New("invalid rule")

var toolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*(__\*)?$`)

// Parse reads "Tool" or "Tool(specifier)". A Bash specifier ending in ":*" is
// normalized to the equivalent " *" form, so equal rules compare equal.
// Errors never include the rule text, which may hold commands or paths.
func Parse(s string) (Rule, error) {
	s = strings.TrimSpace(s)
	tool, spec, hasSpec := strings.Cut(s, "(")
	if hasSpec {
		var err error
		if spec, err = unwrapSpecifier(spec); err != nil {
			return Rule{}, err
		}
	}
	if !toolName.MatchString(tool) {
		return Rule{}, fmt.Errorf("parse rule: bad tool name: %w", ErrInvalidRule)
	}
	if tool == "Bash" && strings.HasSuffix(spec, ":*") {
		spec = strings.TrimSuffix(spec, ":*") + " *"
	}
	return Rule{Tool: tool, Specifier: spec}, nil
}

// unwrapSpecifier strips the closing parenthesis and rejects empty specifiers
// and specifiers holding control or line-separator runes.
func unwrapSpecifier(spec string) (string, error) {
	if !strings.HasSuffix(spec, ")") {
		return "", fmt.Errorf("parse rule: missing closing parenthesis: %w", ErrInvalidRule)
	}
	spec = strings.TrimSuffix(spec, ")")
	if strings.TrimSpace(spec) == "" {
		return "", fmt.Errorf("parse rule: empty specifier: %w", ErrInvalidRule)
	}
	if strings.ContainsFunc(spec, isControlRune) {
		return "", fmt.Errorf("parse rule: control character in specifier: %w", ErrInvalidRule)
	}
	return spec, nil
}

func isControlRune(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

// String returns the canonical rule text.
func (r Rule) String() string {
	if r.Specifier == "" {
		return r.Tool
	}
	return r.Tool + "(" + r.Specifier + ")"
}
