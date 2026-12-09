package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

func bash(spec string) rules.Rule { return rules.Rule{Tool: "Bash", Specifier: spec} }

func TestMergeSettings(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		add      rules.Set
		want     string
	}{
		{
			name: "new file",
			add:  rules.Set{Allow: []rules.Rule{bash("npm test *"), bash("go test *")}},
			want: "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(go test *)\",\n      \"Bash(npm test *)\"\n    ]\n  }\n}\n",
		},
		{
			name: "nothing to add keeps file without permissions",
			want: "{}\n",
		},
		{
			name:     "empty object gets permissions",
			existing: `{}`,
			add:      rules.Set{Deny: []rules.Rule{bash("rm -rf *")}},
			want:     "{\n  \"permissions\": {\n    \"deny\": [\n      \"Bash(rm -rf *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "preserves other keys, their order and number text",
			existing: `{"model":"sonnet","cleanupPeriodDays":30.0,"env":{"A":"x<y"},"permissions":{"deny":["Read(./.env)"]},"hooks":{}}`,
			add:      rules.Set{Allow: []rules.Rule{bash("npm test *")}},
			want: "{\n  \"model\": \"sonnet\",\n  \"cleanupPeriodDays\": 30.0,\n  \"env\": {\n    \"A\": \"x<y\"\n  },\n" +
				"  \"permissions\": {\n    \"deny\": [\n      \"Read(./.env)\"\n    ],\n    \"allow\": [\n      \"Bash(npm test *)\"\n    ]\n  },\n" +
				"  \"hooks\": {}\n}\n",
		},
		{
			name:     "number text and unescaped characters survive",
			existing: `{"a":1e5,"b":-0.0,"c":12345678901234567890,"d":"é\/<>&","e":[true,false,null]}`,
			want: "{\n  \"a\": 1e5,\n  \"b\": -0.0,\n  \"c\": 12345678901234567890,\n  \"d\": \"é/<>&\",\n" +
				"  \"e\": [\n    true,\n    false,\n    null\n  ]\n}\n",
		},
		{
			name:     "missing permissions key is appended last",
			existing: `{"model":"sonnet"}`,
			add:      rules.Set{Ask: []rules.Rule{bash("git push *")}},
			want:     "{\n  \"model\": \"sonnet\",\n  \"permissions\": {\n    \"ask\": [\n      \"Bash(git push *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "differently cased Permissions is an unknown key kept verbatim",
			existing: `{"Permissions":{"allow":["Bash(ls)"]}}`,
			add:      rules.Set{Allow: []rules.Rule{bash("ls *")}},
			want: "{\n  \"Permissions\": {\n    \"allow\": [\n      \"Bash(ls)\"\n    ]\n  },\n" +
				"  \"permissions\": {\n    \"allow\": [\n      \"Bash(ls *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "never removes existing rules, sorts and dedups",
			existing: `{"permissions":{"allow":["Bash(make build *)","Bash(npm test *)","Bash(make build *)"]}}`,
			add:      rules.Set{Allow: []rules.Rule{bash("npm test *"), bash("go vet *")}},
			want: "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(go vet *)\",\n      \"Bash(make build *)\",\n" +
				"      \"Bash(npm test *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "human deny and ask stay when the same rule is added to allow",
			existing: `{"permissions":{"deny":["Bash(rm *)"],"ask":["Bash(git push *)"]}}`,
			add:      rules.Set{Allow: []rules.Rule{bash("rm *"), bash("git push *")}},
			want: "{\n  \"permissions\": {\n    \"deny\": [\n      \"Bash(rm *)\"\n    ],\n    \"ask\": [\n      \"Bash(git push *)\"\n    ],\n" +
				"    \"allow\": [\n      \"Bash(git push *)\",\n      \"Bash(rm *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "keeps non-rule permission keys",
			existing: `{"permissions":{"defaultMode":"acceptEdits","additionalDirectories":["../lib"]}}`,
			add:      rules.Set{Deny: []rules.Rule{bash("rm -rf *")}},
			want: "{\n  \"permissions\": {\n    \"defaultMode\": \"acceptEdits\",\n    \"additionalDirectories\": [\n      \"../lib\"\n    ],\n" +
				"    \"deny\": [\n      \"Bash(rm -rf *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "empty existing list stays",
			existing: `{"permissions":{"ask":[]}}`,
			want:     "{\n  \"permissions\": {\n    \"ask\": []\n  }\n}\n",
		},
		{
			name:     "whitespace-only file is a new file",
			existing: " \n",
			add:      rules.Set{Allow: []rules.Rule{bash("ls *")}},
			want:     "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(ls *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "invalid UTF-8 becomes U+FFFD in existing and new rules",
			existing: "{\"permissions\":{\"allow\":[\"Bash(a\xff)\"]}}",
			add:      rules.Set{Allow: []rules.Rule{bash("b\xfe")}},
			want:     "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(a�)\",\n      \"Bash(b�)\"\n    ]\n  }\n}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var existing []byte
			if tt.existing != "" {
				existing = []byte(tt.existing)
			}
			got, err := MergeSettings(existing, tt.add)
			if err != nil {
				t.Fatalf("MergeSettings: %v", err)
			}
			if string(got) != tt.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tt.want)
			}
			again, err := MergeSettings(got, tt.add)
			if err != nil {
				t.Fatalf("re-merge: %v", err)
			}
			if !bytes.Equal(again, got) {
				t.Fatalf("re-run not byte-identical:\n%s", again)
			}
		})
	}
}

