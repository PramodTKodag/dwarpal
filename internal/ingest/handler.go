package ingest

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/redact"
	"github.com/PramodTKodag/dwarpal/internal/repopath"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const (
	// LogsPath is the OTLP/HTTP logs endpoint.
	LogsPath = "/v1/logs"
	// HealthPath answers liveness probes without auth; the body never carries details.
	HealthPath = "/healthz"
)

const (
	// maxConcurrentDecodes bounds the requests that decode and redact at once. A 4 MiB body of
	// empty records peaks near 442 MiB of heap and 4 MiB of attribute text costs seconds of CPU in
	// redact.MaskSecrets, so a burst must queue at the exporter (503, Retry-After) and not here.
	// The container sets GOMEMLIMIT as the memory backstop.
	maxConcurrentDecodes = 2
	// retryAfterSeconds tells exporters when to retry a 503.
	retryAfterSeconds = "5"
	// maxFutureSkew is how far past the receive time an event may claim to be. Later times are
	// replaced with the receive time: the store refuses nothing before the year 2262, so a
	// far-future row would never fall under the retention cutoff.
	maxFutureSkew = 24 * time.Hour
)

// HashToken returns sha256 of the token string.
func HashToken(token string) [32]byte {
	return sha256.Sum256([]byte(token))
}

type handler struct {
	store       *store.Store
	redactor    *redact.Redactor
	logger      *slog.Logger
	now         func() time.Time
	decodeSlots chan struct{}
	// allowedHosts holds the lowercased hostnames a request may address.
	allowedHosts map[string]bool
}

// NewHandler serves POST /v1/logs: bearer auth (constant-time against the stored hash), decode,
// redact, repopath.Resolve, store.UpsertCalls. Status: 200/400/401/403/404/405/413/415/421/503.
// It also serves GET and HEAD /healthz without auth: 200 "ok" when the store answers a ping, else 503.
// Every request first passes the Host check (421) and the Origin check (403), which stop browser
// requests and DNS rebinding in every run mode. Authentication runs before the body is read, and
// at most maxConcurrentDecodes requests decode at once.
func NewHandler(cfg config.Config, st *store.Store, r *redact.Redactor, logger *slog.Logger) http.Handler {
	return &handler{
		store: st, redactor: r, logger: logger, now: time.Now,
		decodeSlots:  make(chan struct{}, maxConcurrentDecodes),
		allowedHosts: allowedHosts(cfg),
	}
}

// ServeHTTP checks Host and Origin, then routes on the exact path; the query string is never consulted.
func (h *handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if !h.allowedHosts[hostname(req.Host)] {
		h.logger.Warn("request refused: host not allowed", slog.Int("status", http.StatusMisdirectedRequest))
		writeStatus(w, http.StatusMisdirectedRequest)
		return
	}
	if _, browser := req.Header["Origin"]; browser {
		h.logger.Warn("request refused: browser origin", slog.Int("status", http.StatusForbidden))
		writeStatus(w, http.StatusForbidden)
		return
	}
	switch req.URL.Path {
	case LogsPath:
		h.ingest(w, req)
	case HealthPath:
		h.health(w, req)
	default:
		writeStatus(w, http.StatusNotFound)
	}
}

// allowedHosts is the Host allowlist: the loopback names always, and with TLS the host of
// public_url. Only the hostname counts: DNS rebinding needs an attacker-chosen name, so the
// port adds nothing, and ignoring it keeps published container ports working.
func allowedHosts(cfg config.Config) map[string]bool {
	hosts := map[string]bool{"127.0.0.1": true, "localhost": true, "::1": true}
	if tlsRequested(cfg) && cfg.PublicURL != "" {
		if u, err := url.Parse(cfg.PublicURL); err == nil && u.Hostname() != "" {
			hosts[strings.ToLower(u.Hostname())] = true
		}
	}
	return hosts
}

// hostname returns the lowercased host of a Host header value, without port or IPv6 brackets.
func hostname(hostHeader string) string {
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	} else {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	return strings.ToLower(host)
}

