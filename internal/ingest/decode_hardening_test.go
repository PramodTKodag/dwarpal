package ingest

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

// The limits below are written as literals on purpose: the tests pin the numbers operators see.
const (
	limitLogRecords     = 10_000
	limitAttributes     = 256
	limitAttributeValue = 64 << 10
)

func decodeJSON(t *testing.T, body string) (int, error) {
	t.Helper()
	events, err := Decode("application/json", "", strings.NewReader(body))
	return len(events), err
}

func singleRecordJSON(record string) string {
	return `{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + record + `]}]}]}`
}

func protoRecord(attrs []*commonpb.KeyValue, resourceAttrs []*commonpb.KeyValue, nanos, observed uint64) []byte {
	data := &logspb.LogsData{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: &resourcepb.Resource{Attributes: resourceAttrs},
		ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{
			TimeUnixNano: nanos, ObservedTimeUnixNano: observed, Attributes: attrs,
		}}}},
	}}}
	b, err := proto.Marshal(data)
	if err != nil {
		panic(err)
	}
	return b
}

func TestDecodeRejectsUnsupportedContentEncoding(t *testing.T) {
	for _, enc := range []string{"deflate", "zstd", "br", "compress", "x-gzip", "gzip, gzip", "gzip,identity", "unknown"} {
		t.Run(enc, func(t *testing.T) {
			_, err := Decode("application/json", enc, strings.NewReader(`{}`))
			if !errors.Is(err, ErrUnsupportedMediaType) {
				t.Fatalf("encoding %q: err = %v, want ErrUnsupportedMediaType", enc, err)
			}
		})
	}
}

func TestDecodeAcceptsEncodingAndMediaTypeVariants(t *testing.T) {
	gz := gzipped(t, []byte(`{}`))
	tests := []struct {
		name, contentType, encoding string
		body                        []byte
	}{
		{"upper-case json", "Application/JSON", "", []byte(`{}`)},
		{"protobuf with charset", "application/x-protobuf; charset=utf-8", "", nil},
		{"identity", "application/json", "identity", []byte(`{}`)},
		{"upper-case gzip", "application/json", " GZIP ", gz},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Decode(tt.contentType, tt.encoding, bytes.NewReader(tt.body)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDecodeGzipBombIsCappedWhileDecompressing(t *testing.T) {
	var zeros bytes.Buffer
	zeros.Grow(64 << 20)
	zeros.Write(make([]byte, 64<<20))
	_, err := Decode("application/x-protobuf", "gzip", bytes.NewReader(gzipped(t, zeros.Bytes())))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestDecodeGzipEdgeCases(t *testing.T) {
	valid := gzipped(t, protoPayload(t))
	tests := []struct {
		name string
		body []byte
		want error
	}{
		{"truncated stream", valid[:len(valid)-6], ErrMalformed},
		{"trailing garbage", append(append([]byte(nil), valid...), "garbage"...), ErrMalformed},
		{"empty body", nil, ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode("application/x-protobuf", "gzip", bytes.NewReader(tt.body))
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDecodeBodyAtLimitIsAccepted(t *testing.T) {
	body := `{"resourceLogs":[]}` + strings.Repeat(" ", MaxBodyBytes-len(`{"resourceLogs":[]}`))
	if n, err := decodeJSON(t, body); err != nil || n != 0 {
		t.Fatalf("n=%d err=%v, want 0 events and no error", n, err)
	}
}

func TestDecodeTruncatedProtobufNeverPanics(t *testing.T) {
	full := protoPayload(t)
	for i := range len(full) {
		_, err := Decode("application/x-protobuf", "", bytes.NewReader(full[:i]))
		if err != nil && !errors.Is(err, ErrMalformed) {
			t.Fatalf("prefix %d: err = %v, want nil or ErrMalformed", i, err)
		}
	}
}

func TestDecodeTruncatedJSONIsMalformed(t *testing.T) {
	full := readFixture(t)
	for _, cut := range []int{1, 10, len(full) / 2, len(full) - 2} {
		_, err := Decode("application/json", "", bytes.NewReader(full[:cut]))
		if !errors.Is(err, ErrMalformed) {
			t.Fatalf("cut %d: err = %v, want ErrMalformed", cut, err)
		}
	}
}

func TestDecodeInvalidUTF8IsMalformed(t *testing.T) {
	// The marshaler refuses invalid UTF-8, so patch the byte in after encoding.
	body := protoRecord([]*commonpb.KeyValue{str("k", "bad?value")}, nil, 1, 0)
	body = bytes.Replace(body, []byte("bad?value"), []byte("bad\xffvalue"), 1)
	_, err := Decode("application/x-protobuf", "", bytes.NewReader(body))
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

func TestDecodeDeeplyNestedJSONIsBoundedNotFatal(t *testing.T) {
	const depth = 20_000 // above the 10,000 nesting limit of the protobuf JSON decoder
	nestedValue := strings.Repeat(`{"arrayValue":{"values":[`, depth) + `{}` + strings.Repeat(`]}}`, depth)
	deepAttr := singleRecordJSON(`{"attributes":[{"key":"k","value":` + nestedValue + `}]}`)
	if _, err := decodeJSON(t, deepAttr); !errors.Is(err, ErrMalformed) {
		t.Fatalf("deep value: err = %v, want ErrMalformed", err)
	}

	unknown := `{"unknownField":` + strings.Repeat("[", 3<<20) + `}`
	if _, err := decodeJSON(t, unknown); !errors.Is(err, ErrMalformed) {
		t.Fatalf("deep unknown field: err = %v, want ErrMalformed", err)
	}
}

func TestDecodeDeeplyNestedProtobufIsBoundedNotFatal(t *testing.T) {
	nested := nestedArrayAnyValue(300_000)
	field := func(tag byte, content []byte) []byte {
		return append(append([]byte{tag}, protoLen(len(content))...), content...)
	}
	kv := append(field(0x0a, []byte("k")), field(0x12, nested)...) // KeyValue{key, value}
	record := field(0x32, kv)                                      // LogRecord.attributes
	scope := field(0x12, record)                                   // ScopeLogs.log_records
	resource := field(0x12, scope)                                 // ResourceLogs.scope_logs
	top := field(0x0a, resource)                                   // LogsData.resource_logs
	if len(top) > MaxBodyBytes {
		t.Fatalf("test body %d exceeds MaxBodyBytes", len(top))
	}
	_, err := Decode("application/x-protobuf", "", bytes.NewReader(top))
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// nestedArrayAnyValue encodes AnyValue{array{AnyValue{array{...}}}} depth levels deep, writing
// lengths top-down from precomputed sizes so the cost stays linear.
func nestedArrayAnyValue(depth int) []byte {
	sizes := make([]int, depth+1) // sizes[k] is the encoded length of the AnyValue at level k
	for k := depth - 1; k >= 0; k-- {
		arrayLen := 1 + len(protoLen(sizes[k+1])) + sizes[k+1]
		sizes[k] = 1 + len(protoLen(arrayLen)) + arrayLen
	}
	out := make([]byte, 0, sizes[0])
	for k := range depth {
		arrayLen := 1 + len(protoLen(sizes[k+1])) + sizes[k+1]
		out = append(out, 0x2a)
		out = append(out, protoLen(arrayLen)...)
		out = append(out, 0x0a)
		out = append(out, protoLen(sizes[k+1])...)
	}
	return out
}

func protoLen(n int) []byte {
	var out []byte
	for n >= 0x80 {
		out = append(out, byte(n)|0x80)
		n >>= 7
	}
	return append(out, byte(n))
}

func TestDecodeJSONValueTypes(t *testing.T) {
	record := `{"timeUnixNano":1796202000000000000,"attributes":[
		{"key":"s","value":{"stringValue":"text"}},
		{"key":"i_str","value":{"intValue":"1834"}},
		{"key":"i_num","value":{"intValue":1834}},
		{"key":"i_min","value":{"intValue":"-9223372036854775808"}},
		{"key":"b","value":{"boolValue":false}},
		{"key":"d","value":{"doubleValue":0.5}},
		{"key":"d_nan","value":{"doubleValue":"NaN"}},
		{"key":"arr","value":{"arrayValue":{"values":[{"stringValue":"x"}]}}},
		{"key":"map","value":{"kvlistValue":{"values":[{"key":"a","value":{"stringValue":"x"}}]}}},
		{"key":"bytes","value":{"bytesValue":"AAEC"}},
		{"key":"empty","value":{}},
		{"key":"novalue"},
		{"key":"","value":{"stringValue":"emptykey"}}
	]}`
	events, err := Decode("application/json", "", strings.NewReader(singleRecordJSON(record)))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events", len(events))
	}
	got := events[0].Attributes
	want := map[string]string{"s": "text", "i_str": "1834", "i_num": "1834", "i_min": "-9223372036854775808",
		"b": "false", "d": "0.5", "d_nan": "NaN"}
	if len(got) != len(want) {
		t.Fatalf("attributes = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("attribute %q = %q, want %q", k, got[k], v)
		}
	}
}

func TestDecodeJSONToleratesOTLPFieldVariants(t *testing.T) {
	record := `{"timeUnixNano":"1796202000000000000","severityNumber":"SEVERITY_NUMBER_FUTURE_VALUE","severityText":"INFO",
		"traceId":"0123456789abcdef0123456789abcdef","spanId":"0123456789abcdef","flags":1,"unknownField":{"a":[1,2,{"b":null}]},
		"body":{"stringValue":"ignored"},"droppedAttributesCount":3,
		"attributes":[{"key":"k","value":{"stringValue":"v"},"unknownKeyField":true}]}`
	body := `{"futureTopLevel":1,"resourceLogs":[{"schemaUrl":"x","unknown":1,"scopeLogs":[{"scope":{"name":"n","version":"1","unknown":2},"logRecords":[` + record + `]}]}]}`
	n, err := decodeJSON(t, body)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v, want 1 event", n, err)
	}
}

func TestDecodeProtobufToleratesUnknownFields(t *testing.T) {
	body := append(protoPayload(t), 0x98, 0x06, 0x01) // field 99, varint 1
	events, err := Decode("application/x-protobuf", "", bytes.NewReader(body))
	if err != nil || len(events) != 1 {
		t.Fatalf("events=%d err=%v, want 1 event", len(events), err)
	}
}

func TestDecodeMissingStructure(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{"empty object", `{}`, 0},
		{"empty resource logs", `{"resourceLogs":[]}`, 0},
		{"no resource", `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{}]}]}]}`, 1},
		{"no scope logs", `{"resourceLogs":[{"resource":{}}]}`, 0},
		{"no log records", `{"resourceLogs":[{"scopeLogs":[{"scope":{}}]}]}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, err := decodeJSON(t, tt.body)
			if err != nil {
				t.Fatal(err)
			}
			if n != tt.want {
				t.Fatalf("got %d events, want %d", n, tt.want)
			}
		})
	}
	if events, err := Decode("application/x-protobuf", "", bytes.NewReader(nil)); err != nil || len(events) != 0 {
		t.Fatalf("empty protobuf: events=%d err=%v, want none", len(events), err)
	}
}

