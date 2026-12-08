// Package redact applies the privacy keep-list (ADR 0007) to decoded telemetry events.
// It is the only package that reads raw event attributes.
package redact

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// Event is one decoded OTLP log record with resource attributes merged under record attributes.
// All attribute values are rendered as strings.
type Event struct {
	Time       time.Time
	Attributes map[string]string
}

// Redactor pseudonymizes users with a server-held HMAC key.
type Redactor struct {
	key []byte
}

// ErrShortKey is returned by New for keys shorter than 32 bytes.
var ErrShortKey = errors.New("hmac key must be at least 32 bytes")

// New returns a Redactor using a copy of hmacKey.
func New(hmacKey []byte) (*Redactor, error) {
	if len(hmacKey) < 32 {
		return nil, ErrShortKey
	}
	return &Redactor{key: append([]byte(nil), hmacKey...)}, nil
}

const (
	eventToolDecision = "tool_decision"
	eventToolResult   = "tool_result"
	eventNamePrefix   = "claude_code."
	mcpToolName       = "mcp_tool"
)

// toolParameters is the keep-list for the tool_parameters JSON attribute.
type toolParameters struct {
	FullCommand   string `json:"full_command"`
	MCPServerName string `json:"mcp_server_name"`
	MCPToolName   string `json:"mcp_tool_name"`
}

// toolInput is the keep-list for the tool_input JSON attribute. File contents
// (old_string, new_string, content) are never decoded.
type toolInput struct {
	FilePath string `json:"file_path"`
	Path     string `json:"path"`
	URL      string `json:"url"`
}

// Redact keeps only keep-listed fields, drops file contents, masks secrets and pseudonymizes
// the user. ok=false for non-tool events or a missing tool_use_id. Does not resolve RepoPath.
func (r *Redactor) Redact(ev Event) (call toolcall.Call, ok bool) {
	if r == nil || len(r.key) == 0 {
		return toolcall.Call{}, false
	}
	attrs := ev.Attributes
	name := strings.TrimPrefix(attrs["event.name"], eventNamePrefix)
	if name != eventToolDecision && name != eventToolResult {
		return toolcall.Call{}, false
	}
	call.ToolUseID = keptIdentifier(strings.TrimSpace(attrs["tool_use_id"]))
	if call.ToolUseID == "" {
		return toolcall.Call{}, false
	}
	if !ev.Time.IsZero() {
		call.OccurredAt = ev.Time.UTC()
	}
	call.UserKey = r.userKey(attrs)
	call.SessionID = keptIdentifier(attrs["session.id"])
	if repo, err := toolcall.NormalizeRepoURL(attrs["vcs.repository.url.full"]); err == nil {
		call.Repo = repo
	}
	call.PermissionMode = keptIdentifier(attrs["permission_mode"])
	if name == eventToolDecision {
		call.Decision = toolcall.ParseDecision(attrs["decision"])
		call.DecisionSource = toolcall.ParseDecisionSource(attrs["source"])
	} else {
		call.Decision = toolcall.ParseDecision(attrs["decision_type"])
		call.DecisionSource = toolcall.ParseDecisionSource(attrs["decision_source"])
	}
	applyToolFields(&call, attrs["tool_name"], attrs["tool_parameters"], attrs["tool_input"])
	return call, true
}

func (r *Redactor) userKey(attrs map[string]string) string {
	for _, k := range []string{"user.email", "user.account_uuid", "user.id"} {
		if v := strings.ToLower(strings.TrimSpace(attrs[k])); v != "" {
			mac := hmac.New(sha256.New, r.key)
			mac.Write([]byte(v))
			return hex.EncodeToString(mac.Sum(nil))
		}
	}
	return ""
}

func applyToolFields(call *toolcall.Call, toolName, rawParams, rawInput string) {
	var params toolParameters
	var input toolInput
	// Malformed JSON leaves the zero value: the call is kept without tool details.
	_ = json.Unmarshal([]byte(rawParams), &params)
	_ = json.Unmarshal([]byte(rawInput), &input)

	switch toolName {
	case mcpToolName:
		call.ToolName = mcpRuleName(params.MCPServerName, params.MCPToolName)
	case "Bash":
		call.ToolName = toolName
		call.Command = MaskSecrets(params.FullCommand)
	case "Read", "Edit", "Write", "NotebookEdit", "MultiEdit":
		call.ToolName = toolName
		call.FilePath = MaskSecrets(input.FilePath)
	case "Grep", "Glob":
		call.ToolName = toolName
		call.FilePath = MaskSecrets(input.Path)
	case "WebFetch":
		call.ToolName = toolName
		call.URLDomain = urlDomain(input.URL)
	default:
		call.ToolName = keptIdentifier(toolName)
	}
}

// mcpRuleName builds "mcp__<server>__<tool>"; "" when either part is missing.
func mcpRuleName(server, tool string) string {
	if server == "" || tool == "" {
		return ""
	}
	server = strings.NewReplacer(".", "_", " ", "_").Replace(server)
	return keptIdentifier("mcp__" + server + "__" + tool)
}

// maxIdentifierLen bounds identifiers such as tool names and session ids.
const maxIdentifierLen = 128

// keptIdentifier returns s when it is a plain identifier (letters, digits, "_", "-", ".", ":") of
// bounded length that does not look like a credential, and "" otherwise. Fields that name things, rather than carry commands or paths,
// are kept only in this shape, so free text can never reach storage through them.
func keptIdentifier(s string) string {
	if len(s) > maxIdentifierLen {
		return ""
	}
	for i := range len(s) {
		c := s[i]
		isPlain := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' ||
			c == '_' || c == '-' || c == '.' || c == ':'
		if !isPlain {
			return ""
		}
	}
	if maskTokenPatterns(s) != s {
		return ""
	}
	return s
}

func urlDomain(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(MaskSecrets(u.Hostname()))
}
