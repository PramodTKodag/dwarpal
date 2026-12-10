package export

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

var testDeny = []denylist.Entry{
	{Rule: bash("rm -rf *"), Reason: "destructive", Builtin: true},
	{Rule: rules.Rule{Tool: "Read", Specifier: "//**/.env"}, Reason: "secrets", Builtin: true},
}

var staticWarnings = []string{warnServerManaged, warnNotSecurityBoundary, warnRepoRoot}

func TestCompanySettingsNewFileWithToken(t *testing.T) {
	floor := rules.Set{Allow: []rules.Rule{bash("git status *")}}
	got, warnings, err := CompanySettings(nil, floor, testDeny, Telemetry{
		Endpoint:    "https://dwarpal.example.test",
		IngestToken: "dwp_abc123",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "permissions": {
    "allow": [
      "Bash(git status *)"
    ],
    "deny": [
      "Bash(rm -rf *)",
      "Read(//**/.env)"
    ]
  },
  "env": {
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "https://dwarpal.example.test",
    "OTEL_LOG_TOOL_DETAILS": "1",
    "OTEL_METRICS_INCLUDE_REPOSITORY": "true",
    "OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_abc123"
  }
}
`
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("company file (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(staticWarnings, warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
}

func TestCompanySettingsWithoutTokenWarns(t *testing.T) {
	got, warnings, err := CompanySettings(nil, rules.Set{}, nil, Telemetry{Endpoint: "https://d.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), EnvOTLPHeaders) {
		t.Errorf("headers written without a token:\n%s", got)
	}
	if !slices.Contains(warnings, warnNoIngestToken) {
		t.Errorf("warnings %q lack the missing-token warning", warnings)
	}
	if !slices.Equal(warnings[len(warnings)-len(staticWarnings):], staticWarnings) {
		t.Errorf("static warnings are not last: %q", warnings)
	}
}

// Every export, with or without the company file, ends its warnings with these two, and the
// company file's own warnings end with them too.
func TestAlwaysWarningsAreTheLastCompanyWarnings(t *testing.T) {
	want := []string{warnNotSecurityBoundary, warnRepoRoot}
	if diff := cmp.Diff(want, AlwaysWarnings()); diff != "" {
		t.Errorf("AlwaysWarnings (-want +got):\n%s", diff)
	}
	_, warnings, err := CompanySettings(nil, rules.Set{}, nil, Telemetry{Endpoint: "https://d.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(warnings[len(warnings)-len(want):], want) {
		t.Errorf("company warnings do not end with AlwaysWarnings: %q", warnings)
	}
}

func TestCompanySettingsKeepsExistingHeaderWithoutToken(t *testing.T) {
	existing := []byte(`{"env":{"OTEL_EXPORTER_OTLP_HEADERS":"Authorization=Bearer dwp_old"}}`)
	got, warnings, err := CompanySettings(existing, rules.Set{}, nil, Telemetry{Endpoint: "https://d.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_old"`) {
		t.Errorf("existing header dropped:\n%s", got)
	}
	if slices.Contains(warnings, warnNoIngestToken) {
		t.Errorf("missing-token warning despite an existing header")
	}
}