func (h *handler) health(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodHead)
		writeStatus(w, http.StatusMethodNotAllowed)
		return
	}
	if err := h.store.Ping(req.Context()); err != nil {
		h.logger.Warn("health check failed: store did not answer", slog.Bool("busy", errors.Is(err, store.ErrBusy)))
		writeStatus(w, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (h *handler) ingest(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeStatus(w, http.StatusMethodNotAllowed)
		return
	}
	if status := h.authenticate(req); status != http.StatusOK {
		h.logger.Warn("ingest rejected request", slog.Int("status", status))
		writeStatus(w, status)
		return
	}
	select {
	case h.decodeSlots <- struct{}{}:
		defer func() { <-h.decodeSlots }()
	default:
		h.logger.Warn("ingest rejected request: decode slots busy", slog.Int("status", http.StatusServiceUnavailable))
		writeStatus(w, http.StatusServiceUnavailable)
		return
	}
	events, err := Decode(req.Header.Get("Content-Type"), req.Header.Get("Content-Encoding"), req.Body)
	if err != nil {
		h.rejectPayload(w, err)
		return
	}
	calls, clamped := h.toCalls(events)
	if err := h.store.UpsertCalls(req.Context(), calls); err != nil {
		status := storeStatus(err)
		h.logger.Error("ingest store write failed", slog.Int("status", status), slog.Bool("busy", errors.Is(err, store.ErrBusy)))
		writeStatus(w, status)
		return
	}
	h.logger.Debug("ingested", slog.Int("events", len(events)), slog.Int("calls", len(calls)),
		slog.Int("skipped", len(events)-len(calls)), slog.Int("clamped", clamped))
	writeSuccess(w, req.Header.Get("Content-Type"))
}

// rejectPayload answers a Decode failure. Exporters do not retry a 413, so its log line names the
// limit that tripped; Decode errors are fixed text and never carry payload bytes.
func (h *handler) rejectPayload(w http.ResponseWriter, err error) {
	status := decodeStatus(err)
	if status == http.StatusRequestEntityTooLarge {
		h.logger.Warn("ingest rejected payload", slog.Int("status", status), slog.String("reason", err.Error()))
	} else {
		h.logger.Warn("ingest rejected payload", slog.Int("status", status))
	}
	writeStatus(w, status)
}

// authenticate returns 200 when the bearer token hashes to the stored hash. It fails closed: a
// missing, malformed or unmatched token, or a store with no token hash yet, is 401.
func (h *handler) authenticate(req *http.Request) int {
	token, ok := bearerToken(req.Header)
	if !ok {
		return http.StatusUnauthorized
	}
	presented := HashToken(token)
	want, err := h.store.IngestTokenHash(req.Context())
	if errors.Is(err, store.ErrNotFound) {
		return http.StatusUnauthorized
	}
	if err != nil {
		h.logger.Error("ingest token lookup failed", slog.Bool("busy", errors.Is(err, store.ErrBusy)))
		return http.StatusServiceUnavailable
	}
	if subtle.ConstantTimeCompare(presented[:], want[:]) != 1 {
		return http.StatusUnauthorized
	}
	return http.StatusOK
}

// bearerToken extracts the token of a single "Bearer <token>" Authorization header. The scheme is
// case-insensitive (RFC 7235); several Authorization headers are ambiguous and refused.
func bearerToken(header http.Header) (string, bool) {
	values := header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, rest, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token := strings.TrimLeft(rest, " ")
	return token, token != ""
}

// toCalls redacts events into calls. Events the redactor refuses are skipped. Missing times, and
// times later than maxFutureSkew past the receive time, become the receive time; clamped counts
// the latter.
func (h *handler) toCalls(events []redact.Event) (calls []toolcall.Call, clamped int) {
	calls = make([]toolcall.Call, 0, len(events))
	received := h.now().UTC()
	latest := received.Add(maxFutureSkew)
	for _, ev := range events {
		call, ok := h.redactor.Redact(ev)
		if !ok {
			continue
		}
		switch {
		case call.OccurredAt.IsZero():
			call.OccurredAt = received
		case call.OccurredAt.After(latest):
			call.OccurredAt = received
			clamped++
		}
		if call.FilePath != "" {
			if rel, ok := repopath.Resolve(call.Repo, call.FilePath); ok {
				call.RepoPath = rel
			}
		}
		calls = append(calls, call)
	}
	return calls, clamped
}

func decodeStatus(err error) int {
	switch {
	case errors.Is(err, ErrUnsupportedMediaType):
		return http.StatusUnsupportedMediaType
	case errors.Is(err, ErrTooLarge):
		return http.StatusRequestEntityTooLarge
	default:
		return http.StatusBadRequest
	}
}

// storeStatus maps a store failure: input the store refuses is the client's fault (400, not
// retried); everything else, including a busy or closed database, is 503. There is no 500.
func storeStatus(err error) int {
	if errors.Is(err, store.ErrMissingToolUseID) || errors.Is(err, store.ErrTimeOutOfRange) {
		return http.StatusBadRequest
	}
	return http.StatusServiceUnavailable
}

// writeStatus writes only the standard status text, never request data. A 503 tells the exporter
// when to retry.
func writeStatus(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", retryAfterSeconds)
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(http.StatusText(status) + "\n"))
}

// writeSuccess writes an empty ExportLogsServiceResponse in the request's encoding: no
// partial_success, so no bytes for protobuf and {} for JSON.
func writeSuccess(w http.ResponseWriter, contentType string) {
	media, _ := mediaType(contentType)
	w.Header().Set("Content-Type", media)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if media == mediaJSON {
		_, _ = w.Write([]byte("{}"))
	}
}