func TestMergeSettingsAddingPresentRulesIsANoOp(t *testing.T) {
	existing := []byte("{\n  \"model\": \"sonnet\",\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(ls *)\"\n    ],\n" +
		"    \"ask\": [\n      \"Bash(git push *)\"\n    ],\n    \"deny\": [\n      \"Bash(rm *)\"\n    ]\n  }\n}\n")
	add := rules.Set{
		Allow: []rules.Rule{bash("ls *")},
		Ask:   []rules.Rule{bash("git push *")},
		Deny:  []rules.Rule{bash("rm *")},
	}
	got, err := MergeSettings(existing, add)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, existing) {
		t.Fatalf("re-adding present rules changed the file:\n%s", got)
	}
}

func TestMergeSettingsPutsEachRuleInItsBehaviorList(t *testing.T) {
	add := rules.Set{
		Allow: []rules.Rule{bash("npm test *"), {Tool: "WebFetch", Specifier: "domain:example.com"}},
		Ask:   []rules.Rule{bash("git push *")},
		Deny:  []rules.Rule{{Tool: "Read", Specifier: "//**/.env"}, {Tool: "mcp__github"}},
	}
	existing := []byte(`{"permissions":{"deny":["WebFetch"],"ask":["Edit(/src/**)"]}}`)
	out, err := MergeSettings(existing, add)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rules.FromSettingsJSON(out)
	if err != nil {
		t.Fatalf("output does not re-parse: %v", err)
	}
	want := rules.Set{
		Allow: []rules.Rule{bash("npm test *"), {Tool: "WebFetch", Specifier: "domain:example.com"}},
		Ask:   []rules.Rule{bash("git push *"), {Tool: "Edit", Specifier: "/src/**"}},
		Deny:  []rules.Rule{{Tool: "Read", Specifier: "//**/.env"}, {Tool: "WebFetch"}, {Tool: "mcp__github"}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("rule lists (-want +got):\n%s", diff)
	}
}

func TestMergeSettingsRejectsRulesThatDoNotReparse(t *testing.T) {
	tests := map[string]rules.Set{
		"newline in specifier":  {Allow: []rules.Rule{bash("ls SECRET\n")}},
		"unbalanced tool name":  {Deny: []rules.Rule{{Tool: "Bash(SECRET"}}},
		"tool name with spaces": {Ask: []rules.Rule{{Tool: " Bash", Specifier: "SECRET"}}},
		"colon-star form":       {Allow: []rules.Rule{bash("SECRET:*")}},
	}
	for name, add := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := MergeSettings(nil, add)
			if !errors.Is(err, rules.ErrInvalidRule) {
				t.Fatalf("err = %v, want rules.ErrInvalidRule", err)
			}
			if strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("error echoes rule text: %v", err)
			}
		})
	}
}