// Claude Code gives the logs-specific OTLP settings precedence over the general ones, so an
// existing company file carrying one keeps telemetry going elsewhere. Dwarpal keeps the key,
// warns by name and never echoes its value, which can be a URL with credentials.
func TestCompanySettingsWarnsOnLogsSpecificOTLPKeys(t *testing.T) {
	tel := Telemetry{Endpoint: "https://d.example.test", IngestToken: "dwp_NEWTOKEN"}
	tests := []struct {
		name     string
		key      string
		existing string
	}{
		{"endpoint", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", `https://user:LEAKYPASS@other.example.test`},
		{"headers", "OTEL_EXPORTER_OTLP_LOGS_HEADERS", `Authorization=Bearer LEAKYPASS`},
		{"protocol", "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL", `grpc`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			existing := []byte(`{"env":{"` + tt.key + `":"` + tt.existing + `"}}`)
			got, warnings, err := CompanySettings(existing, rules.Set{}, nil, tel)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"The existing company file sets " + tt.key + ", which overrides the " +
				"setting Dwarpal writes; remove it or telemetry will not reach Dwarpal."}
			want = append(want, staticWarnings...)
			if diff := cmp.Diff(want, warnings); diff != "" {
				t.Errorf("warnings (-want +got):\n%s", diff)
			}
			for _, w := range warnings {
				if strings.Contains(w, "LEAKYPASS") {
					t.Errorf("warning echoes a value: %q", w)
				}
			}
			if !strings.Contains(string(got), `"`+tt.key+`": "`+tt.existing+`"`) {
				t.Errorf("company file dropped or rewrote %s:\n%s", tt.key, got)
			}
		})
	}
	t.Run("absent", func(t *testing.T) {
		_, warnings, err := CompanySettings([]byte(`{"env":{"HTTPS_PROXY":"http://proxy:3128"}}`), rules.Set{}, nil, tel)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(staticWarnings, warnings); diff != "" {
			t.Errorf("warnings (-want +got):\n%s", diff)
		}
	})
}

