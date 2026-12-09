// Package bashcmd parses shell commands into simple commands the way Claude Code
// splits them for permission matching. It only parses; it never executes.
package bashcmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Command is one simple command from a (possibly compound) shell command.
type Command struct {
	// Text is the source of the remaining words, for display and matching only. It drops
	// redirects, env assignments and wrappers, so it must never be used to build an exact rule.
	Text        string
	Words       []string // literal words; nil if any word is non-literal
	EnvAssigned bool     // leading VAR=value present
	// Generalizable is necessary but not sufficient to learn a rule: callers must use Prefix,
	// which also applies the depth table, the never-generalize list and the subcommand checks.
	// It is false if substitution, eval, redirect to file, pipe into shell, sudo, env assignment,
	// wrapper/runner (npx, docker exec, bash -c, sh -c, xargs with flags, find -exec/-delete).
	Generalizable bool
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
	sp := &splitter{src: src, redirected: map[*syntax.Stmt]bool{}}
	syntax.Walk(file, sp.visit)
	return sp.cmds, nil
}

// splitter collects commands during one pre-order walk. Pre-order matters: an enclosing
// statement is visited before the statements inside it, and earlier commands before later ones.
type splitter struct {
	src  string
	cmds []Command
	// redirected holds statements inside a compound statement whose output goes to a file,
	// such as "{ ls; } > f" or "for x in a; do ls; done > f".
	redirected map[*syntax.Stmt]bool
	// stdoutMoved is set once a bare "exec > f" has redirected every later command.
	stdoutMoved bool
}

func (sp *splitter) visit(node syntax.Node) bool {
	stmt, ok := node.(*syntax.Stmt)
	if !ok || stmt.Cmd == nil {
		return true
	}
	sp.markRedirectedChildren(stmt)
	c, ok := fromStmt(sp.src, stmt)
	if !ok {
		return true
	}
	if sp.redirected[stmt] || sp.stdoutMoved {
		c.Generalizable = false
	}
	if slices.Equal(c.Words, []string{"exec"}) {
		sp.stdoutMoved = true // "exec > f" or "exec 3>f" changes where every later command writes
	}
	sp.cmds = append(sp.cmds, c)
	return true
}

// markRedirectedChildren marks every statement inside a compound statement that writes a file.
func (sp *splitter) markRedirectedChildren(stmt *syntax.Stmt) {
	if _, isCall := stmt.Cmd.(*syntax.CallExpr); isCall || !writesFile(stmt.Redirs) {
		return
	}
	syntax.Walk(stmt.Cmd, func(node syntax.Node) bool {
		if inner, ok := node.(*syntax.Stmt); ok {
			sp.redirected[inner] = true
		}
		return true
	})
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
	start := wrapperEnd(words, literal)
	if literal && start == len(words) {
		return Command{}, false // only a wrapper, nothing to run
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

// literalWords returns the unquoted value of each leading literal word. It stops at the first
// word that contains an expansion, substitution or other non-literal part; ok reports whether
// every word was literal.
func literalWords(args []*syntax.Word) (words []string, ok bool) {
	words = make([]string, 0, len(args))
	for _, w := range args {
		lit, isLiteral := literalWord(w)
		if !isLiteral {
			return words, false
		}
		words = append(words, lit)
	}
	return words, true
}

func literalWord(w *syntax.Word) (string, bool) {
	var b strings.Builder
	for _, part := range w.Parts {
		if !appendLiteral(&b, part) {
			return "", false
		}
	}
	return b.String(), true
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