func TestMergeSettingsRejectsUnmergeableFiles(t *testing.T) {
	tests := map[string]string{
		"comment":                    "// team settings\n{}",
		"byte order mark":            "\xEF\xBB\xBF{}",
		"non-JSON whitespace only":   " ",
		"trailing comma":             `{"a":1,}`,
		"single quotes":              `{'a':1}`,
		"NaN":                        `{"a":NaN}`,
		"invalid UTF-8 outside":      "{\"a\":\xff}",
		"top-level array":            `[]`,
		"top-level string":           `"x"`,
		"top-level null":             `null`,
		"trailing data":              `{}{}`,
		"trailing garbage":           `{} x`,
		"duplicate key":              `{"a":1,"a":2}`,
		"duplicate key via escape":   `{"allow":1,"allow":2}`,
		"duplicate permissions":      `{"permissions":{},"permissions":{"allow":[]}}`,
		"duplicate nested deny":      `{"permissions":{"deny":["Bash(rm *)"],"deny":[]}}`,
		"permissions not object":     `{"permissions":[]}`,
		"permissions null":           `{"permissions":null}`,
		"allow not array":            `{"permissions":{"allow":"Bash"}}`,
		"ask not array":              `{"permissions":{"ask":{}}}`,
		"deny null":                  `{"permissions":{"deny":null}}`,
		"allow holds a number":       `{"permissions":{"allow":[1]}}`,
		"deny holds null":            `{"permissions":{"deny":[null]}}`,
		"truncated":                  `{"permissions":{"allow":["Bash(ls *)"`,
		"nested beyond max depth":    string(bytes.Repeat([]byte("["), maxDepth+2)),
		"object nested beyond depth": nested(maxDepth + 1),
		"very deep unterminated":     strings.Repeat(`{"a":`, 100000),
	}
	for name, existing := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := MergeSettings([]byte(existing), rules.Set{Allow: []rules.Rule{bash("ls *")}})
			if !errors.Is(err, ErrInvalidSettings) {
				t.Fatalf("err = %v, want ErrInvalidSettings", err)
			}
		})
	}
}

// nested returns a valid settings object whose deepest value sits inside levels containers,
// counting the top-level object.
func nested(levels int) string {
	inner := levels - 1
	return `{"a":` + strings.Repeat("[", inner) + strings.Repeat("]", inner) + `}`
}

func TestMergeSettingsAcceptsMaxDepth(t *testing.T) {
	if _, err := MergeSettings([]byte(nested(maxDepth)), rules.Set{}); err != nil {
		t.Fatalf("%d levels rejected: %v", maxDepth, err)
	}
	if _, err := MergeSettings([]byte(nested(maxDepth+1)), rules.Set{}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("%d levels: err = %v, want ErrInvalidSettings", maxDepth+1, err)
	}
}

