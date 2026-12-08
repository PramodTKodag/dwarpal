package rules

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in   string
		want Rule
	}{
		{"Bash", Rule{Tool: "Bash"}},
		{"Bash(npm run test *)", Rule{Tool: "Bash", Specifier: "npm run test *"}},
		{"Bash(npm run test:*)", Rule{Tool: "Bash", Specifier: "npm run test *"}},
		{"  Read(~/.ssh/**)  ", Rule{Tool: "Read", Specifier: "~/.ssh/**"}},
		{"Edit(/src/**)", Rule{Tool: "Edit", Specifier: "/src/**"}},
		{"WebFetch(domain:docs.github.com)", Rule{Tool: "WebFetch", Specifier: "domain:docs.github.com"}},
		{"mcp__github", Rule{Tool: "mcp__github"}},
		{"mcp__github__*", Rule{Tool: "mcp__github__*"}},
		{"mcp__github__create_pr", Rule{Tool: "mcp__github__create_pr"}},
		{"Bash(echo (hi))", Rule{Tool: "Bash", Specifier: "echo (hi)"}},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := Parse(tt.in)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.in, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Parse(%q) mismatch (-want +got):\n%s", tt.in, diff)
			}
		})
	}
}

func TestParseInvalid(t *testing.T) {
	for _, in := range []string{"", "Bash(", "Bash()", "Bash(ls", "(ls)", "1Bash", "Bash (ls)", "mcp__s__t*", "Bash(ls\n)", "Bash(ls\x00)", "Bash(a\rb)", "Bash(a\tb)", "Read(a\u2028b)"} {
		t.Run(in, func(t *testing.T) {
			if _, err := Parse(in); !errors.Is(err, ErrInvalidRule) {
				t.Errorf("Parse(%q) error = %v, want ErrInvalidRule", in, err)
			}
		})
	}
}

func TestStringRoundTrip(t *testing.T) {
	tests := map[string]string{
		"Bash":                             "Bash",
		"Bash(npm run test:*)":             "Bash(npm run test *)",
		"Bash(npm run test *)":             "Bash(npm run test *)",
		"Read(.env)":                       "Read(.env)",
		"WebFetch(domain:docs.github.com)": "WebFetch(domain:docs.github.com)",
		"mcp__github__create_pr":           "mcp__github__create_pr",
	}
	for in, want := range tests {
		r, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q) error = %v", in, err)
		}
		if got := r.String(); got != want {
			t.Errorf("Parse(%q).String() = %q, want %q", in, got, want)
		}
	}
}

func TestParseErrorOmitsRuleText(t *testing.T) {
	const secret = "s3cr3t-token-value"
	for _, in := range []string{
		"Bash(" + secret,
		"Bash()" + secret,
		"1" + secret + "(ls)",
		"Bash(" + secret + "\n)",
		"Bash(" + secret + "\x00)",
	} {
		_, err := Parse(in)
		if !errors.Is(err, ErrInvalidRule) {
			t.Fatalf("Parse(%q) error = %v, want ErrInvalidRule", in, err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Parse error leaks rule text: %q", err.Error())
		}
	}
}
