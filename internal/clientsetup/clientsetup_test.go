package clientsetup

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/export"
)

var update = flag.Bool("update", false, "update golden files")

const (
	endpoint = "http://127.0.0.1:4318"
	helper   = "'/opt/homebrew/bin/dwarpal' client token --config '/Users/a/Library/Application Support/dwarpal/dwarpal.yaml'"
)

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Fatalf("%s (-want +got):\n%s", name, diff)
	}
}

func TestNewPlanNewFile(t *testing.T) {
	p, err := NewPlan(Input{Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "new-file.json", p.New)
	golden(t, "new-file.diff", []byte(p.Diff))
	if strings.Contains(string(p.New), "OTEL_EXPORTER_OTLP_HEADERS") {
		t.Fatal("the plan must not write the token header; the helper supplies it")
	}
}

func TestNewPlanMergesAndMasks(t *testing.T) {
	in, err := os.ReadFile(filepath.Join("testdata", "merge-input.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "merge.json", p.New)
	golden(t, "merge.diff", []byte(p.Diff))
	if strings.Contains(p.Diff, "sk-ant-s3cret") {
		t.Fatal("diff shows an env secret")
	}
	want := export.KeyChange{Key: "env.OTEL_EXPORTER_OTLP_ENDPOINT", Replaced: true}
	if !containsChange(p.Changes, want) {
		t.Fatalf("changes %+v lack %+v", p.Changes, want)
	}
	if len(p.Warnings) != 0 {
		t.Fatalf("a clean merge warns: %q", p.Warnings)
	}
}

func containsChange(cs []export.KeyChange, want export.KeyChange) bool {
	for _, c := range cs {
		if c == want {
			return true
		}
	}
	return false
}

func TestNewPlanDiffShowsReformatting(t *testing.T) {
	in := []byte(`{"model":"opus","env":{"ANTHROPIC_API_KEY":"sk-ant-s3cret"}}`) // one line on disk
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Diff, `-{"model":"opus","env":{"ANTHROPIC_API_KEY":"***"}}`) {
		t.Fatalf("diff hides that the one-line file is rewritten:\n%s", p.Diff)
	}
	if strings.Contains(p.Diff, "sk-ant-s3cret") {
		t.Fatal("diff shows an env secret")
	}
}

const (
	oldHelperToken = "dwp_live1234"
	apiKeyToken    = "sk-ant-apikeyhelper"
	gcpRefreshArg  = "gcp-refresh-s3cret"
)

// settingsWithHelpers hand-writes commands that embed secrets, the way a user might.
const settingsWithHelpers = `{
  "model": "opus",
  "apiKeyHelper": "get-key ` + apiKeyToken + `",
  "gcpAuthRefresh": "gcloud-refresh ` + gcpRefreshArg + `",
  "otelHeadersHelper": "echo '{\"Authorization\":\"Bearer ` + oldHelperToken + `\"}'"
}
`

func TestNewPlanDiffMasksReplacedHelperAndCommandKeys(t *testing.T) {
	p, err := NewPlan(Input{Existing: []byte(settingsWithHelpers), Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{oldHelperToken, apiKeyToken, gcpRefreshArg} {
		if strings.Contains(p.Diff, secret) {
			t.Fatalf("diff shows a secret from a command key:\n%s", p.Diff)
		}
	}
	if !strings.Contains(p.Diff, `+  "otelHeadersHelper": "`+helper+`"`) {
		t.Fatalf("diff does not show the new helper command:\n%s", p.Diff)
	}
	if !strings.Contains(p.Diff, `-  "otelHeadersHelper": "***"`) {
		t.Fatalf("diff does not show the old helper as replaced:\n%s", p.Diff)
	}
}

const (
	statusLineSecret = "statusline-s3cret"
	hookSecret       = "hook-s3cret"
	newHookSecret    = "new-hook-s3cret"
)

// settingsWithNestedCommands hand-writes a status line and a hook whose commands embed secrets.
const settingsWithNestedCommands = `{
  "model": "opus",
  "statusLine": {"type": "command", "command": "line ` + statusLineSecret + `"},
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "check ` + hookSecret + `"}]}
    ]
  }
}
`

func TestMaskedDiffMasksNestedCommandsOnBothSides(t *testing.T) {
	newSettings := strings.ReplaceAll(settingsWithNestedCommands, `"model": "opus"`, `"model": "sonnet"`)
	newSettings = strings.ReplaceAll(newSettings, hookSecret, newHookSecret)
	diff, err := MaskedDiff([]byte(settingsWithNestedCommands), []byte(newSettings))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{statusLineSecret, hookSecret, newHookSecret} {
		if strings.Contains(diff, secret) {
			t.Fatalf("diff shows a nested command:\n%s", diff)
		}
	}
	for _, want := range []string{`-  "model": "opus",`, `+  "model": "sonnet",`} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff lost a change (%s):\n%s", want, diff)
		}
	}
	// Masking keeps line positions, so the two command lines are context, not changes.
	for _, line := range strings.Split(diff, "\n") {
		if strings.Contains(line, `"command"`) && (strings.HasPrefix(line, "-") || strings.HasPrefix(line, "+")) {
			t.Fatalf("a masked command line shows as changed: %s\n%s", line, diff)
		}
	}
}

func TestNewPlanDiffMasksNestedCommands(t *testing.T) {
	p, err := NewPlan(Input{Existing: []byte(settingsWithNestedCommands), Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Diff, statusLineSecret) || strings.Contains(p.Diff, hookSecret) {
		t.Fatalf("diff shows a nested command:\n%s", p.Diff)
	}
	if !strings.Contains(string(p.New), hookSecret) || !strings.Contains(string(p.New), statusLineSecret) {
		t.Fatalf("the written settings lost a nested command:\n%s", p.New)
	}
}

func TestNewPlanDiffShowsUnchangedHelper(t *testing.T) {
	in := []byte(`{"otelHeadersHelper":"` + helper + `"}`)
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Diff, `"otelHeadersHelper": "***"`) {
		t.Fatalf("diff masks a helper the plan leaves as it is:\n%s", p.Diff)
	}
}

func TestNewPlanTouchesOnlyEnvAndHelper(t *testing.T) {
	in, err := os.ReadFile(filepath.Join("testdata", "merge-input.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	var before, after map[string]any
	if err := json.Unmarshal(in, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(p.New, &after); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"env", HelperKey} {
		delete(before, k)
		delete(after, k)
	}
	if diff := cmp.Diff(before, after); diff != "" {
		t.Fatalf("keys other than env and %s changed (-before +after):\n%s", HelperKey, diff)
	}
}

func TestNewPlanIsIdempotent(t *testing.T) {
	first, err := NewPlan(Input{Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewPlan(Input{Existing: first.New, Endpoint: endpoint, HelperCommand: helper})
	if err != nil || len(second.Changes) != 0 || second.Diff != "" || string(second.New) != string(first.New) {
		t.Fatalf("second plan: %+v, %v", second, err)
	}
}

func TestNewPlanWarnsAboutOverrides(t *testing.T) {
	in := []byte(`{"env":{"OTEL_EXPORTER_OTLP_HEADERS":"Authorization=Bearer old","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://x"}}`)
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(p.Warnings, "\n")
	for _, key := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"} {
		if !strings.Contains(joined, key) {
			t.Errorf("no warning names %s", key)
		}
	}
	if strings.Contains(joined, "Bearer old") || strings.Contains(joined, "http://x") {
		t.Error("warning shows a value")
	}
}

func TestNewPlanRefuses(t *testing.T) {
	if _, err := NewPlan(Input{Existing: []byte(`{"a":"s3cret",}`), Endpoint: endpoint, HelperCommand: helper}); !errors.Is(err, export.ErrInvalidSettings) || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("invalid JSON: %v", err)
	}
	if _, err := NewPlan(Input{HelperCommand: helper}); !errors.Is(err, export.ErrNoEndpoint) {
		t.Errorf("no endpoint: %v", err)
	}
	if _, err := NewPlan(Input{Endpoint: endpoint}); !errors.Is(err, ErrNoHelperCommand) {
		t.Errorf("no helper: %v", err)
	}
}

func TestHeadersJSON(t *testing.T) {
	const token = "dwp_abc-DEF_123"
	got, err := HeadersJSON(token)
	if err != nil || string(got) != `{"Authorization":"Bearer dwp_abc-DEF_123"}`+"\n" {
		t.Fatalf("HeadersJSON = %q, %v", got, err)
	}
	if _, err := HeadersJSON(`dwp_a","X":"s3cret`); !errors.Is(err, export.ErrInvalidIngestToken) || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("injection attempt: %v", err)
	}
}

func TestHelperCommandQuotes(t *testing.T) {
	got := HelperCommand("/Apps/my bin/dwarpal", "/Users/o'neil/dwarpal.yaml")
	want := `'/Apps/my bin/dwarpal' client token --config '/Users/o'\''neil/dwarpal.yaml'`
	if got != want {
		t.Fatalf("HelperCommand = %s, want %s", got, want)
	}
}

// fuzzSecrets lists the secret-looking strings in existing: env values other than the telemetry
// variables, the top-level command keys, statusLine.command and every hooks.<Event>[].hooks[].command.
// A value is kept only when it occurs once in the
// input and is not part of what the plan writes, so no diff line may legitimately show it.
func fuzzSecrets(existing []byte, planned string) []string {
	var doc struct {
		Env map[string]any `json:"env"`
	}
	var top map[string]any
	if json.Unmarshal(existing, &doc) != nil || json.Unmarshal(existing, &top) != nil {
		return nil
	}
	public := map[string]bool{}
	for _, v := range export.TelemetryEnv(export.Telemetry{Endpoint: endpoint}) {
		public[v.Name] = true
	}
	var candidates []any
	for name, v := range doc.Env {
		if !public[name] {
			candidates = append(candidates, v)
		}
	}
	for _, key := range []string{HelperKey, "apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "gcpAuthRefresh"} {
		candidates = append(candidates, top[key])
	}
	candidates = append(candidates, nestedCommands(top)...)
	var secrets []string
	for _, c := range candidates {
		s, ok := c.(string)
		if ok && len(s) >= 8 && strings.Count(string(existing), s) == 1 && !strings.Contains(planned, s) {
			secrets = append(secrets, s)
		}
	}
	return secrets
}

// nestedCommands returns the statusLine.command value and every hooks.<Event>[].hooks[].command
// value of a decoded settings file; shapes that do not match contribute nothing.
func nestedCommands(top map[string]any) []any {
	var out []any
	if statusLine, ok := top["statusLine"].(map[string]any); ok {
		out = append(out, statusLine["command"])
	}
	events, _ := top["hooks"].(map[string]any)
	for _, event := range events {
		groups, _ := event.([]any)
		for _, group := range groups {
			groupObj, _ := group.(map[string]any)
			handlers, _ := groupObj["hooks"].([]any)
			for _, handler := range handlers {
				handlerObj, _ := handler.(map[string]any)
				out = append(out, handlerObj["command"])
			}
		}
	}
	return out
}

func FuzzNewPlan(f *testing.F) {
	seeds := []string{
		"", "{}", `{"env":{"A":"b"}}`, `{"env":[]}`, `{"a":1,}`, "\ufeff{}", `{"a":{"b":{"c":[1,{"d":null}]}}}`,
		`{"env":{"API_KEY":"fuzz-secret-env","OTEL_LOGS_EXPORTER":"otlp"}}`,
		`{"apiKeyHelper":"get-key fuzz-secret-api","otelHeadersHelper":"echo fuzz-secret-helper","env":{"X":"fuzz-secret-x"}}`,
		settingsWithHelpers, settingsWithNestedCommands,
		`{"statusLine":{"type":"command","command":"fuzz-secret-status"}}`,
		`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"fuzz-secret-hook"}]}]}}`,
		`{"statusLine":{"\u0063ommand":"fuzz-secret-esc-status"},"hooks":{"E":[{"hooks":[{"\u0063ommand":"fuzz-secret-esc-hook"}]}]}}`,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}
	planned := helper + endpoint + HelperKey + diffPath
	for _, v := range export.TelemetryEnv(export.Telemetry{Endpoint: endpoint}) {
		planned += v.Name + v.Value
	}
	f.Fuzz(func(t *testing.T, existing []byte) {
		p, err := NewPlan(Input{Existing: existing, Endpoint: endpoint, HelperCommand: helper})
		if err != nil {
			if !errors.Is(err, export.ErrInvalidSettings) {
				t.Fatalf("unexpected error kind: %v", err)
			}
			return
		}
		if !json.Valid(p.New) {
			t.Fatalf("plan produced invalid JSON: %q", p.New)
		}
		for _, secret := range fuzzSecrets(existing, planned) {
			if strings.Contains(p.Diff, secret) {
				t.Fatalf("diff shows a secret from the input:\n%s", p.Diff)
			}
		}
		again, err := NewPlan(Input{Existing: p.New, Endpoint: endpoint, HelperCommand: helper})
		if err != nil || len(again.Changes) != 0 || again.Diff != "" || string(again.New) != string(p.New) {
			t.Fatalf("not idempotent: %+v, %v", again, err)
		}
	})
}
