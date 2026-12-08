package jobs

import (
	"errors"
	"fmt"
	"strings"
)

// ErrGitConfig is returned for a git config file the reader does not understand.
var ErrGitConfig = errors.New("unsupported git config")

// originURL returns the first url of [remote "origin"] from a git config file.
// It understands section headers, "key = value" lines, key-only booleans, quoted
// values and comments; anything else is an ErrGitConfig error. ok=false when the
// file has no origin url. Errors name the line number only, never the line text.
func originURL(data []byte) (url string, ok bool, err error) {
	inOrigin := false
	n := 0
	for raw := range strings.SplitSeq(string(data), "\n") {
		n++
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
			continue
		case line[0] == '[':
			name, sub, err := parseSection(line)
			if err != nil {
				return "", false, fmt.Errorf("git config line %d: %w", n, err)
			}
			inOrigin = name == "remote" && sub == "origin"
			continue
		}
		key, value, err := parseEntry(line)
		if err != nil {
			return "", false, fmt.Errorf("git config line %d: %w", n, err)
		}
		if inOrigin && strings.EqualFold(key, "url") && value != "" {
			return value, true, nil
		}
	}
	return "", false, nil
}

// parseSection reads `[name]` or `[name "subsection"]`, optionally followed by a comment.
// Section names are case-insensitive (returned lower-cased); subsections are case-sensitive
// and, as in git, a backslash keeps the next character.
func parseSection(line string) (name, sub string, err error) {
	body := line[1:]
	end := strings.IndexAny(body, " \t]")
	if end < 0 {
		return "", "", fmt.Errorf("bad section header: %w", ErrGitConfig)
	}
	name = body[:end]
	if !validKey(name) {
		return "", "", fmt.Errorf("bad section name: %w", ErrGitConfig)
	}
	rest := strings.TrimLeft(body[end:], " \t")
	if quoted, ok := strings.CutPrefix(rest, `"`); ok {
		if sub, rest, err = scanSubsection(quoted); err != nil {
			return "", "", err
		}
	}
	after, closed := strings.CutPrefix(rest, "]")
	if !closed || !isBlankOrComment(after) {
		return "", "", fmt.Errorf("bad section header: %w", ErrGitConfig)
	}
	return strings.ToLower(name), sub, nil
}

// scanSubsection reads a subsection name up to its closing quote and returns the text
// after the quote.
func scanSubsection(s string) (sub, rest string, err error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), s[i+1:], nil
		case '\\':
			i++
			if i == len(s) {
				return "", "", fmt.Errorf("bad subsection: %w", ErrGitConfig)
			}
		}
		b.WriteByte(s[i])
	}
	return "", "", fmt.Errorf("bad subsection: %w", ErrGitConfig)
}

// parseEntry reads `key = value` or a key-only boolean, optionally followed by a comment.
func parseEntry(line string) (key, value string, err error) {
	end := strings.IndexAny(line, " \t=;#")
	if end < 0 {
		end = len(line)
	}
	key = line[:end]
	if !validKey(key) {
		return "", "", fmt.Errorf("bad key: %w", ErrGitConfig)
	}
	rest := strings.TrimLeft(line[end:], " \t")
	if isBlankOrComment(rest) {
		return key, "true", nil
	}
	if rest[0] != '=' {
		return "", "", fmt.Errorf("bad key: %w", ErrGitConfig)
	}
	value, err = parseValue(rest[1:])
	if err != nil {
		return "", "", err
	}
	return key, value, nil
}

// gitEscapes are the backslash escapes git accepts in a value; any other is ErrGitConfig.
var gitEscapes = map[byte]byte{'\\': '\\', '"': '"', 'n': '\n', 't': '\t', 'b': '\b'}

// parseValue reads a value that is either fully quoted or unquoted. After a closing quote
// only whitespace or a comment may follow. A quote inside an unquoted value, an unknown
// escape and a trailing backslash (line continuation) are ErrGitConfig.
func parseValue(s string) (string, error) {
	s = strings.TrimLeft(s, " \t")
	quoted, ok := strings.CutPrefix(s, `"`)
	if !ok {
		return scanUnquoted(s)
	}
	value, rest, err := scanQuoted(quoted)
	if err != nil {
		return "", err
	}
	if !isBlankOrComment(rest) {
		return "", fmt.Errorf("text after quoted value: %w", ErrGitConfig)
	}
	return value, nil
}

// scanQuoted reads up to the first unescaped quote and returns the text after it.
func scanQuoted(s string) (value, rest string, err error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			return b.String(), s[i+1:], nil
		case '\\':
			i++
			if c, err = unescape(s, i); err != nil {
				return "", "", err
			}
		}
		b.WriteByte(c)
	}
	return "", "", fmt.Errorf("unterminated quote: %w", ErrGitConfig)
}

// scanUnquoted reads up to a comment and drops trailing literal whitespace.
func scanUnquoted(s string) (string, error) {
	var b strings.Builder
	keep := 0 // length up to the last character that is not literal whitespace
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case ';', '#':
			return b.String()[:keep], nil
		case '"':
			return "", fmt.Errorf("quote inside unquoted value: %w", ErrGitConfig)
		case '\\':
			i++
			var err error
			if c, err = unescape(s, i); err != nil {
				return "", err
			}
			b.WriteByte(c)
			keep = b.Len()
			continue
		}
		b.WriteByte(c)
		if c != ' ' && c != '\t' {
			keep = b.Len()
		}
	}
	return b.String()[:keep], nil
}

// unescape decodes the escape character at s[i], the byte after a backslash.
func unescape(s string, i int) (byte, error) {
	if i == len(s) {
		return 0, fmt.Errorf("line continuations: %w", ErrGitConfig)
	}
	c, ok := gitEscapes[s[i]]
	if !ok {
		return 0, fmt.Errorf("bad escape: %w", ErrGitConfig)
	}
	return c, nil
}

// isBlankOrComment reports whether s is empty, whitespace or starts a `#`/`;` comment.
func isBlankOrComment(s string) bool {
	s = strings.TrimLeft(s, " \t")
	return s == "" || s[0] == '#' || s[0] == ';'
}

// validKey reports whether s is a git section or variable name: alphanumeric, with
// '-' and '.' allowed after the first character.
func validKey(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		alnum := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !alnum && (i == 0 || r != '-' && r != '.') {
			return false
		}
	}
	return true
}
