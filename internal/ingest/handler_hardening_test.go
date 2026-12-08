package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/store"
)

var testNow = time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)

// tripwireBody fails the test if anything reads it: unauthenticated or misrouted requests must
// never cause a body read.
type tripwireBody struct {
	t    *testing.T
	read bool
}

func (b *tripwireBody) Read([]byte) (int, error) {
	b.read = true
	b.t.Error("handler read the request body")
	return 0, io.EOF
}

func (f *fixture) impl(t *testing.T) *handler {
	t.Helper()
	h, ok := f.handler.(*handler)
	if !ok {
		t.Fatalf("handler is %T, want *handler", f.handler)
	}
	return h
}

func (f *fixture) freezeClock(t *testing.T) {
	t.Helper()
	f.impl(t).now = func() time.Time { return testNow }
}

// serveUnread sends a request whose body must not be read and returns the response.
func (f *fixture) serveUnread(t *testing.T, method, target string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	body := &tripwireBody{t: t}
	req := httptest.NewRequest(method, target, body)
	for k, vs := range header {
		req.Header[k] = vs
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func assertStatusTextOnly(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	want := http.StatusText(rec.Code) + "\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("body = %q, want only the status text %q", got, want)
	}
}

func TestHandlerRejectsBadAuthorizationWithoutReadingBody(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		name   string
		target string
		auth   []string
	}{
		{"no header", LogsPath, nil},
		{"empty header", LogsPath, []string{""}},
		{"scheme only", LogsPath, []string{"Bearer"}},
		{"scheme and space only", LogsPath, []string{"Bearer "}},
		{"scheme and spaces only", LogsPath, []string{"Bearer    "}},
		{"basic scheme", LogsPath, []string{"Basic " + testToken}},
		{"token scheme", LogsPath, []string{"Token " + testToken}},
		{"no scheme", LogsPath, []string{testToken}},
		{"no space after scheme", LogsPath, []string{"Bearer" + testToken}},
		{"tab separator", LogsPath, []string{"Bearer\t" + testToken}},
		{"wrong token", LogsPath, []string{"Bearer dwp_wrong"}},
		{"token with trailing character", LogsPath, []string{"Bearer " + testToken + "x"}},
		{"token prefix", LogsPath, []string{"Bearer " + testToken[:len(testToken)-1]}},
		{"token with inner space", LogsPath, []string{"Bearer " + testToken[:8] + " " + testToken[8:]}},
		{"token in query only", LogsPath + "?token=" + testToken, nil},
		{"access_token in query only", LogsPath + "?access_token=" + testToken, nil},
		{"two headers, valid first", LogsPath, []string{"Bearer " + testToken, "Bearer dwp_wrong"}},
		{"two headers, valid last", LogsPath, []string{"Bearer dwp_wrong", "Bearer " + testToken}},
		{"valid token and wrong token in query", LogsPath + "?token=dwp_wrong", []string{"Bearer dwp_wrong"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := http.Header{"Content-Type": {"application/json"}}
			if tt.auth != nil {
				header["Authorization"] = tt.auth
			}
			rec := f.serveUnread(t, http.MethodPost, tt.target, header)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			assertStatusTextOnly(t, rec)
		})
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("rejected requests stored %d calls", len(got))
	}
}

func TestHandlerIgnoresTokenInQueryString(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, testToken, "application/json", readFixture(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("control request status = %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, LogsPath+"?token="+testToken+"&access_token="+testToken, bytes.NewReader(readFixture(t)))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token in query string: status = %d, want 401", rec.Code)
	}
}

func TestHandlerAcceptsBearerSchemeInAnyCase(t *testing.T) {
	f := newFixture(t)
	for _, scheme := range []string{"Bearer", "bearer", "BEARER", "bEaReR"} {
		t.Run(scheme, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, LogsPath, bytes.NewReader(readFixture(t)))
			req.Header.Set("Authorization", scheme+" "+testToken)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
		})
	}
}

func TestHandlerFailsClosedWithoutTokenHash(t *testing.T) {
	f := newFixtureWithoutToken(t)
	for _, auth := range []string{"", "Bearer", "Bearer " + testToken, "Bearer dwp_wrong", "Bearer " + string(make([]byte, 32))} {
		header := http.Header{"Content-Type": {"application/json"}}
		if auth != "" {
			header["Authorization"] = []string{auth}
		}
		rec := f.serveUnread(t, http.MethodPost, LogsPath, header)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("Authorization %q without a stored token: status = %d, want 401", auth, rec.Code)
		}
		assertStatusTextOnly(t, rec)
	}
}