func TestDecodeEventNameFallbackOnEmptyAttribute(t *testing.T) {
	record := `{"eventName":"claude_code.tool_result","attributes":[{"key":"event.name","value":{"stringValue":""}}]}`
	events, err := Decode("application/json", "", strings.NewReader(singleRecordJSON(record)))
	if err != nil || len(events) != 1 {
		t.Fatalf("events=%d err=%v", len(events), err)
	}
	if got := events[0].Attributes["event.name"]; got != "claude_code.tool_result" {
		t.Fatalf("event.name = %q, want the eventName field", got)
	}
}

func TestDecodeTimes(t *testing.T) {
	const valid = 1796202000000000000
	tests := []struct {
		name          string
		nanos, observ uint64
		want          time.Time
	}{
		{"record time wins", valid, valid + 5, time.Unix(0, valid).UTC()},
		{"observed time fallback", 0, valid + 5, time.Unix(0, valid+5).UTC()},
		{"both zero", 0, 0, time.Time{}},
		{"record time past 2262", math.MaxInt64 + 1, 0, time.Time{}},
		{"record time max uint64", math.MaxUint64, 0, time.Time{}},
		{"observed time past 2262", 0, math.MaxUint64, time.Time{}},
		{"bad record time falls back to observed", math.MaxUint64, valid, time.Unix(0, valid).UTC()},
		{"latest storable time", math.MaxInt64, 0, time.Unix(0, math.MaxInt64).UTC()},
		{"one nanosecond", 1, 0, time.Unix(0, 1).UTC()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := protoRecord(nil, nil, tt.nanos, tt.observ)
			events, err := Decode("application/x-protobuf", "", bytes.NewReader(body))
			if err != nil || len(events) != 1 {
				t.Fatalf("events=%d err=%v", len(events), err)
			}
			if !events[0].Time.Equal(tt.want) {
				t.Fatalf("time = %v, want %v", events[0].Time, tt.want)
			}
		})
	}
}

