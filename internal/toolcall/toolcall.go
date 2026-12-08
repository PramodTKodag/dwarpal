// Package toolcall defines the keep-listed record of one Claude Code tool call.
package toolcall

import (
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Decision is the permission decision Claude Code reported for a call.
type Decision string

// Known decisions.
const (
	DecisionUnknown Decision = ""
	DecisionAccept  Decision = "accept"
	DecisionReject  Decision = "reject"
)

// DecisionSource says who or what made the decision.
type DecisionSource string

// Known decision sources.
const (
	SourceUnknown       DecisionSource = ""
	SourceConfig        DecisionSource = "config"
	SourceHook          DecisionSource = "hook"
	SourceUserPermanent DecisionSource = "user_permanent"
	SourceUserTemporary DecisionSource = "user_temporary"
	SourceUserAbort     DecisionSource = "user_abort"
	SourceUserReject    DecisionSource = "user_reject"
)

// Call is one keep-listed tool call. Zero values mean "not known yet".
// The decision half and the result half arrive as separate events and merge in store.
type Call struct {
	ToolUseID      string
	OccurredAt     time.Time // UTC
	UserKey        string    // hex HMAC-SHA256 pseudonym
	SessionID      string
	Repo           string // NormalizeRepoURL output, e.g. "github.com/acme/frontend"; "" if unknown
	ToolName       string // "Bash", "Read", "Edit", "Write", "WebFetch", "mcp__github__create_pr", ...
	Command        string // masked full_command (Bash only)
	FilePath       string // absolute path (file tools)
	RepoPath       string // repo-relative, no leading slash, "" when unresolved
	URLDomain      string // lowercased host (WebFetch)
	Decision       Decision
	DecisionSource DecisionSource
	PermissionMode string
}

// HumanApproved reports whether a person clicked "yes" on a permission prompt for this call.
func (c Call) HumanApproved() bool {
	return c.Decision == DecisionAccept &&
		(c.DecisionSource == SourceUserPermanent || c.DecisionSource == SourceUserTemporary)
}

// HumanRejected reports whether a person refused this call.
func (c Call) HumanRejected() bool {
	return c.Decision == DecisionReject &&
		(c.DecisionSource == SourceUserReject || c.DecisionSource == SourceUserAbort)
}

// ParseDecision returns the Decision for a known value, or DecisionUnknown.
func ParseDecision(s string) Decision {
	switch d := Decision(s); d {
	case DecisionAccept, DecisionReject:
		return d
	default:
		return DecisionUnknown
	}
}

// ParseDecisionSource returns the DecisionSource for a known value, or SourceUnknown.
func ParseDecisionSource(s string) DecisionSource {
	switch d := DecisionSource(s); d {
	case SourceConfig, SourceHook, SourceUserPermanent, SourceUserTemporary, SourceUserAbort, SourceUserReject:
		return d
	default:
		return SourceUnknown
	}
}

// ErrInvalidRepoURL is returned by NormalizeRepoURL for input it cannot parse.
var ErrInvalidRepoURL = errors.New("invalid repository url")

// NormalizeRepoURL maps https, ssh and scp-style remotes to "host/owner/name", lowercased,
// without ".git", credentials, port, query or fragment.
func NormalizeRepoURL(raw string) (string, error) {
	host, path, err := splitRemote(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	path = strings.TrimSuffix(strings.ToLower(strings.Trim(path, "/")), ".git")
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) < minRepoSegments {
		return "", ErrInvalidRepoURL
	}
	for _, seg := range segments {
		if seg == "." || seg == ".." || !isCleanComponent(seg) {
			return "", ErrInvalidRepoURL
		}
	}
	return strings.ToLower(host) + "/" + strings.Join(segments, "/"), nil
}

// splitRemote separates a remote into host and path, dropping credentials and port.
func splitRemote(s string) (host, path string, err error) {
	if s == "" {
		return "", "", ErrInvalidRepoURL
	}
	if strings.Contains(s, "://") {
		u, parseErr := url.Parse(s)
		if parseErr != nil || u.Hostname() == "" || strings.ContainsAny(u.Hostname(), "/@ ") {
			return "", "", ErrInvalidRepoURL
		}
		return u.Hostname(), u.Path, nil
	}
	hostPart, rest, ok := strings.Cut(s, ":")
	if !ok {
		return "", "", ErrInvalidRepoURL
	}
	if i := strings.LastIndex(hostPart, "@"); i >= 0 {
		hostPart = hostPart[i+1:]
	}
	if !isCleanComponent(hostPart) || strings.ContainsAny(hostPart, "/[]") {
		return "", "", ErrInvalidRepoURL
	}
	return hostPart, rest, nil
}

// minRepoSegments is the owner and name segments every repo path must have.
const minRepoSegments = 2

// isCleanComponent reports whether s is non-empty and free of credential separators,
// backslashes, whitespace and control characters, so a repo key can never carry a secret.
func isCleanComponent(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r == '@' || r == ':' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// RepoName returns the last path segment of a normalized repo ("frontend").
func RepoName(repo string) string {
	return repo[strings.LastIndex(repo, "/")+1:]
}
