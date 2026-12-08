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

// parseSection reads `[name]` or `[name "subsection"]`. Section names are
// case-insensitive (returned lower-cased); subsections are case-sensitive.
func parseSection(line string) (name, sub string, err error) {
	end := strings.LastIndexByte(line, ']')
	if end < 0 || strings.TrimSpace(stripComment(line[end+1:])) != "" {
		return "", "", fmt.Errorf("bad section header: %w", ErrGitConfig)
	}
	inner := strings.TrimSpace(line[1:end])
	name, rest, hasSub := strings.Cut(inner, " ")
	if !validKey(name) {
		return "", "", fmt.Errorf("bad section name: %w", ErrGitConfig)
	}
	if !hasSub {
		return strings.ToLower(name), "", nil
	}
	rest = strings.TrimSpace(rest)
	if len(rest) < 2 || rest[0] != '"' || rest[len(rest)-1] != '"' {
		return "", "", fmt.Errorf("bad subsection: %w", ErrGitConfig)
	}
	return strings.ToLower(name), strings.ReplaceAll(rest[1:len(rest)-1], `\"`, `"`), nil
}

// parseEntry reads `key = value` or a key-only boolean.
func parseEntry(line string) (key, value string, err error) {
	if strings.HasSuffix(line, `\`) {
		return "", "", fmt.Errorf("line continuations: %w", ErrGitConfig)
	}
	key, value, hasValue := strings.Cut(line, "=")
	key = strings.TrimSpace(key)
	if !validKey(key) {
		return "", "", fmt.Errorf("bad key: %w", ErrGitConfig)
	}
	if !hasValue {
		return key, "true", nil
	}
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, `"`) {
		end := strings.LastIndexByte(value, '"')
		if end == 0 || strings.TrimSpace(stripComment(value[end+1:])) != "" {
			return "", "", fmt.Errorf("bad quoted value: %w", ErrGitConfig)
		}
		return key, value[1:end], nil
	}
	return key, strings.TrimSpace(stripComment(value)), nil
}

// stripComment drops a trailing `#` or `;` comment.
func stripComment(s string) string {
	if i := strings.IndexAny(s, "#;"); i >= 0 {
		return s[:i]
	}
	return s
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