func TestCompanySettingsMergesIntoExisting(t *testing.T) {
	existing := []byte(`{
  "allowManagedPermissionRulesOnly": true,
  "permissions": {"deny": ["WebFetch"], "allow": ["Bash(make *)"]},
  "env": {"HTTPS_PROXY": "http://proxy:3128", "OTEL_EXPORTER_OTLP_ENDPOINT": "https://old.example.test"},
  "companyAnnouncements": ["Be kind"]
}`)
	tel := Telemetry{Endpoint: "https://dwarpal.example.test", IngestToken: "dwp_abc123"}
	got, warnings, err := CompanySettings(existing, rules.Set{}, testDeny, tel)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "allowManagedPermissionRulesOnly": true,
  "permissions": {
    "deny": [
      "Bash(rm -rf *)",
      "Read(//**/.env)",
      "WebFetch"
    ],
    "allow": [
      "Bash(make *)"
    ]
  },
  "env": {
    "HTTPS_PROXY": "http://proxy:3128",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "https://dwarpal.example.test",
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_LOG_TOOL_DETAILS": "1",
    "OTEL_METRICS_INCLUDE_REPOSITORY": "true",
    "OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_abc123"
  },
  "companyAnnouncements": [
    "Be kind"
  ]
}
`
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("company file (-want +got):\n%s", diff)
	}
	wantWarnings := append([]string{
		warnManagedOnly,
		"The existing company file set OTEL_EXPORTER_OTLP_ENDPOINT to a different value; Dwarpal replaced it.",
	}, staticWarnings...)
	if diff := cmp.Diff(wantWarnings, warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
	again, _, err := CompanySettings(got, rules.Set{}, testDeny, tel)
	if err != nil || string(again) != string(got) {
		t.Errorf("re-run not byte-identical (err %v):\n%s", err, again)
	}
}

func TestCompanySettingsRuleLists(t *testing.T) {
	existing := []byte(`{"permissions":{"ask":["Bash(git push *)"],"deny":["Bash(curl *)"]}}`)
	floor := rules.Set{
		Allow: []rules.Rule{bash("git status *"), bash("curl *")},
		Ask:   []rules.Rule{bash("npm publish *")},
		Deny:  []rules.Rule{bash("sudo *")},
	}
	got, _, err := CompanySettings(existing, floor, testDeny, Telemetry{Endpoint: "https://d.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	set, err := rules.FromSettingsJSON(got)
	if err != nil {
		t.Fatalf("output does not re-parse: %v", err)
	}
	want := rules.Set{
		Allow: []rules.Rule{bash("curl *"), bash("git status *")},
		Ask:   []rules.Rule{bash("git push *"), bash("npm publish *")},
		Deny:  []rules.Rule{bash("curl *"), bash("rm -rf *"), bash("sudo *"), {Tool: "Read", Specifier: "//**/.env"}},
	}
	if diff := cmp.Diff(want, set); diff != "" {
		t.Errorf("rule lists (-want +got):\n%s", diff)
	}
}

func TestCompanySettingsNeverSetsManagedOnly(t *testing.T) {
	tel := Telemetry{Endpoint: "https://d.example.test", IngestToken: "dwp_abc123"}
	got, warnings, err := CompanySettings(nil, rules.Set{}, testDeny, tel)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "allowManagedPermissionRulesOnly") {
		t.Errorf("new company file sets allowManagedPermissionRulesOnly:\n%s", got)
	}
	if slices.Contains(warnings, warnManagedOnly) {
		t.Errorf("managed-only warning without the setting")
	}

	for value, wantWarn := range map[string]bool{"true": true, "false": false, `"true"`: true, "1": true} {
		existing := []byte(`{"allowManagedPermissionRulesOnly":` + value + `}`)
		got, warnings, err := CompanySettings(existing, rules.Set{}, nil, tel)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), `"allowManagedPermissionRulesOnly": `+value) {
			t.Errorf("value %s not kept verbatim:\n%s", value, got)
		}
		if slices.Contains(warnings, warnManagedOnly) != wantWarn {
			t.Errorf("value %s: managed-only warning = %v, want %v", value, !wantWarn, wantWarn)
		}
	}
}

func TestCompanySettingsReplacedValuesStayOutOfWarnings(t *testing.T) {
	existing := []byte(`{"env":{"OTEL_EXPORTER_OTLP_HEADERS":"Authorization=Bearer dwp_OLDSECRET","CLAUDE_CODE_ENABLE_TELEMETRY":"1"}}`)
	_, warnings, err := CompanySettings(existing, rules.Set{}, nil,
		Telemetry{Endpoint: "https://d.example.test", IngestToken: "dwp_NEWSECRET"})
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{
		"The existing company file set OTEL_EXPORTER_OTLP_HEADERS to a different value; Dwarpal replaced it.",
	}, staticWarnings...)
	if diff := cmp.Diff(want, warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
	for _, w := range warnings {
		if strings.Contains(w, "SECRET") {
			t.Errorf("warning echoes a value: %q", w)
		}
	}
}

func TestCompanySettingsErrors(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		tel      Telemetry
		want     error
	}{
		{"no endpoint", "", Telemetry{}, ErrNoEndpoint},
		{"token with space", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a b"}, ErrInvalidIngestToken},
		{"token with comma", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a,x=y"}, ErrInvalidIngestToken},
		{"token with newline", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a\n"}, ErrInvalidIngestToken},
		{"token with carriage return", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a\rX=1"}, ErrInvalidIngestToken},
		{"token with tab", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a\tb"}, ErrInvalidIngestToken},
		{"token with DEL", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a\x7f"}, ErrInvalidIngestToken},
		{"token with quote", "", Telemetry{Endpoint: "https://d", IngestToken: `dwp_a"b`}, ErrInvalidIngestToken},
		{"token with non-ASCII", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a b"}, ErrInvalidIngestToken},
		{"token without dwp_ prefix", "", Telemetry{Endpoint: "https://d", IngestToken: "abc123"}, ErrInvalidIngestToken},
		{"token that is only the prefix", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_"}, ErrInvalidIngestToken},
		{"invalid json", "{", Telemetry{Endpoint: "https://d"}, ErrInvalidSettings},
		{"env not object", `{"env":"x"}`, Telemetry{Endpoint: "https://d"}, ErrInvalidSettings},
		{"permissions not object", `{"permissions":[]}`, Telemetry{Endpoint: "https://d"}, ErrInvalidSettings},
		{"deny not array", `{"permissions":{"deny":"WebFetch"}}`, Telemetry{Endpoint: "https://d"}, ErrInvalidSettings},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := CompanySettings([]byte(tt.existing), rules.Set{}, nil, tt.tel)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			// The message names the "dwp_" form, so look for the rest of the token.
			if body := strings.TrimPrefix(tt.tel.IngestToken, "dwp_"); body != "" && strings.Contains(err.Error(), body) {
				t.Fatalf("error echoes the token: %v", err)
			}
		})
	}
}