func TestMergeSettingsErrorsHideContent(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		wantKey  string
	}{
		{"trailing comma after secret", `{"env":{"T":"dwp_SECRET"},}`, ""},
		{"bare word", `{"env":SECRET}`, ""},
		{"truncated string", `{"env":{"T":"dwp_SECRET`, ""},
		{"wrong element type", `{"permissions":{"allow":["Bash(SECRET)",1]}}`, "permissions.allow"},
		{"duplicate key names the key only", `{"permissions":{"allow":["Bash(SECRET)"],"allow":[]}}`, `"allow"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := MergeSettings([]byte(tt.existing), rules.Set{})
			if !errors.Is(err, ErrInvalidSettings) {
				t.Fatalf("err = %v, want ErrInvalidSettings", err)
			}
			msg := err.Error()
			if strings.Contains(msg, "SECRET") || strings.Contains(msg, "'S'") || strings.Contains(msg, "invalid character") {
				t.Fatalf("error echoes file content: %v", err)
			}
			if tt.wantKey != "" && !strings.Contains(msg, tt.wantKey) {
				t.Fatalf("error %q does not name %s", msg, tt.wantKey)
			}
		})
	}
}

func FuzzMergeSettings(f *testing.F) {
	f.Add([]byte(`{"permissions":{"allow":["Bash(ls *)"]}}`), "npm test *")
	f.Add([]byte(`{"model":"sonnet","env":{"A":"1"}}`), "go test *")
	f.Add([]byte(``), "\x89")
	f.Add([]byte(`{"a":[1,2.50,true,null,{"b":"é"}]}`), "")
	f.Add([]byte(`{"Permissions":{"allow":["Bash(ls)"]}}`), "ls *")
	f.Add([]byte(`{"permissions":{"deny":["Bash(rm *)"],"ask":["Bash(git push *)"]}}`), "rm *")
	f.Fuzz(func(t *testing.T, existing []byte, spec string) {
		learned := bash(spec)
		add := rules.Set{Allow: []rules.Rule{learned}}
		out, err := MergeSettings(existing, add)
		if err != nil {
			return // invalid input is rejected, never overwritten
		}
		if !json.Valid(out) {
			t.Fatalf("output is not valid JSON:\n%s", out)
		}
		again, err := MergeSettings(out, add)
		if err != nil {
			t.Fatalf("output does not re-merge: %v\n%s", err, out)
		}
		if !bytes.Equal(again, out) {
			t.Fatalf("re-run not byte-identical:\n%s\n---\n%s", out, again)
		}
		before := permissionLists(t, existing)
		after := permissionLists(t, out)
		added := strings.ToValidUTF8(learned.String(), "�")
		for _, key := range []string{"allow", "ask", "deny"} {
			for _, r := range before[key] {
				if !slices.Contains(after[key], r) {
					t.Fatalf("existing %s rule %q was removed", key, r)
				}
			}
			for _, r := range after[key] {
				if !slices.Contains(before[key], r) && (key != "allow" || r != added) {
					t.Fatalf("%s gained a rule that was neither present nor added: %q", key, r)
				}
			}
			if !slices.IsSorted(after[key]) || len(slices.Compact(slices.Clone(after[key]))) != len(after[key]) {
				t.Fatalf("%s is not sorted and de-duplicated: %q", key, after[key])
			}
		}
		if !slices.Contains(after["allow"], added) {
			t.Fatalf("learned rule %q missing from allow", added)
		}
	})
}

// permissionLists reads permissions.allow/ask/deny with exact, case-sensitive keys, as
// MergeSettings and Claude Code do. Struct decoding would match "Permissions" too. Missing
// lists are absent from the map. data must already have been accepted by MergeSettings.
func permissionLists(t *testing.T, data []byte) map[string][]string {
	t.Helper()
	lists := map[string][]string{}
	if len(bytes.Trim(data, jsonWhitespace)) == 0 {
		return lists
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("accepted input does not decode: %v", err)
	}
	raw, ok := top["permissions"]
	if !ok {
		return lists
	}
	var perms map[string]json.RawMessage
	if err := json.Unmarshal(raw, &perms); err != nil {
		t.Fatalf("accepted permissions does not decode: %v", err)
	}
	for _, key := range []string{"allow", "ask", "deny"} {
		raw, ok := perms[key]
		if !ok {
			continue
		}
		var list []string
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("accepted permissions.%s does not decode: %v", key, err)
		}
		lists[key] = list
	}
	return lists
}

// Settings files and diff.patch are read in terminals and editors. A rune that is invisible or
// reorders text (bidi controls, zero-width and other format runes, C1 controls) must be written
// as a JSON escape: the same JSON value, but visible to a reviewer.
func TestMergeSettingsEscapesHiddenRunes(t *testing.T) {
	existing := []byte("{\"note\":\"a\u200bb\",\"x\u0085\":1}")
	add := rules.Set{Allow: []rules.Rule{bash("a\u202e b *"), bash("tag\U000E0041 *")}}
	got, err := MergeSettings(existing, add)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range string(got) {
		if r != '\n' && !unicode.IsGraphic(r) {
			t.Fatalf("output holds raw rune %U:\n%q", r, got)
		}
	}
	want := "{\n  \"note\": \"a\\u200bb\",\n  \"x\\u0085\": 1,\n  \"permissions\": {\n    \"allow\": [\n" +
		"      \"Bash(a\\u202e b *)\",\n      \"Bash(tag\\udb40\\udc41 *)\"\n    ]\n  }\n}\n"
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	read, err := rules.FromSettingsJSON(got)
	if err != nil {
		t.Fatalf("output does not re-parse: %v", err)
	}
	if diff := cmp.Diff(add.Allow, read.Allow); diff != "" {
		t.Errorf("escaped rules read back differently (-want +got):\n%s", diff)
	}
	again, err := MergeSettings(got, add)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, got) {
		t.Fatalf("re-run not byte-identical:\n%s", again)
	}
}