func TestHandlerTokenRotationTakesEffectWithoutRestart(t *testing.T) {
	f := newFixture(t)
	const rotated = "dwp_rotated-token-0123456789abcdefghijklmnopq"
	if rec := f.post(t, testToken, "application/json", readFixture(t)); rec.Code != http.StatusOK {
		t.Fatalf("before rotation: status = %d", rec.Code)
	}
	if err := f.store.SetIngestTokenHash(context.Background(), HashToken(rotated)); err != nil {
		t.Fatal(err)
	}
	if rec := f.post(t, testToken, "application/json", readFixture(t)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token after rotation: status = %d, want 401", rec.Code)
	}
	if rec := f.post(t, rotated, "application/json", readFixture(t)); rec.Code != http.StatusOK {
		t.Fatalf("new token after rotation: status = %d, want 200", rec.Code)
	}
}

func TestHandlerRoutesAndMethods(t *testing.T) {
	f := newFixture(t)
	authed := http.Header{"Authorization": {"Bearer " + testToken}, "Content-Type": {"application/json"}}
	t.Run("unknown paths are 404 with status text only", func(t *testing.T) {
		for _, target := range []string{
			"/", "/v1", "/v1/logs/", "/v1/logs/extra", "/V1/LOGS", "/v1/traces", "/v1/metrics",
			"//v1/logs", "/v1/../v1/logs", "/healthz/", "/healthz/x", "/HEALTHZ", "/admin", "/v1/logs%2F",
		} {
			rec := f.serveUnread(t, http.MethodPost, target, authed)
			if rec.Code != http.StatusNotFound {
				t.Errorf("POST %s: status = %d, want 404", target, rec.Code)
				continue
			}
			assertStatusTextOnly(t, rec)
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Errorf("POST %s: unexpected redirect to %q", target, loc)
			}
		}
	})
	t.Run("other methods on the logs path are 405 with Allow", func(t *testing.T) {
		for _, method := range []string{
			http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut,
			http.MethodPatch, http.MethodDelete, http.MethodTrace, "PROPFIND",
		} {
			rec := f.serveUnread(t, method, LogsPath, authed)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s: status = %d, want 405", method, rec.Code)
				continue
			}
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Errorf("%s: Allow = %q, want POST", method, got)
			}
			if method != http.MethodHead {
				assertStatusTextOnly(t, rec)
			}
		}
	})
	t.Run("healthz needs no auth and ignores query strings", func(t *testing.T) {
		rec := f.serveUnread(t, http.MethodGet, HealthPath+"?token=x", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
			t.Fatalf("GET healthz = %d %q", rec.Code, rec.Body.String())
		}
		rec = f.serveUnread(t, http.MethodOptions, HealthPath, nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("OPTIONS healthz = %d, want 405", rec.Code)
		}
		assertStatusTextOnly(t, rec)
	})
}

func TestHandlerRejectsMoreBadPayloads(t *testing.T) {
	f := newFixture(t)
	gz := gzipped(t, readFixture(t))
	tests := []struct {
		name        string
		contentType string
		encoding    string
		body        []byte
		want        int
	}{
		{"unsupported encoding", "application/json", "br", readFixture(t), http.StatusUnsupportedMediaType},
		{"gzip header on plain body", "application/json", "gzip", readFixture(t), http.StatusBadRequest},
		{"gzip body is accepted", "application/json", "gzip", gz, http.StatusOK},
		{"missing content type", "", "", readFixture(t), http.StatusUnsupportedMediaType},
		{"empty JSON body", "application/json", "", nil, http.StatusBadRequest},
		{"empty protobuf body", "application/x-protobuf", "", nil, http.StatusOK},
		{"truncated protobuf", "application/x-protobuf", "", protoPayload(t)[:20], http.StatusBadRequest},
		{"gzip bomb", "application/json", "gzip", gzipped(t, bytes.Repeat([]byte{' '}, MaxBodyBytes+1)), http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, LogsPath, bytes.NewReader(tt.body))
			req.Header.Set("Authorization", "Bearer "+testToken)
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}
			if tt.encoding != "" {
				req.Header.Set("Content-Encoding", tt.encoding)
			}
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
			if tt.want >= 400 {
				assertStatusTextOnly(t, rec)
			}
		})
	}
}

