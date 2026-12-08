package ingest

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/PramodTKodag/dwarpal/internal/redact"
)

var fixturePath = filepath.Join("..", "..", "testdata", "traces", "claude_code_tool_events.json")

func readFixture(t testing.TB) []byte {
	t.Helper()
	b, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func protoPayload(t testing.TB) []byte {
	t.Helper()
	data := &logspb.LogsData{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
			str("user.email", "resource@acme.example"),
			str("session.id", "resource-session"),
		}},
		ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{
			TimeUnixNano: 1796202000000000000,
			Attributes: []*commonpb.KeyValue{
				str("event.name", "tool_decision"),
				str("session.id", "record-session"),
				str("tool_use_id", "toolu_p"),
				{Key: "attempt", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 2}}},
				{Key: "ratio", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 0.5}}},
				{Key: "blob", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte("x")}}},
			},
		}}}},
	}}}
	b, err := proto.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gzipped(t testing.TB, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeProtobufMergesResourceUnderRecord(t *testing.T) {
	events, err := Decode("application/x-protobuf", "", bytes.NewReader(protoPayload(t)))
	if err != nil {
		t.Fatal(err)
	}
	want := []redact.Event{{
		Time: time.Unix(0, 1796202000000000000).UTC(),
		Attributes: map[string]string{
			"user.email":  "resource@acme.example",
			"session.id":  "record-session",
			"event.name":  "tool_decision",
			"tool_use_id": "toolu_p",
			"attempt":     "2",
			"ratio":       "0.5",
		},
	}}
	if diff := cmp.Diff(want, events); diff != "" {
		t.Fatalf("Decode mismatch (-want +got):\n%s", diff)
	}
}

func TestDecodeJSONFixture(t *testing.T) {
	events, err := Decode("application/json; charset=utf-8", "", bytes.NewReader(readFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 {
		t.Fatalf("got %d events, want 5", len(events))
	}
	last := events[4]
	if last.Attributes["event.name"] != "claude_code.tool_decision" {
		t.Errorf("eventName field not mapped: %q", last.Attributes["event.name"])
	}
	if want := time.Unix(0, 1796202007000000000).UTC(); !last.Time.Equal(want) {
		t.Errorf("observed time fallback = %v, want %v", last.Time, want)
	}
	if got := events[1].Attributes["success"]; got != "true" {
		t.Errorf("bool attribute = %q, want true", got)
	}
	if got := events[0].Attributes["vcs.repository.url.full"]; got != "git@github.com:acme/frontend.git" {
		t.Errorf("resource attribute = %q", got)
	}
}

func TestDecodeGzip(t *testing.T) {
	events, err := Decode("application/x-protobuf", "gzip", bytes.NewReader(gzipped(t, protoPayload(t))))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
}

func TestDecodeErrors(t *testing.T) {
	huge := bytes.Repeat([]byte{' '}, MaxBodyBytes+1)
	tests := []struct {
		name        string
		contentType string
		encoding    string
		body        []byte
		want        error
	}{
		{"text plain", "text/plain", "", []byte("{}"), ErrUnsupportedMediaType},
		{"missing content type", "", "", []byte("{}"), ErrUnsupportedMediaType},
		{"brotli", "application/json", "br", []byte("{}"), ErrUnsupportedMediaType},
		{"bad json", "application/json", "", []byte(`{"resourceLogs":`), ErrMalformed},
		{"bad protobuf", "application/x-protobuf", "", []byte{0xff, 0xff, 0xff}, ErrMalformed},
		{"bad gzip", "application/json", "gzip", []byte("not gzip"), ErrMalformed},
		{"raw too large", "application/json", "", huge, ErrTooLarge},
		{"gzip bomb", "application/json", "gzip", gzipped(t, huge), ErrTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(tt.contentType, tt.encoding, bytes.NewReader(tt.body))
			if !errors.Is(err, tt.want) {
				t.Fatalf("Decode err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDecodeErrorsNeverEchoPayload(t *testing.T) {
	const canary = "CANARY_PAYLOAD_9d2c"
	_, err := Decode("application/json", "", strings.NewReader(`{"resourceLogs": "`+canary+`"}`))
	if err == nil || strings.Contains(err.Error(), canary) {
		t.Fatalf("Decode err = %v, must be non-nil and not contain payload", err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add("application/json", readFixture(f))
	f.Add("application/x-protobuf", protoPayload(f))
	f.Add("application/json", []byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{}]}]}]}`))
	f.Fuzz(func(t *testing.T, contentType string, body []byte) {
		events, err := Decode(contentType, "", bytes.NewReader(body))
		if err != nil {
			if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupportedMediaType) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error class: %v", err)
			}
			return
		}
		for _, ev := range events {
			if ev.Attributes == nil {
				t.Fatal("event with nil attributes")
			}
		}
	})
}
