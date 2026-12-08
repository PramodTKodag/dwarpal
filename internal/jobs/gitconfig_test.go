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
		"unclosed section":    "[remote \"origin\"\n  url = x\n",
		"unquoted subsection": "[remote origin]\n  url = x\n",
		"bad key":             "[core]\n  =x\n",
		"continuation":        "[remote \"origin\"]\n  url = https://a/\\\n",
		"unterminated quote":  "[remote \"origin\"]\n  url = \"https://a\n",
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