func manyAttributes(n int, valueLen int) []*commonpb.KeyValue {
	kvs := make([]*commonpb.KeyValue, n)
	value := strings.Repeat("v", valueLen)
	for i := range kvs {
		kvs[i] = str(fmt.Sprintf("attr.%d", i), value)
	}
	return kvs
}

func TestDecodeLimitsRecordCount(t *testing.T) {
	records := strings.TrimSuffix(strings.Repeat("{},", limitLogRecords), ",")
	if n, err := decodeJSON(t, singleRecordJSON(records)); err != nil || n != limitLogRecords {
		t.Fatalf("at limit: n=%d err=%v", n, err)
	}
	if _, err := decodeJSON(t, singleRecordJSON(records+",{}")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over limit: err = %v, want ErrTooLarge", err)
	}
}

func TestDecodeLimitsAttributeCount(t *testing.T) {
	ok := protoRecord(manyAttributes(limitAttributes, 1), manyAttributes(limitAttributes, 1), 1, 0)
	events, err := Decode("application/x-protobuf", "", bytes.NewReader(ok))
	if err != nil || len(events) != 1 {
		t.Fatalf("at limit: events=%d err=%v", len(events), err)
	}
	tooManyRecord := protoRecord(manyAttributes(limitAttributes+1, 1), nil, 1, 0)
	if _, err := Decode("application/x-protobuf", "", bytes.NewReader(tooManyRecord)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("record attributes over limit: err = %v, want ErrTooLarge", err)
	}
	tooManyResource := protoRecord(nil, manyAttributes(limitAttributes+1, 1), 1, 0)
	if _, err := Decode("application/x-protobuf", "", bytes.NewReader(tooManyResource)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("resource attributes over limit: err = %v, want ErrTooLarge", err)
	}
}