func TestCompanySettingsAcceptsGeneratedTokenAlphabet(t *testing.T) {
	token := "dwp_" + "AZaz09-_" + strings.Repeat("x", 35)
	got, _, err := CompanySettings(nil, rules.Set{}, nil, Telemetry{Endpoint: "https://d", IngestToken: token})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer `+token+`"`) {
		t.Errorf("header missing:\n%s", got)
	}
}

// diff.patch is pasted into pull requests and chats, so every company env value that may be a
// secret is masked: the ingest token header and anything else (a proxy URL with credentials).
func TestMaskEnvSecrets(t *testing.T) {
	existing := []byte(`{"model":"sonnet","env":{"HTTPS_PROXY":"http://user:SECRET-PASS@proxy:3128",` +
		`"OTEL_EXPORTER_OTLP_HEADERS":"Authorization=Bearer dwp_SECRET","CLAUDE_CODE_ENABLE_TELEMETRY":"1",` +
		`"OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"http/protobuf",` +
		`"OTEL_EXPORTER_OTLP_ENDPOINT":"https://d","OTEL_LOG_TOOL_DETAILS":"1",` +
		`"OTEL_METRICS_INCLUDE_REPOSITORY":"true","RETRIES":3,"NESTED":{"k":"SECRET-NESTED"}},` +
		`"permissions":{"allow":["Bash(ls *)"]}}`)
	got, err := MaskEnvSecrets(existing)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "model": "sonnet",
  "env": {
    "HTTPS_PROXY": "***",
    "OTEL_EXPORTER_OTLP_HEADERS": "***",
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "https://d",
    "OTEL_LOG_TOOL_DETAILS": "1",
    "OTEL_METRICS_INCLUDE_REPOSITORY": "true",
    "RETRIES": "***",
    "NESTED": "***"
  },
  "permissions": {
    "allow": [
      "Bash(ls *)"
    ]
  }
}
`
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("masked settings (-want +got):\n%s", diff)
	}
}

func TestMaskEnvSecretsKeepsAbsentAndEnvFreeFiles(t *testing.T) {
	if got, err := MaskEnvSecrets(nil); got != nil || err != nil {
		t.Errorf("MaskEnvSecrets(nil) = %q, %v; want nil, nil", got, err)
	}
	got, err := MaskEnvSecrets([]byte(`{"model":"sonnet"}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"model\": \"sonnet\"\n}\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMaskEnvSecretsRejectsWithoutEchoingValues(t *testing.T) {
	for name, in := range map[string]string{
		"env not an object": `{"env":"SECRET-VALUE"}`,
		"malformed":         `{"env":{"A":"SECRET-VALUE"`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := MaskEnvSecrets([]byte(in))
			if !errors.Is(err, ErrInvalidSettings) {
				t.Fatalf("err = %v, want ErrInvalidSettings", err)
			}
			if strings.Contains(err.Error(), "SECRET") {
				t.Errorf("error echoes a value: %v", err)
			}
		})
	}
}

// Every telemetry variable except the headers one is public; a new one must be classified.
func TestIsPublicEnvCoversTelemetryEnv(t *testing.T) {
	for _, v := range TelemetryEnv(Telemetry{Endpoint: "https://d", IngestToken: "dwp_x"}) {
		if got, want := isPublicEnv(v.Name), v.Name != EnvOTLPHeaders; got != want {
			t.Errorf("isPublicEnv(%s) = %v, want %v", v.Name, got, want)
		}
	}
}

