package rules

import (
	"errors"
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
	_, err := FromSettingsJSON([]byte(`{"permissions":{"deny":["Read(.env)","Bash("]}}`))
	if !errors.Is(err, ErrInvalidRule) {
		t.Errorf("bad rule: error = %v, want ErrInvalidRule", err)
	}
}
