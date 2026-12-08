// Package ingest receives Claude Code OTLP/HTTP log exports, authenticates them and stores
// redacted tool calls.
package ingest

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"mime"
	"strconv"
	"strings"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/PramodTKodag/dwarpal/internal/redact"
)

// MaxBodyBytes caps the raw body and the decompressed body.
const MaxBodyBytes = 4 << 20

// Limits on what one request may expand into. Decode runs on untrusted input and each limit
// bounds a different amplification: records multiply allocations, resource attributes are copied
// into every record, and attribute values reach redact.MaskSecrets (about 0.5 to 4 seconds per
// MiB), so one oversized value must not reach it.
const (
	// maxLogRecords is far above any real export batch (OTLP exporters default to 512 records).
	maxLogRecords = 10_000
	// maxAttributesPerSet bounds the attributes of one resource and of one record.
	maxAttributesPerSet = 256
	// maxAttributeValueBytes drops larger values. Claude Code truncates tool_input values at 512
	// characters; full_command is the longest legitimate value.
	maxAttributeValueBytes = 64 << 10
	// maxMergedAttributeBytes bounds the key and value bytes of all events after resource
	// attributes are merged into each record, so a large resource cannot be multiplied by the
	// record count.
	maxMergedAttributeBytes = MaxBodyBytes
)

// Decode errors, mapped to HTTP status codes by the handler.
var (
	ErrUnsupportedMediaType = errors.New("unsupported media type") // 415
	ErrMalformed            = errors.New("malformed otlp payload") // 400
	ErrTooLarge             = errors.New("payload too large")      // 413
)

const (
	mediaProtobuf = "application/x-protobuf"
	mediaJSON     = "application/json"
)

// Decode parses an OTLP ExportLogsServiceRequest (protobuf or JSON per content type, gzip per
// Content-Encoding) into events. It decodes into logspb.LogsData, which the OTLP spec keeps
// wire-compatible with ExportLogsServiceRequest; this avoids the gRPC-bound collector package.
// Errors never include payload bytes.
func Decode(contentType, contentEncoding string, body io.Reader) ([]redact.Event, error) {
	media, err := mediaType(contentType)
	if err != nil {
		return nil, err
	}
	raw, err := readBody(contentEncoding, body)
	if err != nil {
		return nil, err
	}
	var data logspb.LogsData
	if media == mediaProtobuf {
		err = proto.Unmarshal(raw, &data)
	} else {
		err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(raw, &data)
	}
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", media, ErrMalformed)
	}
	return flatten(&data)
}

func mediaType(contentType string) (string, error) {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", fmt.Errorf("content type: %w", ErrUnsupportedMediaType)
	}
	switch media {
	case mediaProtobuf, mediaJSON:
		return media, nil
	default:
		return "", fmt.Errorf("content type: %w", ErrUnsupportedMediaType)
	}
}

func readBody(contentEncoding string, body io.Reader) ([]byte, error) {
	gzipped, err := isGzip(contentEncoding)
	if err != nil {
		return nil, err
	}
	raw, err := readLimited(body)
	if err != nil {
		return nil, err
	}
	if !gzipped {
		return raw, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", ErrMalformed)
	}
	defer func() { _ = zr.Close() }()
	return readLimited(zr)
}

// isGzip accepts only the encodings Decode implements; anything else is rejected, never ignored.
func isGzip(contentEncoding string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(contentEncoding)) {
	case "", "identity":
		return false, nil
	case "gzip":
		return true, nil
	default:
		return false, fmt.Errorf("content encoding: %w", ErrUnsupportedMediaType)
	}
}

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", ErrMalformed)
	}
	if len(b) > MaxBodyBytes {
		return nil, ErrTooLarge
	}
	return b, nil
}

// flatten merges resource attributes under record attributes, one Event per log record.
func flatten(data *logspb.LogsData) ([]redact.Event, error) {
	var events []redact.Event
	budget := maxMergedAttributeBytes
	for _, rl := range data.GetResourceLogs() {
		resource := make(map[string]string)
		resourceBytes, err := addAttributes(resource, rl.GetResource().GetAttributes())
		if err != nil {
			return nil, err
		}
		for _, sl := range rl.GetScopeLogs() {
			for _, rec := range sl.GetLogRecords() {
				if len(events) >= maxLogRecords {
					return nil, fmt.Errorf("log records: %w", ErrTooLarge)
				}
				attrs := make(map[string]string, len(resource)+len(rec.GetAttributes()))
				maps.Copy(attrs, resource)
				recordBytes, err := addAttributes(attrs, rec.GetAttributes())
				if err != nil {
					return nil, err
				}
				if budget -= resourceBytes + recordBytes; budget < 0 {
					return nil, fmt.Errorf("merged attributes: %w", ErrTooLarge)
				}
				if attrs["event.name"] == "" && rec.GetEventName() != "" {
					attrs["event.name"] = rec.GetEventName()
				}
				events = append(events, redact.Event{Time: recordTime(rec), Attributes: attrs})
			}
		}
	}
	return events, nil
}

// addAttributes renders kvs into dst and returns the key and value bytes it added. Values that
// are not scalars, and string values over maxAttributeValueBytes, are dropped.
func addAttributes(dst map[string]string, kvs []*commonpb.KeyValue) (int, error) {
	if len(kvs) > maxAttributesPerSet {
		return 0, fmt.Errorf("attributes: %w", ErrTooLarge)
	}
	size := 0
	for _, kv := range kvs {
		value, ok := anyValueString(kv.GetValue())
		if !ok || kv.GetKey() == "" || len(value) > maxAttributeValueBytes {
			continue
		}
		dst[kv.GetKey()] = value
		size += len(kv.GetKey()) + len(value)
	}
	return size, nil
}

// anyValueString renders scalar values; arrays, maps and bytes are not on the keep-list.
func anyValueString(v *commonpb.AnyValue) (string, bool) {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue, true
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(x.IntValue, 10), true
	case *commonpb.AnyValue_BoolValue:
		return strconv.FormatBool(x.BoolValue), true
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(x.DoubleValue, 'g', -1, 64), true
	default:
		return "", false
	}
}

// recordTime is the record time, else the observed time. A zero or unrepresentable value (past
// the year 2262, which the store refuses) is skipped; with none left the zero time means unknown.
func recordTime(rec *logspb.LogRecord) time.Time {
	for _, nanos := range []uint64{rec.GetTimeUnixNano(), rec.GetObservedTimeUnixNano()} {
		if nanos != 0 && nanos <= math.MaxInt64 {
			return time.Unix(0, int64(nanos)).UTC()
		}
	}
	return time.Time{}
}