func TestMaskEnvSecretsRawKeepsEveryOtherByte(t *testing.T) {
	in := "{\"model\":\"opus\",\n\t\"env\": {\"API_KEY\" :  \"s3cret\", \"OTEL_LOGS_EXPORTER\":\"otlp\", \"N\": 3, \"O\": {\"k\": \"s3cret\"}},\n" +
		"\t\"a\": {\"env\": {\"KEEP\": \"v\"}}}"
	want := "{\"model\":\"opus\",\n\t\"env\": {\"API_KEY\" :  \"***\", \"OTEL_LOGS_EXPORTER\":\"otlp\", \"N\": \"***\", \"O\": \"***\"},\n" +
		"\t\"a\": {\"env\": {\"KEEP\": \"v\"}}}"
	got, err := MaskEnvSecretsRaw([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Fatalf("masked (-want +got):\n%s", diff)
	}
}

func TestMaskEnvSecretsRawRefusesLikeMaskEnvSecrets(t *testing.T) {
	if got, err := MaskEnvSecretsRaw(nil); got != nil || err != nil {
		t.Fatalf("MaskEnvSecretsRaw(nil) = %q, %v; want nil, nil", got, err)
	}
	for _, in := range []string{`{"env":"SECRET-VALUE"}`, `{"env":{"A":"SECRET-VALUE"`, `{"env":{"A":"SECRET-VALUE"}} x`} {
		_, err := MaskEnvSecretsRaw([]byte(in))
		if !errors.Is(err, ErrInvalidSettings) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: err = %v, want ErrInvalidSettings without the value", in, err)
		}
	}
}

func TestMaskTopLevelRawMasksOnlyNamedTopLevelKeys(t *testing.T) {
	in := "{\"apiKeyHelper\" :  \"get-key s3cret\",\n\t\"env\": {\"apiKeyHelper\": \"keep\"},\n" +
		"\t\"otelHeadersHelper\": {\"nested\": [1, \"s3cret\"]}, \"model\": \"opus\"}"
	want := "{\"apiKeyHelper\" :  \"***\",\n\t\"env\": {\"apiKeyHelper\": \"keep\"},\n" +
		"\t\"otelHeadersHelper\": \"***\", \"model\": \"opus\"}"
	got, err := MaskTopLevelRaw([]byte(in), "apiKeyHelper", "otelHeadersHelper", "absent")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Fatalf("masked (-want +got):\n%s", diff)
	}
}

func TestMaskTopLevelRawRefusesLikeMaskEnvSecretsRaw(t *testing.T) {
	if got, err := MaskTopLevelRaw(nil, "a"); got != nil || err != nil {
		t.Fatalf("MaskTopLevelRaw(nil) = %q, %v; want nil, nil", got, err)
	}
	for _, in := range []string{`{"a":"SECRET-VALUE",}`, `{"a":"SECRET-VALUE"} x`, `["SECRET-VALUE"]`} {
		_, err := MaskTopLevelRaw([]byte(in), "a")
		if !errors.Is(err, ErrInvalidSettings) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: err = %v, want ErrInvalidSettings without the value", in, err)
		}
	}
}

