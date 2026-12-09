package rules

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestFromSettingsJSON(t *testing.T) {
	data := []byte(`{
  "model": "opus",
  "permissions": {
    "allow": ["Bash(npm run test:*)", "Edit(/src/**)"],
    "ask": ["Bash(git push *)"],
    "deny": ["Read(.env)"],
    "defaultMode": "default"
  },
  "env": {"FOO": "bar"}
}`)
	got, err := FromSettingsJSON(data)
	if err != nil {
		t.Fatalf("FromSettingsJSON error = %v", err)
	}
	want := Set{
		Allow: []Rule{{Tool: "Bash", Specifier: "npm run test *"}, {Tool: "Edit", Specifier: "/src/**"}},
		Ask:   []Rule{{Tool: "Bash", Specifier: "git push *"}},
		Deny:  []Rule{{Tool: "Read", Specifier: ".env"}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("FromSettingsJSON mismatch (-want +got):\n%s", diff)
	}
}

// Claude Code reads only the exact keys; Go's case-insensitive struct matching must not let
// "Allow" add rules or "DENY" erase a deny.
func TestFromSettingsJSONExactKeys(t *testing.T) {
	tests := []struct {
		name string
		data string
		want Set
	}{
		{"other-case permissions key ignored", `{"Permissions":{"allow":["Bash"]}}`, Set{}},
		{"other-case list key alone ignored", `{"permissions":{"Allow":["Bash"]}}`, Set{}},
		{"other-case list key ignored", `{"permissions":{"allow":["Read(/src/**)"],"Allow":["Bash"]}}`, Set{Allow: []Rule{{Tool: "Read", Specifier: "/src/**"}}}},
		{"other-case list cannot erase deny", `{"permissions":{"deny":["Read(.env)"],"DENY":[]}}`, Set{Deny: []Rule{{Tool: "Read", Specifier: ".env"}}}},
		{"null list is empty", `{"permissions":{"allow":null,"deny":["Read(.env)"]}}`, Set{Deny: []Rule{{Tool: "Read", Specifier: ".env"}}}},
		{"null permissions is empty", `{"permissions":null}`, Set{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromSettingsJSON([]byte(tt.data))
			if err != nil {
				t.Fatalf("FromSettingsJSON error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("FromSettingsJSON mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFromSettingsJSONNoPermissions(t *testing.T) {
	got, err := FromSettingsJSON([]byte(`{"model":"opus"}`))
	if err != nil {
		t.Fatalf("FromSettingsJSON error = %v", err)
	}
	if diff := cmp.Diff(Set{}, got); diff != "" {
		t.Errorf("want empty set (-want +got):\n%s", diff)
	}
}

func TestFromSettingsJSONErrors(t *testing.T) {
	if _, err := FromSettingsJSON([]byte(`{`)); err == nil {
		t.Error("malformed JSON: want error")
	}
	const secret = "s3cr3t-token-value"
	_, err := FromSettingsJSON([]byte(`{"permissions":{"deny":["Read(.env)","Bash(` + secret + `"]}}`))
	if !errors.Is(err, ErrInvalidRule) {
		t.Errorf("bad rule: error = %v, want ErrInvalidRule", err)
	}
	checkSettingsError(t, err, "permissions.deny[1]", secret)
}

func TestFromSettingsJSONWrongTypes(t *testing.T) {
	const secret = "s3cr3t-token-value"
	tests := []struct {
		name, data, names string
	}{
		{"non-string entry", `{"permissions":{"allow":["Read(` + secret + `)",5]}}`, "permissions.allow[1]"},
		{"object entry", `{"permissions":{"ask":[{"rule":"` + secret + `"}]}}`, "permissions.ask[0]"},
		{"list is not an array", `{"permissions":{"deny":"Read(` + secret + `)"}}`, "permissions.deny"},
		{"permissions is not an object", `{"permissions":"` + secret + `"}`, "permissions"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := FromSettingsJSON([]byte(tt.data))
			if err == nil {
				t.Fatal("want error")
			}
			checkSettingsError(t, err, tt.names, secret)
		})
	}
}

// checkSettingsError asserts the error names the list position and leaves out rule text (S06).
func checkSettingsError(t *testing.T, err error, names, secret string) {
	t.Helper()
	if !strings.Contains(err.Error(), names) {
		t.Errorf("error %q does not name %q", err.Error(), names)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error leaks rule text: %q", err.Error())
	}
}
