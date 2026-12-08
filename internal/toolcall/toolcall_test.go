package toolcall

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeRepoURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"https", "https://github.com/Acme/Frontend", "github.com/acme/frontend"},
		{"https with .git", "https://github.com/acme/frontend.git", "github.com/acme/frontend"},
		{"https with credentials and port", "https://user:pa55@git.example.com:8443/acme/frontend.git", "git.example.com/acme/frontend"},
		{"https with query and fragment", "https://github.com/acme/frontend?x=1#y", "github.com/acme/frontend"},
		{"ssh url", "ssh://git@github.com/acme/frontend.git", "github.com/acme/frontend"},
		{"scp style", "git@github.com:acme/frontend.git", "github.com/acme/frontend"},
		{"gitlab subgroup", "https://gitlab.com/acme/platform/frontend", "gitlab.com/acme/platform/frontend"},
		{"trailing slash", "https://github.com/acme/frontend/", "github.com/acme/frontend"},
		{"uppercase .git suffix", "https://github.com/Acme/Frontend.GIT", "github.com/acme/frontend"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeRepoURL(tt.in)
			if err != nil {
				t.Fatalf("NormalizeRepoURL(%q) error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Fatalf("NormalizeRepoURL(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestNormalizeRepoURLRejects(t *testing.T) {
	for _, in := range []string{"", "   ", "https://", "https://github.com/", "noscheme", ":acme/x", "https://github.com/acme/../x", "git@github.com:",
		"user:token@github.com/acme/x", "git@github.com:acme/x@y", "git@[::1]:acme/x", "https://github.com/acme", "git@github.com:acme", "https://github.com/acme/a b", "https://github.com/acme/a\\b", "git@github.com:acme/x\x00y",
		"foo/bar:acme/x", "github.com/acme:x/y", "[:acme/x"} {
		if _, err := NormalizeRepoURL(in); !errors.Is(err, ErrInvalidRepoURL) {
			t.Errorf("NormalizeRepoURL(%q) err = %v, want ErrInvalidRepoURL", in, err)
		}
	}
}

func TestNormalizeRepoURLNeverKeepsCredentials(t *testing.T) {
	for _, in := range []string{
		"https://user:pa55@git.example.com:8443/acme/frontend.git",
		"ssh://git@github.com/acme/frontend.git",
		"git@github.com:acme/frontend.git",
	} {
		got, err := NormalizeRepoURL(in)
		if err != nil {
			t.Fatalf("NormalizeRepoURL(%q) error: %v", in, err)
		}
		if strings.Contains(got, "@") {
			t.Errorf("NormalizeRepoURL(%q) = %q, must not contain '@'", in, got)
		}
	}
}

func TestRepoName(t *testing.T) {
	if got := RepoName("github.com/acme/frontend"); got != "frontend" {
		t.Fatalf("RepoName = %q, want frontend", got)
	}
	if got := RepoName(""); got != "" {
		t.Fatalf("RepoName(\"\") = %q, want empty", got)
	}
}

func TestHumanApprovedAndRejected(t *testing.T) {
	tests := []struct {
		decision Decision
		source   DecisionSource
		approved bool
		rejected bool
	}{
		{DecisionAccept, SourceUserPermanent, true, false},
		{DecisionAccept, SourceUserTemporary, true, false},
		{DecisionAccept, SourceConfig, false, false},
		{DecisionAccept, SourceHook, false, false},
		{DecisionReject, SourceUserReject, false, true},
		{DecisionReject, SourceUserAbort, false, true},
		{DecisionReject, SourceHook, false, false},
		{DecisionUnknown, SourceUnknown, false, false},
	}
	for _, tt := range tests {
		c := Call{Decision: tt.decision, DecisionSource: tt.source}
		if got := c.HumanApproved(); got != tt.approved {
			t.Errorf("%s/%s HumanApproved = %v, want %v", tt.decision, tt.source, got, tt.approved)
		}
		if got := c.HumanRejected(); got != tt.rejected {
			t.Errorf("%s/%s HumanRejected = %v, want %v", tt.decision, tt.source, got, tt.rejected)
		}
	}
}

func TestParseDecisionAndSource(t *testing.T) {
	if ParseDecision("accept") != DecisionAccept || ParseDecision("reject") != DecisionReject || ParseDecision("maybe") != DecisionUnknown {
		t.Fatal("ParseDecision mapping wrong")
	}
	for _, s := range []string{"config", "hook", "user_permanent", "user_temporary", "user_abort", "user_reject"} {
		if ParseDecisionSource(s) != DecisionSource(s) {
			t.Errorf("ParseDecisionSource(%q) not recognized", s)
		}
	}
	if ParseDecisionSource("classifier") != SourceUnknown {
		t.Fatal("unknown source must map to SourceUnknown")
	}
}