func TestMaskNestedCommandsRawMasksStatusLineAndHookCommands(t *testing.T) {
	in := "{\n" +
		"  \"hooks\": {\n" +
		"    \"PreToolUse\": [\n" +
		"      {\"matcher\": \"Bash\", \"hooks\": [\n" +
		"        {\"type\": \"command\", \"command\" :  \"check --token s3cret-one\", \"timeout\": 5},\n" +
		"        {\"type\": \"command\", \"command\": \"audit s3cret-two\"}\n" +
		"      ]},\n" +
		"      {\"hooks\": [{\"type\": \"command\", \"command\": \"lint s3cret-three\"}]}\n" +
		"    ],\n" +
		"    \"Stop\": [{\"hooks\": [{\"command\": \"notify s3cret-four\"}]}]\n" +
		"  },\n" +
		"  \"statusLine\": {\"type\": \"command\", \"command\": \"line s3cret-five\", \"padding\": 0},\n" +
		"  \"model\": \"opus\"\n" +
		"}\n"
	want := "{\n" +
		"  \"hooks\": {\n" +
		"    \"PreToolUse\": [\n" +
		"      {\"matcher\": \"Bash\", \"hooks\": [\n" +
		"        {\"type\": \"command\", \"command\" :  \"***\", \"timeout\": 5},\n" +
		"        {\"type\": \"command\", \"command\": \"***\"}\n" +
		"      ]},\n" +
		"      {\"hooks\": [{\"type\": \"command\", \"command\": \"***\"}]}\n" +
		"    ],\n" +
		"    \"Stop\": [{\"hooks\": [{\"command\": \"***\"}]}]\n" +
		"  },\n" +
		"  \"statusLine\": {\"type\": \"command\", \"command\": \"***\", \"padding\": 0},\n" +
		"  \"model\": \"opus\"\n" +
		"}\n"
	got, err := MaskNestedCommandsRaw([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Fatalf("masked (-want +got):\n%s", diff)
	}
}

// Only statusLine.command and hooks.<Event>[].hooks[].command are covered; other shapes stay as is.
func TestMaskNestedCommandsRawLeavesOtherShapes(t *testing.T) {
	for _, in := range []string{
		`{"command":"top s3cret","other":{"command":"nested s3cret"}}`,
		`{"statusLine":"plain s3cret","hooks":"plain s3cret"}`,
		`{"statusLine":["command","s3cret"],"hooks":["s3cret"]}`,
		`{"statusLine":{"padding":0,"text":{"command":"deeper s3cret"}}}`,
		`{"hooks":{"PreToolUse":{"hooks":[{"command":"not-in-array s3cret"}]},"Stop":["s3cret"]}}`,
		`{"hooks":{"Stop":[{"matcher":"s3cret","command":"group-level s3cret","hooks":"s3cret"}]}}`,
		`{"hooks":{"Stop":[{"hooks":["s3cret",{"type":"command"},{"cmd":"s3cret"}]}]}}`,
		`{"env":{"statusLine":{"command":"in env s3cret"}}}`,
	} {
		got, err := MaskNestedCommandsRaw([]byte(in))
		if err != nil || string(got) != in {
			t.Errorf("%s -> %s, %v; want it unchanged", in, got, err)
		}
	}
}

func TestMaskNestedCommandsRawMasksAnyValueType(t *testing.T) {
	got, err := MaskNestedCommandsRaw([]byte(`{"statusLine":{"command":["a","s3cret"]},"hooks":{"E":[{"hooks":[{"command":{"x":1}}]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"statusLine":{"command":"***"},"hooks":{"E":[{"hooks":[{"command":"***"}]}]}}`; string(got) != want {
		t.Fatalf("masked %s, want %s", got, want)
	}
}

func TestMaskNestedCommandsRawRefusesLikeMaskTopLevelRaw(t *testing.T) {
	if got, err := MaskNestedCommandsRaw(nil); got != nil || err != nil {
		t.Fatalf("MaskNestedCommandsRaw(nil) = %q, %v; want nil, nil", got, err)
	}
	for _, in := range []string{`{"statusLine":{"command":"SECRET-VALUE"},}`, `{"a":"SECRET-VALUE"} x`, `["SECRET-VALUE"]`} {
		_, err := MaskNestedCommandsRaw([]byte(in))
		if !errors.Is(err, ErrInvalidSettings) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: err = %v, want ErrInvalidSettings without the value", in, err)
		}
	}
}
