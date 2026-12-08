package redact

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var testKey = bytes.Repeat([]byte{7}, 32)

func newRedactor(t testing.TB) *Redactor {
	t.Helper()
	r, err := New(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func pseudonym(v string) string {
	mac := hmac.New(sha256.New, testKey)
	mac.Write([]byte(v))
	return hex.EncodeToString(mac.Sum(nil))
}

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func TestNewRejectsShortKey(t *testing.T) {
	if _, err := New(make([]byte, 31)); !errors.Is(err, ErrShortKey) {
		t.Fatalf("New err = %v, want ErrShortKey", err)
	}
}

func TestRedact(t *testing.T) {
	base := map[string]string{
		"user.email":              "Riya@Acme.io",
		"session.id":              "sess-1",
		"vcs.repository.url.full": "git@github.com:Acme/frontend.git",
		"permission_mode":         "default",
		"tool_use_id":             "toolu_1",
	}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	common := toolcall.Call{
		ToolUseID:      "toolu_1",
		OccurredAt:     t0,
		UserKey:        pseudonym("riya@acme.io"),
		SessionID:      "sess-1",
		Repo:           "github.com/acme/frontend",
		PermissionMode: "default",
	}
	expect := func(f func(*toolcall.Call)) toolcall.Call {
		c := common
		f(&c)
		return c
	}
	tests := []struct {
		name  string
		attrs map[string]string
		want  toolcall.Call
	}{
		{
			name: "bash decision with secret",
			attrs: with(map[string]string{
				"event.name": "tool_decision", "tool_name": "Bash", "decision": "accept", "source": "user_temporary",
				"tool_parameters": `{"bash_command":"npm","full_command":"NPM_TOKEN=abc123 npm publish"}`,
			}),
			want: expect(func(c *toolcall.Call) {
				c.ToolName, c.Command = "Bash", "NPM_TOKEN=*** npm publish"
				c.Decision, c.DecisionSource = toolcall.DecisionAccept, toolcall.SourceUserTemporary
			}),
		},
		{
			name: "prefixed event name",
			attrs: with(map[string]string{
				"event.name": "claude_code.tool_decision", "tool_name": "Bash", "decision": "reject", "source": "user_reject",
				"tool_parameters": `{"full_command":"rm -rf build"}`,
			}),
			want: expect(func(c *toolcall.Call) {
				c.ToolName, c.Command = "Bash", "rm -rf build"
				c.Decision, c.DecisionSource = toolcall.DecisionReject, toolcall.SourceUserReject
			}),
		},
		{
			name: "edit result drops file contents",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "Edit", "decision_type": "accept", "decision_source": "config",
				"tool_input": `{"file_path":"/Users/riya/src/frontend/src/app.ts","old_string":"const a = 1","new_string":"const a = 2"}`,
			}),
			want: expect(func(c *toolcall.Call) {
				c.ToolName, c.FilePath = "Edit", "/Users/riya/src/frontend/src/app.ts"
				c.Decision, c.DecisionSource = toolcall.DecisionAccept, toolcall.SourceConfig
			}),
		},
		{
			name: "grep keeps search path only",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "Grep",
				"tool_input": `{"path":"/Users/riya/src/frontend/src","pattern":"password"}`,
			}),
			want: expect(func(c *toolcall.Call) { c.ToolName, c.FilePath = "Grep", "/Users/riya/src/frontend/src" }),
		},
		{
			name: "webfetch keeps lowercase host only",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "WebFetch",
				"tool_input": `{"url":"https://Docs.Example.com/private/path?token=abc","prompt":"summarize"}`,
			}),
			want: expect(func(c *toolcall.Call) { c.ToolName, c.URLDomain = "WebFetch", "docs.example.com" }),
		},
		{
			name: "mcp name from parameters",
			attrs: with(map[string]string{
				"event.name": "tool_decision", "tool_name": "mcp_tool", "decision": "accept", "source": "config",
				"tool_parameters": `{"mcp_server_name":"acme.github server","mcp_tool_name":"create_pr"}`,
			}),
			want: expect(func(c *toolcall.Call) {
				c.ToolName = "mcp__acme_github_server__create_pr"
				c.Decision, c.DecisionSource = toolcall.DecisionAccept, toolcall.SourceConfig
			}),
		},
		{
			name:  "mcp without parameters leaves name unknown",
			attrs: with(map[string]string{"event.name": "tool_result", "tool_name": "mcp_tool"}),
			want:  common,
		},
		{
			name: "account uuid when email absent",
			attrs: map[string]string{
				"event.name": "tool_result", "tool_use_id": "toolu_1", "tool_name": "Read",
				"user.account_uuid": "acc-42", "user.id": "dev-1",
				"tool_input": `{"file_path":"/x"}`,
			},
			want: toolcall.Call{ToolUseID: "toolu_1", OccurredAt: t0, UserKey: pseudonym("acc-42"), ToolName: "Read", FilePath: "/x"},
		},
		{
			name: "malformed json keeps the call",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "Bash", "tool_parameters": `{"full_command":`,
			}),
			want: expect(func(c *toolcall.Call) { c.ToolName = "Bash" }),
		},
		{
			name: "invalid repo url is dropped",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "Bash", "vcs.repository.url.full": "not a url",
			}),
			want: expect(func(c *toolcall.Call) { c.ToolName, c.Repo = "Bash", "" }),
		},
	}
	r := newRedactor(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := r.Redact(Event{Time: t0.In(time.FixedZone("IST", 19800)), Attributes: tt.attrs})
			if !ok {
				t.Fatal("Redact ok = false, want true")
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatalf("Redact mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRedactSkips(t *testing.T) {
	r := newRedactor(t)
	for name, attrs := range map[string]map[string]string{
		"other event":    {"event.name": "api_request", "tool_use_id": "t"},
		"user prompt":    {"event.name": "claude_code.user_prompt", "tool_use_id": "t"},
		"no event name":  {"tool_use_id": "t"},
		"no tool use id": {"event.name": "tool_result"},
		"blank tool use": {"event.name": "tool_result", "tool_use_id": "  "},
	} {
		if _, ok := r.Redact(Event{Time: t0, Attributes: attrs}); ok {
			t.Errorf("%s: ok = true, want false", name)
		}
	}
}

const (
	canaryEmail   = "canary.dev@acme.example"
	canaryContent = "CANARY_FILE_CONTENT_7f3a"
)

func FuzzRedact(f *testing.F) {
	f.Add("tool_result", "Edit", `{"file_path":"/a/frontend/b"}`, `{"full_command":"ls"}`)
	f.Add("tool_decision", "Bash", `{}`, `{"full_command":"TOKEN=x make"}`)
	f.Add("tool_decision", "mcp_tool", `{}`, `{"mcp_server_name":"a.b","mcp_tool_name":"c"}`)
	f.Fuzz(func(t *testing.T, eventName, toolName, input, params string) {
		r := newRedactor(t)
		attrs := map[string]string{
			"event.name":      eventName,
			"tool_use_id":     "toolu_fuzz",
			"tool_name":       toolName,
			"tool_input":      input,
			"tool_parameters": params,
			"user.email":      canaryEmail,
			"old_string":      canaryContent,
			"new_string":      canaryContent,
			"content":         canaryContent,
		}
		call, ok := r.Redact(Event{Time: t0, Attributes: attrs})
		if !ok {
			return
		}
		if call.ToolUseID != "toolu_fuzz" {
			t.Fatalf("ToolUseID = %q", call.ToolUseID)
		}
		if len(call.UserKey) != 64 {
			t.Fatalf("UserKey = %q, want 64 hex chars", call.UserKey)
		}
		if MaskSecrets(call.Command) != call.Command {
			t.Fatalf("Command not masked: %q", call.Command)
		}
		fuzzed := eventName + toolName + input + params
		fields := strings.Join([]string{call.UserKey, call.SessionID, call.Repo, call.ToolName,
			call.Command, call.FilePath, call.URLDomain, call.PermissionMode}, "\x00")
		if strings.Contains(fields, canaryEmail) {
			t.Fatalf("email leaked: %q", fields)
		}
		if !strings.Contains(fuzzed, canaryContent) && strings.Contains(fields, canaryContent) {
			t.Fatalf("file content leaked: %q", fields)
		}
	})
}

func TestNewRejectsMissingKey(t *testing.T) {
	for name, key := range map[string][]byte{"nil": nil, "empty": {}} {
		if r, err := New(key); !errors.Is(err, ErrShortKey) || r != nil {
			t.Errorf("%s key: New = (%v, %v), want (nil, ErrShortKey)", name, r, err)
		}
	}
}

func TestNewCopiesKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	r, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	for i := range key {
		key[i] = 0
	}
	call, ok := r.Redact(Event{Time: t0, Attributes: map[string]string{
		"event.name": "tool_result", "tool_use_id": "toolu_1", "user.id": "dev-1",
	}})
	if !ok || call.UserKey != pseudonym("dev-1") {
		t.Fatal("Redactor key changed after the caller reused its key slice")
	}
}

// A Redactor not built by New has no key. It must refuse every event instead of
// pseudonymizing with an empty HMAC key.
func TestRedactorWithoutKeyRefusesEvents(t *testing.T) {
	attrs := map[string]string{"event.name": "tool_result", "tool_use_id": "toolu_1", "user.email": "riya@acme.io"}
	var nilRedactor *Redactor
	for name, r := range map[string]*Redactor{"zero value": {}, "nil pointer": nilRedactor} {
		if _, ok := r.Redact(Event{Time: t0, Attributes: attrs}); ok {
			t.Errorf("%s: Redact ok = true, want false", name)
		}
	}
}

func TestPseudonymProperties(t *testing.T) {
	otherKey := bytes.Repeat([]byte{9}, 32)
	other, err := New(otherKey)
	if err != nil {
		t.Fatal(err)
	}
	r := newRedactor(t)
	redact := func(r *Redactor, attrs map[string]string) toolcall.Call {
		t.Helper()
		attrs["event.name"], attrs["tool_use_id"] = "tool_result", "toolu_1"
		call, ok := r.Redact(Event{Time: t0, Attributes: attrs})
		if !ok {
			t.Fatal("Redact ok = false")
		}
		return call
	}
	hexKey := regexp.MustCompile(`^[0-9a-f]{64}$`)

	a := redact(r, map[string]string{"user.email": "riya@acme.io"})
	if !hexKey.MatchString(a.UserKey) {
		t.Fatalf("UserKey %q is not 64 lowercase hex chars", a.UserKey)
	}
	if again := redact(r, map[string]string{"user.email": "riya@acme.io"}); again.UserKey != a.UserKey {
		t.Error("pseudonym is not deterministic")
	}
	if got := redact(r, map[string]string{"user.email": "  RIYA@acme.IO "}); got.UserKey != a.UserKey {
		t.Error("pseudonym is not stable across case and surrounding spaces")
	}
	if got := redact(other, map[string]string{"user.email": "riya@acme.io"}); got.UserKey == a.UserKey {
		t.Error("pseudonym is the same under a different key")
	}
	if got := redact(r, map[string]string{"user.email": "asha@acme.io"}); got.UserKey == a.UserKey {
		t.Error("two users share a pseudonym")
	}
	if got := redact(r, map[string]string{"user.email": "  ", "user.account_uuid": "acc-42"}); got.UserKey != pseudonym("acc-42") {
		t.Error("blank email did not fall through to account uuid")
	}
	for _, leak := range []string{"riya", "acme.io", hex.EncodeToString(testKey), string(testKey)} {
		if strings.Contains(a.UserKey, leak) {
			t.Error("pseudonym contains the raw value or the key")
		}
	}
}

func TestRedactDropsUnsafeIdentifiers(t *testing.T) {
	r := newRedactor(t)
	okAttrs := func(extra map[string]string) map[string]string {
		m := map[string]string{"event.name": "tool_result", "tool_use_id": "toolu_1", "tool_name": "Bash"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	hostile := []string{
		"ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"riya@acme.io",
		"rm -rf /",
		"line\nbreak",
		"has space",
		"\x00nul",
		strings.Repeat("a", 129),
	}
	for _, v := range hostile {
		if _, ok := r.Redact(Event{Time: t0, Attributes: okAttrs(map[string]string{"tool_use_id": v})}); ok {
			t.Errorf("tool_use_id %q: ok = true, want false", fmt.Sprintf("%.8s", v))
		}
		call, ok := r.Redact(Event{Time: t0, Attributes: okAttrs(map[string]string{
			"session.id": v, "permission_mode": v, "tool_name": v,
		})})
		if !ok {
			t.Fatal("Redact ok = false")
		}
		if call.SessionID != "" || call.PermissionMode != "" || call.ToolName != "" {
			t.Errorf("hostile identifier %.8q passed through: session=%t mode=%t tool=%t",
				v, call.SessionID != "", call.PermissionMode != "", call.ToolName != "")
		}
	}
}

func TestRedactAcceptsRealIdentifiers(t *testing.T) {
	r := newRedactor(t)
	call, ok := r.Redact(Event{Time: t0, Attributes: map[string]string{
		"event.name":      "tool_decision",
		"tool_use_id":     "toolu_01A09q90qw90lq917835lq9",
		"session.id":      "2c5f3a4e-6b1d-4f0e-9a77-0d3c8e1b5a42",
		"permission_mode": "bypassPermissions",
		"tool_name":       "NotebookEdit",
	}})
	if !ok {
		t.Fatal("Redact ok = false")
	}
	if call.ToolUseID != "toolu_01A09q90qw90lq917835lq9" || call.SessionID != "2c5f3a4e-6b1d-4f0e-9a77-0d3c8e1b5a42" ||
		call.PermissionMode != "bypassPermissions" || call.ToolName != "NotebookEdit" {
		t.Fatalf("real identifiers were altered: %+v", call)
	}
}

func TestRedactMCPNameRejectsHostileParts(t *testing.T) {
	r := newRedactor(t)
	for name, params := range map[string]string{
		"secret as tool":    `{"mcp_server_name":"acme","mcp_tool_name":"ghp_abcdefghijklmnopqrstuvwxyz0123456789"}`,
		"email as server":   `{"mcp_server_name":"riya@acme.io","mcp_tool_name":"create_pr"}`,
		"spaces in tool":    `{"mcp_server_name":"acme","mcp_tool_name":"do things"}`,
		"newline in server": `{"mcp_server_name":"ac\nme","mcp_tool_name":"create_pr"}`,
	} {
		call, ok := r.Redact(Event{Time: t0, Attributes: map[string]string{
			"event.name": "tool_decision", "tool_use_id": "toolu_1", "tool_name": "mcp_tool", "tool_parameters": params,
		}})
		if !ok {
			t.Fatalf("%s: Redact ok = false", name)
		}
		if call.ToolName != "" {
			t.Errorf("%s: ToolName = %.12q, want unknown", name, call.ToolName)
		}
	}
}

func TestRedactWebFetchHost(t *testing.T) {
	r := newRedactor(t)
	tests := []struct {
		name string
		url  string
		want string
	}{
		{"credentials and port dropped", "https://riya:s3cr3t@Docs.Example.com:8443/a?token=abc#frag", "docs.example.com"},
		{"token as username dropped", "https://ghp_abcdefghijklmnopqrstuvwxyz0123456789@docs.example.com/", "docs.example.com"},
		{"token as subdomain masked", "https://ghp_abcdefghijklmnopqrstuvwxyz0123456789.evil.example/", "***.evil.example"},
		{"upper case token as subdomain masked", "https://AKIAIOSFODNN7EXAMPLE.evil.example/", "***.evil.example"},
		{"no scheme", "docs.example.com/private/path", ""},
		{"escaped host", "https://docs.exa%20mple.com/", ""},
		{"garbage", "::::", ""},
		{"empty", "", ""},
		{"ipv6", "http://[::1]:3000/x", "::1"},
	}
	for _, tt := range tests {
		call, ok := r.Redact(Event{Time: t0, Attributes: map[string]string{
			"event.name": "tool_result", "tool_use_id": "toolu_1", "tool_name": "WebFetch",
			"tool_input": fmt.Sprintf(`{"url":%q}`, tt.url),
		}})
		if !ok {
			t.Fatalf("%s: Redact ok = false", tt.name)
		}
		if call.URLDomain != tt.want {
			t.Errorf("%s: URLDomain = %q, want %q", tt.name, call.URLDomain, tt.want)
		}
	}
}

func TestRedactMasksSecretsInPaths(t *testing.T) {
	r := newRedactor(t)
	for tool, key := range map[string]string{"Read": "file_path", "Grep": "path"} {
		call, ok := r.Redact(Event{Time: t0, Attributes: map[string]string{
			"event.name": "tool_result", "tool_use_id": "toolu_1", "tool_name": tool,
			"tool_input": fmt.Sprintf(`{%q:"/home/riya@acme.io/ghp_abcdefghijklmnopqrstuvwxyz0123456789/app"}`, key),
		}})
		if !ok {
			t.Fatalf("%s: Redact ok = false", tool)
		}
		if strings.Contains(call.FilePath, "riya") || strings.Contains(call.FilePath, "ghp_") {
			t.Errorf("%s: FilePath was not masked", tool)
		}
	}
}

func TestRedactDropsRepoCredentials(t *testing.T) {
	r := newRedactor(t)
	call, ok := r.Redact(Event{Time: t0, Attributes: map[string]string{
		"event.name": "tool_result", "tool_use_id": "toolu_1",
		"vcs.repository.url.full": "https://riya:ghp_abcdefghijklmnopqrstuvwxyz0123456789@GitHub.com/Acme/Frontend.git?x=1",
	}})
	if !ok || call.Repo != "github.com/acme/frontend" {
		t.Fatalf("Repo = %q, want credential-free github.com/acme/frontend", call.Repo)
	}
}

// Every attribute outside the keep-list carries a canary. None may reach the Call.
func TestRedactNeverEmitsUnlistedAttributes(t *testing.T) {
	r := newRedactor(t)
	call, ok := r.Redact(Event{Time: t0, Attributes: map[string]string{
		"event.name":  "tool_result",
		"tool_use_id": "toolu_1",
		"tool_name":   "Edit",
		"user.email":  "CANARY_EMAIL@acme.io",
		"user.id":     "CANARY_USER_ID",
		"prompt":      "CANARY_PROMPT",
		"old_string":  "CANARY_OLD",
		"new_string":  "CANARY_NEW",
		"content":     "CANARY_CONTENT",
		"error":       "CANARY_ERROR",
		"tool_input": `{"file_path":"/a/b","old_string":"CANARY_OLD_NESTED","new_string":"CANARY_NEW_NESTED",` +
			`"content":"CANARY_CONTENT_NESTED","pattern":"CANARY_PATTERN","prompt":"CANARY_PROMPT_NESTED"}`,
		"tool_parameters": `{"bash_command":"CANARY_BASH","description":"CANARY_DESCRIPTION","full_command":"ls"}`,
	}})
	if !ok {
		t.Fatal("Redact ok = false")
	}
	if dump := fmt.Sprintf("%+v", call); strings.Contains(dump, "CANARY") {
		t.Fatal("a value outside the keep-list reached the Call")
	}
}