// Carry-forward 5: an oversized body is 413 (exporters do not retry it) and the log says why.
func TestHandlerOversizedBodyIs413AndLogsReason(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, testToken, "application/json", bytes.Repeat([]byte{' '}, MaxBodyBytes+1))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	assertStatusTextOnly(t, rec)
	rec = f.post(t, testToken, "application/json", tooManyRecordsJSON(maxLogRecords+1))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too many records: status = %d, want 413", rec.Code)
	}
	var reasons []string
	for _, line := range logLines(t, f.logs) {
		if line["status"] == float64(http.StatusRequestEntityTooLarge) {
			reason, _ := line["reason"].(string)
			reasons = append(reasons, reason)
		}
	}
	want := []string{"payload too large", "log records: payload too large"}
	if diff := cmp.Diff(want, reasons); diff != "" {
		t.Fatalf("413 log reasons mismatch (-want +got):\n%s", diff)
	}
}

func tooManyRecordsJSON(n int) []byte {
	return []byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + strings.Repeat("{},", n-1) + `{}]}]}]}`)
}

func logLines(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range bytes.SplitSeq(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("log line is not JSON: %v", err)
		}
		out = append(out, m)
	}
	return out
}

// Carry-forward 2: at most maxConcurrentDecodes requests decode and redact at once; the rest get
// 503 with Retry-After. Authentication still comes first and health checks are unaffected.
func TestHandlerReturns503WhenDecodeSlotsAreBusy(t *testing.T) {
	f := newFixture(t)
	h := f.impl(t)
	for range cap(h.decodeSlots) {
		h.decodeSlots <- struct{}{}
	}

	rec := f.post(t, testToken, "application/json", readFixture(t))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("busy: status = %d, Retry-After = %q, want 503 and 5", rec.Code, rec.Header().Get("Retry-After"))
	}
	assertStatusTextOnly(t, rec)

	busyHeader := http.Header{"Authorization": {"Bearer dwp_wrong"}, "Content-Type": {"application/json"}}
	if rec := f.serveUnread(t, http.MethodPost, LogsPath, busyHeader); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated while busy: status = %d, want 401", rec.Code)
	}
	if rec := f.serveUnread(t, http.MethodGet, HealthPath, nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz while busy: status = %d, want 200", rec.Code)
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("busy request stored %d calls", len(got))
	}

	<-h.decodeSlots
	if rec := f.post(t, testToken, "application/json", readFixture(t)); rec.Code != http.StatusOK {
		t.Fatalf("after a slot freed: status = %d, want 200", rec.Code)
	}
	if got := len(h.decodeSlots); got != cap(h.decodeSlots)-1 {
		t.Fatalf("slots held after request = %d, want %d: the request leaked its slot", got, cap(h.decodeSlots)-1)
	}
}

func TestHandlerReleasesDecodeSlotOnEveryOutcome(t *testing.T) {
	f := newFixture(t)
	h := f.impl(t)
	f.post(t, testToken, "application/json", readFixture(t))
	f.post(t, testToken, "application/json", []byte("{"))
	f.post(t, testToken, "text/plain", nil)
	f.post(t, testToken, "application/json", bytes.Repeat([]byte{' '}, MaxBodyBytes+1))
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	f.post(t, testToken, "application/json", readFixture(t))
	if got := len(h.decodeSlots); got != 0 {
		t.Fatalf("%d decode slots still held", got)
	}
}