func TestDecodeDropsOversizedAttributeValues(t *testing.T) {
	body := protoRecord([]*commonpb.KeyValue{
		str("kept", strings.Repeat("a", limitAttributeValue)),
		str("dropped", strings.Repeat("a", limitAttributeValue+1)),
		str("small", "ok"),
	}, nil, 1, 0)
	events, err := Decode("application/x-protobuf", "", bytes.NewReader(body))
	if err != nil || len(events) != 1 {
		t.Fatalf("events=%d err=%v", len(events), err)
	}
	attrs := events[0].Attributes
	if _, ok := attrs["kept"]; !ok {
		t.Error("value at the limit was dropped")
	}
	if _, ok := attrs["dropped"]; ok {
		t.Error("value over the limit was kept")
	}
	if attrs["small"] != "ok" {
		t.Error("small value lost")
	}
}

func TestDecodeBoundsResourceAttributeAmplification(t *testing.T) {
	// 100 resource attributes of 30 KiB are about 3 MiB: under the body cap, but copied into
	// every record they would multiply. Merged size across the request must stay bounded.
	resource := manyAttributes(100, 30<<10)
	data := &logspb.LogsData{ResourceLogs: []*logspb.ResourceLogs{{
		Resource:  &resourcepb.Resource{Attributes: resource},
		ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{}, {}, {}, {}, {}}}},
	}}}
	body, err := proto.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > MaxBodyBytes {
		t.Fatalf("test body %d exceeds MaxBodyBytes", len(body))
	}
	if _, err := Decode("application/x-protobuf", "", bytes.NewReader(body)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestDecodeErrorsNeverEchoRequestContent(t *testing.T) {
	const canary = "CANARY_9d2c"
	tests := []struct {
		name                         string
		contentType, encoding, input string
	}{
		{"content type", "application/" + canary, "", `{}`},
		{"content encoding", "application/json", canary, `{}`},
		{"json value", "application/json", "", `{"resourceLogs":"` + canary + `"}`},
		{"json key", "application/json", "", `{"` + canary + `":}`},
		{"json int", "application/json", "", singleRecordJSON(`{"attributes":[{"key":"k","value":{"intValue":"` + canary + `"}}]}`)},
		{"protobuf", "application/x-protobuf", "", canary},
		{"gzip", "application/json", "gzip", canary},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(tt.contentType, tt.encoding, strings.NewReader(tt.input))
			if err == nil {
				t.Fatal("want an error")
			}
			if strings.Contains(strings.ToLower(err.Error()), strings.ToLower(canary)) {
				t.Fatalf("error echoes request content: %v", err)
			}
		})
	}
}
