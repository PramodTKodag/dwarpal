package export

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var (
	testEnv = []EnvVar{{"OTEL_LOGS_EXPORTER", "otlp"}, {"OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318"}}
	testTop = []EnvVar{{"otelHeadersHelper", "'/bin/dwarpal' client token"}}
)

func TestSetStringKeysNewFile(t *testing.T) {
	out, changes, err := SetStringKeys(nil, testEnv, testTop)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"env\": {\n    \"OTEL_LOGS_EXPORTER\": \"otlp\",\n    \"OTEL_EXPORTER_OTLP_ENDPOINT\": \"http://127.0.0.1:4318\"\n  },\n  \"otelHeadersHelper\": \"'/bin/dwarpal' client token\"\n}\n"
	if diff := cmp.Diff(want, string(out)); diff != "" {
		t.Fatalf("output (-want +got):\n%s", diff)
	}
	wantChanges := []KeyChange{{"env.OTEL_LOGS_EXPORTER", false}, {"env.OTEL_EXPORTER_OTLP_ENDPOINT", false}, {"otelHeadersHelper", false}}
	if diff := cmp.Diff(wantChanges, changes); diff != "" {
		t.Fatalf("changes (-want +got):\n%s", diff)
	}
}

func TestSetStringKeysKeepsOtherKeysAndOrder(t *testing.T) {
	in := `{"model":"opus","env":{"API_KEY":"s3cret","OTEL_EXPORTER_OTLP_ENDPOINT":"http://old:1"},"hooks":{"x":[1,2]}}`
	out, changes, err := SetStringKeys([]byte(in), testEnv, testTop)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{`"model": "opus"`, `"API_KEY": "s3cret"`, `"hooks"`} {
		if !strings.Contains(got, want) {
			t.Errorf("lost %s:\n%s", want, got)
		}
	}
	if strings.Index(got, `"model"`) > strings.Index(got, `"env"`) || strings.Index(got, `"env"`) > strings.Index(got, `"hooks"`) {
		t.Errorf("key order changed:\n%s", got)
	}
	if !cmp.Equal(changes[1], KeyChange{"env.OTEL_EXPORTER_OTLP_ENDPOINT", true}) {
		t.Errorf("conflicting endpoint not reported as replaced: %+v", changes)
	}
}

func TestSetStringKeysIsIdempotent(t *testing.T) {
	first, _, err := SetStringKeys([]byte(`{"a":1}`), testEnv, testTop)
	if err != nil {
		t.Fatal(err)
	}
	second, changes, err := SetStringKeys(first, testEnv, testTop)
	if err != nil || len(changes) != 0 || string(second) != string(first) {
		t.Fatalf("second run: changes %+v, err %v, bytes equal %v", changes, err, string(second) == string(first))
	}
}

func TestSetStringKeysNoChangeKeepsBytes(t *testing.T) {
	in := []byte(`{"env":{"OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:4318"},"otelHeadersHelper":"'/bin/dwarpal' client token"}`)
	out, changes, err := SetStringKeys(in, testEnv, testTop)
	if err != nil || len(changes) != 0 || string(out) != string(in) {
		t.Fatalf("no-op rewrote the file: %q, %+v, %v", out, changes, err)
	}
}

func TestSetStringKeysRefusesInvalidSettings(t *testing.T) {
	for _, in := range []string{`{"a":1,}`, `[]`, `{"env":[]}`, `{"a":"s3cret"`, "\ufeff{}"} {
		_, _, err := SetStringKeys([]byte(in), testEnv, testTop)
		if !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("%q: err = %v, want ErrInvalidSettings", in, err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error leaks file content: %v", err)
		}
	}
}

func TestEnvOverrides(t *testing.T) {
	in := []byte(`{"env":{"OTEL_EXPORTER_OTLP_HEADERS":"s3cret","otel_exporter_otlp_logs_endpoint":"x",` +
		`"OTEL_EXPORTER_OTLP_LOGS_HEADERS":"s3cret"},"a":{"env":{"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":"grpc"}}}`)
	got, err := EnvOverrides(in, EnvOTLPHeaders)
	if err != nil {
		t.Fatal(err)
	}
	// Exact keys only (a lowercase name is another variable) and only the top-level env.
	want := []string{"OTEL_EXPORTER_OTLP_LOGS_HEADERS", EnvOTLPHeaders}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("overrides (-want +got):\n%s", diff)
	}
	if got, err := EnvOverrides(nil); err != nil || len(got) != 0 {
		t.Fatalf("EnvOverrides(nil) = %v, %v", got, err)
	}
	if _, err := EnvOverrides([]byte(`{"env":"s3cret"}`)); !errors.Is(err, ErrInvalidSettings) || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("env not an object: %v", err)
	}
}
