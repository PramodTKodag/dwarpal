// Package bashcmd parses shell commands into simple commands the way Claude Code
// splits them for permission matching. It only parses; it never executes.
package bashcmd

import (
	"errors"
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Command is one simple command from a (possibly compound) shell command.
type Command struct {
	// Text is the source of the remaining words, for display and matching only. It drops
	// redirects, env assignments and wrappers, so it must never be used to build an exact rule.
	Text          string
	Words         []string // literal words; nil if any word is non-literal
	EnvAssigned   bool     // leading VAR=value present
	Generalizable bool     // false if substitution, eval, redirect to file, pipe into shell, sudo, env assignment, wrapper/runner (npx, docker exec, bash -c, sh -c, xargs with flags, find -exec/-delete)
}

// ErrUnparseable is returned when src is not valid bash.
var ErrUnparseable = errors.New("unparseable command")

// Split parses src and returns every simple command in source order. It splits on
// && || ; | |& & and newlines, and descends into subshells, blocks and $(...).
func Split(src string) ([]Command, error) {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		return nil, fmt.Errorf("split: %w", ErrUnparseable)
	}
	var cmds []Command
	syntax.Walk(file, func(node syntax.Node) bool {
		stmt, ok := node.(*syntax.Stmt)
		if !ok || stmt.Cmd == nil {
			return true
		}
		if c, ok := fromStmt(src, stmt); ok {
			cmds = append(cmds, c)
		}
		return true
	})
	return cmds, nil
}

// fromStmt converts one statement into a Command. Compound statements (if, for,
// subshells, pipelines, ...) return ok=false; Walk visits the statements inside them.
func fromStmt(src string, stmt *syntax.Stmt) (Command, bool) {
	switch cmd := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		return fromCall(src, stmt, cmd)
	case *syntax.DeclClause, *syntax.TestClause, *syntax.ArithmCmd, *syntax.LetClause:
		// Real commands that Claude Code must approve, but never a learnable prefix.
		return Command{Text: source(src, cmd)}, true
	default:
		return Command{}, false
	}
}

func fromCall(src string, stmt *syntax.Stmt, call *syntax.CallExpr) (Command, bool) {
	envAssigned := len(call.Assigns) > 0
	if len(call.Args) == 0 {
		// A bare assignment such as FOO=bar.
		return Command{Text: source(src, call), EnvAssigned: envAssigned}, true
	}

	words, literal := literalWords(call.Args)
	start := 0
	if literal {
		start = wrapperEnd(words)
		if start == len(words) {
			return Command{}, false // only a wrapper, nothing to run
		}
	}

	parts := make([]string, 0, len(call.Args)-start)
	for _, w := range call.Args[start:] {
		parts = append(parts, source(src, w))
	}
	c := Command{
		Text:        strings.Join(parts, " "),
		EnvAssigned: envAssigned,
	}
	if literal {
		c.Words = words[start:]
	}
	c.Generalizable = literal && !envAssigned && !writesFile(stmt.Redirs) && !isRunner(c.Words)
	return c, true
}

func source(src string, n syntax.Node) string {
	start, end := n.Pos().Offset(), n.End().Offset()
	if end > uint(len(src)) || start >= end {
		return ""
	}
	return src[start:end]
}

// literalWords returns the unquoted value of every word, or ok=false if any word
// contains an expansion, substitution or other non-literal part.
func literalWords(args []*syntax.Word) ([]string, bool) {
	words := make([]string, 0, len(args))
	for _, w := range args {
		var b strings.Builder
		for _, part := range w.Parts {
			if !appendLiteral(&b, part) {
				return nil, false
			}
		}
		words = append(words, b.String())
	}
	return words, true
}

func appendLiteral(b *strings.Builder, part syntax.WordPart) bool {
	switch p := part.(type) {
	case *syntax.Lit:
		b.WriteString(unescape(p.Value))
		return true
	case *syntax.SglQuoted:
		if p.Dollar {
			return false // $'...' has its own escape language
		}
		b.WriteString(p.Value)
		return true
	case *syntax.DblQuoted:
		for _, inner := range p.Parts {
			lit, ok := inner.(*syntax.Lit)
			if !ok {
				return false
			}
			b.WriteString(lit.Value)
		}
		return true
	default:
		return false
	}
}

// unescape removes the backslash from \x escapes in an unquoted literal.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// writesFile reports whether any redirect writes output to something other than /dev/null.
func writesFile(redirs []*syntax.Redirect) bool {
	for _, r := range redirs {
		if writesTo(r) {
			return true
		}
	}
	return false
}

func writesTo(r *syntax.Redirect) bool {
	switch r.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.AppClob,
		syntax.RdrAll, syntax.AppAll, syntax.RdrAllClob, syntax.AppAllClob, syntax.RdrInOut:
		return r.Word == nil || r.Word.Lit() != "/dev/null"
	case syntax.DplOut:
		// >&2 and >&- duplicate or close a descriptor; >&name writes the file name.
		return r.Word == nil || !isDescriptor(r.Word.Lit())
	default:
		return false
	}
}

// isDescriptor reports whether w is a file descriptor number or "-" (close).
func isDescriptor(w string) bool {
	if w == "-" {
		return true
	}
	if w == "" {
		return false
	}
	for _, r := range w {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
