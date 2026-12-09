package jobs

import (
	"errors"
	"strings"
	"testing"
)

func TestOriginURL(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   string
		wantOK bool
	}{
		{"typical", "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = git@github.com:acme/web.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n", "git@github.com:acme/web.git", true},
		{"case-insensitive section and key", "[REMOTE \"origin\"]\n  URL = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"subsection is case-sensitive", "[remote \"Origin\"]\n  url = https://github.com/acme/web\n", "", false},
		{"other remotes ignored", "[remote \"upstream\"]\n  url = https://github.com/up/web\n[remote \"origin\"]\n  url = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"first url wins", "[remote \"origin\"]\n  url = https://a/x/y\n  url = https://b/x/y\n", "https://a/x/y", true},
		{"quoted value", "[remote \"origin\"]\n  url = \"https://github.com/acme/web\" # note\n", "https://github.com/acme/web", true},
		{"comments and blanks", "# top\n; also\n\n[remote \"origin\"] ; trailing\n  url = https://github.com/acme/web ; why\n", "https://github.com/acme/web", true},
		{"key-only boolean", "[core]\n  bare\n[remote \"origin\"]\n  url = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"no origin", "[core]\n  bare = false\n", "", false},
		{"empty file", "", "", false},
		{"text after closing quote is a comment", "[remote \"origin\"]\n  url = \"https://h/a/b\" ;\"x\"\n", "https://h/a/b", true},
		{"comment marker inside quotes", "[remote \"origin\"]\n  url = \"https://h/a#b;c\"\n", "https://h/a#b;c", true},
		{"escapes in a quoted value", "[remote \"origin\"]\n  url = \"https://h/a\\\"b\\\\c\"\n", "https://h/a\"b\\c", true},
		{"header comment containing ]", "[remote \"origin\"] # see [x]\n  url = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"backslash at the end of a comment", "[remote \"origin\"]\n  url = https://github.com/acme/web ; see \\\n", "https://github.com/acme/web", true},
		{"backslash at the end of a header comment", "[remote \"origin\"] ; see \\\n  url = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"key-only boolean with a comment", "[core]\n  bare ; a = b\n[remote \"origin\"]\n  url = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"subsection escapes", "[remote \"ori\\gin\"]\n  url = https://github.com/acme/web\n", "https://github.com/acme/web", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, err := originURL([]byte(tt.config))
			if err != nil {
				t.Fatalf("originURL error = %v", err)
			}
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("originURL = %q, %v; want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestOriginURLRejectsUnknownSyntax(t *testing.T) {
	for name, config := range map[string]string{
		"unclosed section":              "[remote \"origin\"\n  url = x\n",
		"unquoted subsection":           "[remote origin]\n  url = x\n",
		"bad key":                       "[core]\n  =x\n",
		"continuation":                  "[remote \"origin\"]\n  url = https://a/\\\n",
		"unterminated quote":            "[remote \"origin\"]\n  url = \"https://a\n",
		"text after closing quote":      "[remote \"origin\"]\n  url = \"https://a\" x\n",
		"unknown escape":                "[remote \"origin\"]\n  url = \"https://a\\q\"\n",
		"quote inside unquoted value":   "[remote \"origin\"]\n  url = https://a\"b\"\n",
		"continuation inside quotes":    "[remote \"origin\"]\n  url = \"https://a\\\n",
		"text after section header":     "[core] bare = true\n",
		"unterminated subsection":       "[remote \"origin]\n  url = x\n",
		"text between subsection and ]": "[remote \"origin\" x]\n  url = x\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := originURL([]byte(config))
			if !errors.Is(err, ErrGitConfig) {
				t.Fatalf("originURL error = %v, want ErrGitConfig", err)
			}
			// Errors name the line number only, never the config text.
			if strings.Contains(err.Error(), "origin") || strings.Contains(err.Error(), "https") {
				t.Errorf("originURL error %q echoes config content", err)
			}
		})
	}
}