func TestHandlerConcurrentRequests(t *testing.T) {
	f := newFixture(t)
	body := readFixture(t)
	const clients = 24
	var wg sync.WaitGroup
	codes := make(chan int, clients)
	for range clients {
		wg.Go(func() {
			for {
				rec := f.post(t, testToken, "application/json", body)
				if rec.Code != http.StatusServiceUnavailable {
					codes <- rec.Code
					return
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != http.StatusOK {
			t.Errorf("status = %d, want 200 (503 is retried)", code)
		}
	}
	if got := len(f.calls(t)); got != 3 {
		t.Fatalf("stored %d calls, want 3 (upserts are idempotent)", got)
	}
}

// jsonRecord is one OTLP JSON log record. nanos 0 omits the timestamp.
func jsonRecord(nanos int64, attrs map[string]string) map[string]any {
	list := make([]map[string]any, 0, len(attrs))
	for k, v := range attrs {
		list = append(list, map[string]any{"key": k, "value": map[string]any{"stringValue": v}})
	}
	rec := map[string]any{"attributes": list}
	if nanos != 0 {
		rec["timeUnixNano"] = strconv.FormatInt(nanos, 10)
	}
	return rec
}

func toolResult(id string) map[string]string {
	return map[string]string{
		"event.name": "tool_result", "tool_use_id": id, "tool_name": "Read",
		"decision_type": "accept", "decision_source": "config",
	}
}

func jsonPayload(t *testing.T, records ...map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"resourceLogs": []any{map[string]any{
		"scopeLogs": []any{map[string]any{"logRecords": records}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Carry-forward 3: events the redactor refuses are skipped; the batch still succeeds.
func TestHandlerSkipsEventsTheRedactorRefuses(t *testing.T) {
	f := newFixture(t)
	f.freezeClock(t)
	at := testNow.Add(-time.Minute).UnixNano()
	body := jsonPayload(t,
		jsonRecord(at, map[string]string{"event.name": "user_prompt", "prompt": "do not keep"}),
		jsonRecord(at, map[string]string{"event.name": "api_request", "tool_use_id": "toolu_api"}),
		jsonRecord(at, map[string]string{"event.name": "tool_result", "tool_name": "Read"}),
		jsonRecord(at, toolResult("")),
		jsonRecord(at, toolResult("   ")),
		jsonRecord(at, toolResult("bad id with spaces")),
		jsonRecord(at, toolResult("toolu_keep")),
	)
	rec := f.post(t, testToken, "application/json", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := f.calls(t)
	if len(got) != 1 || got[0].ToolUseID != "toolu_keep" {
		t.Fatalf("stored %+v, want only toolu_keep", got)
	}

	rec = f.post(t, testToken, "application/json", jsonPayload(t,
		jsonRecord(at, map[string]string{"event.name": "user_prompt"}), jsonRecord(at, toolResult(""))))
	if rec.Code != http.StatusOK || rec.Body.String() != "{}" {
		t.Fatalf("all-skipped batch: status = %d body %q, want 200 {}", rec.Code, rec.Body.String())
	}
}

// Carry-forward 4: a far-future event time would never expire under retention, so it is replaced
// with the receive time. Times within the allowed skew and past times are kept.
func TestHandlerClampsFarFutureEventTimes(t *testing.T) {
	f := newFixture(t)
	f.freezeClock(t)
	within := testNow.Add(maxFutureSkew - time.Minute)
	atSkew := testNow.Add(maxFutureSkew)
	past := testNow.Add(-90 * 24 * time.Hour)
	body := jsonPayload(t,
		jsonRecord(testNow.Add(maxFutureSkew+time.Second).UnixNano(), toolResult("toolu_just_over")),
		jsonRecord(testNow.Add(48*time.Hour).UnixNano(), toolResult("toolu_two_days")),
		jsonRecord(time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano(), toolResult("toolu_year_2200")),
		jsonRecord(within.UnixNano(), toolResult("toolu_within")),
		jsonRecord(atSkew.UnixNano(), toolResult("toolu_at_skew")),
		jsonRecord(past.UnixNano(), toolResult("toolu_past")),
		jsonRecord(0, toolResult("toolu_no_time")),
	)
	if rec := f.post(t, testToken, "application/json", body); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	want := map[string]time.Time{
		"toolu_just_over": testNow, "toolu_two_days": testNow, "toolu_year_2200": testNow,
		"toolu_within": within, "toolu_at_skew": atSkew, "toolu_past": past, "toolu_no_time": testNow,
	}
	got := map[string]time.Time{}
	for _, c := range f.calls(t) {
		got[c.ToolUseID] = c.OccurredAt
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("occurred_at mismatch (-want +got):\n%s", diff)
	}
}

// Carry-forward 6: store input errors are the client's fault (400); every other store failure is
// 503 (the contract has no 500).
func TestStoreStatusMapping(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"missing tool use id", fmt.Errorf("upsert calls: call 0: %w", store.ErrMissingToolUseID), http.StatusBadRequest},
		{"time out of range", fmt.Errorf("upsert calls: call 1: %w", store.ErrTimeOutOfRange), http.StatusBadRequest},
		{"busy", fmt.Errorf("upsert calls: %w", store.ErrBusy), http.StatusServiceUnavailable},
		{"closed database", errors.New("sql: database is closed"), http.StatusServiceUnavailable},
		{"joined", errors.Join(errors.New("x"), store.ErrTimeOutOfRange), http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := storeStatus(tt.err); got != tt.want {
				t.Fatalf("storeStatus = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestHandlerStoreFailureCarriesRetryAfter(t *testing.T) {
	f := newFixture(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	rec := f.post(t, testToken, "application/json", readFixture(t))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("status = %d, Retry-After = %q, want 503 and 5", rec.Code, rec.Header().Get("Retry-After"))
	}
	assertStatusTextOnly(t, rec)
}
