package ingest

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/redact"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const (
	shutdownTimeout = 10 * time.Second
	retentionEvery  = 24 * time.Hour
)

// Server limits. A request holds one of the few decode slots while its body is read, so a slow
// authenticated client must be cut off here and not wait on the exporter's goodwill. The body is
// at most MaxBodyBytes (4 MiB), which the 30 s read window allows at about 140 KiB/s; slower
// exporters get a closed connection and retry. The read deadline also covers the TLS handshake.
const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 120 * time.Second
	maxHeaderBytes    = 64 << 10
)

// loopbackIPv4 is what a "localhost" listen host binds to when TLS is off, so the bound address
// never depends on how the host's resolver answers for the name.
const loopbackIPv4 = "127.0.0.1"

// Serve runs the HTTPS server (or HTTP on loopback only) with timeouts until ctx is done,
// plus the daily retention job. Graceful shutdown within 10s.
func Serve(ctx context.Context, cfg config.Config, st *store.Store, logger *slog.Logger) error {
	ln, err := listen(ctx, cfg)
	if err != nil {
		return err
	}
	return serveOn(ctx, ln, cfg, st, logger)
}

// listen validates cfg and binds cfg.Listen. Without TLS it binds a loopback IP literal: the name
// "localhost" is replaced by 127.0.0.1 rather than resolved, so a hostile hosts file or resolver
// cannot move a plain HTTP listener onto a reachable interface.
func listen(ctx context.Context, cfg config.Config) (net.Listener, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("serve: %w", err)
	}
	addr := cfg.Listen
	if !tlsRequested(cfg) {
		host, port, err := net.SplitHostPort(cfg.Listen)
		if err != nil {
			return nil, fmt.Errorf("serve: listen: %w", err)
		}
		if host == "localhost" {
			addr = net.JoinHostPort(loopbackIPv4, port)
		}
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("serve: %w", err)
	}
	return ln, nil
}

// serveOn serves on an existing listener; tests pass a listener on port 0.
func serveOn(ctx context.Context, ln net.Listener, cfg config.Config, st *store.Store, logger *slog.Logger) error {
	return serveWithin(ctx, ln, cfg, st, logger, shutdownTimeout)
}

// serveWithin is serveOn with an explicit drain bound. It owns ln: every return closes it.
func serveWithin(ctx context.Context, ln net.Listener, cfg config.Config, st *store.Store, logger *slog.Logger, grace time.Duration) error {
	srv, tlsOn, err := prepare(ctx, ln, cfg, st, logger)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("serve: %w", err)
	}

	retentionCtx, stopRetention := context.WithCancel(ctx)
	retentionDone := make(chan struct{})
	go func() {
		defer close(retentionDone)
		runRetention(retentionCtx, st, cfg.RetentionDays, logger)
	}()
	// The caller closes the store after we return, so the retention job must be gone by then.
	defer func() {
		stopRetention()
		<-retentionDone
	}()

	errc := make(chan error, 1)
	go func() {
		if tlsOn {
			// The certificate is already in srv.TLSConfig, so the file arguments stay empty.
			errc <- srv.ServeTLS(ln, "", "")
		} else {
			errc <- srv.Serve(ln)
		}
	}()
	logger.Info("dwarpal serving", slog.String("addr", ln.Addr().String()), slog.Bool("tls", tlsOn),
		slog.String("path", LogsPath))

	select {
	case err := <-errc:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		// Drain ran out of time: cut the remaining connections so Serve can return.
		_ = srv.Close()
	}
	serveErr := <-errc
	if shutdownErr != nil {
		return fmt.Errorf("serve: shutdown: %w", shutdownErr)
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", serveErr)
	}
	logger.Info("dwarpal stopped")
	return nil
}

// prepare checks everything that must hold before the first connection is accepted and builds the
// server. Any failure here means nothing is served: there is no fallback to plain HTTP.
func prepare(ctx context.Context, ln net.Listener, cfg config.Config, st *store.Store, logger *slog.Logger) (srv *http.Server, tlsOn bool, err error) {
	tlsCfg, err := tlsConfigFor(cfg)
	if err != nil {
		return nil, false, err
	}
	if tlsCfg == nil {
		if err := requireLoopback(ln.Addr()); err != nil {
			return nil, false, err
		}
	}
	key, err := st.HMACKey(ctx)
	if err != nil {
		return nil, false, err
	}
	r, err := redact.New(key)
	if err != nil {
		return nil, false, err
	}
	if _, err := st.IngestTokenHash(ctx); errors.Is(err, store.ErrNotFound) {
		logger.Warn("no ingest token yet; every request gets 401 until you run: dwarpal token create")
	} else if err != nil {
		return nil, false, fmt.Errorf("read ingest token: %w", err)
	}
	return newHTTPServer(NewHandler(cfg, st, r, logger), tlsCfg, logger), tlsCfg != nil, nil
}

// tlsRequested reports whether any TLS file is configured. A half-set pair counts as requested, so
// a caller that skipped config validation fails at the key load instead of serving plain HTTP.
func tlsRequested(cfg config.Config) bool {
	return cfg.TLS.CertFile != "" || cfg.TLS.KeyFile != ""
}

// tlsConfigFor loads the key pair and returns the TLS settings, or (nil, nil) when TLS is not configured.
// An unusable certificate or key is an error, never a reason to serve without TLS.
func tlsConfigFor(cfg config.Config) (*tls.Config, error) {
	if !tlsRequested(cfg) {
		return nil, nil
	}
	cert, err := tls.LoadX509KeyPair(cfg.TLS.CertFile, cfg.TLS.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load tls key pair: %w", err)
	}
	// Cipher suites and curves stay at Go's defaults, which track current guidance.
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}, nil
}

// requireLoopback is the bind-time check behind plain HTTP: the listener must sit on a loopback IP.
func requireLoopback(addr net.Addr) error {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		return errors.New("plain HTTP listener must be bound to a loopback address; set tls.cert_file and tls.key_file to serve elsewhere")
	}
	return nil
}

// newHTTPServer applies the connection limits. tlsCfg is nil for plain HTTP.
func newHTTPServer(h http.Handler, tlsCfg *tls.Config, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		TLSConfig:         tlsCfg,
	}
}

// runRetention deletes calls older than retentionDays now and then once a day.
func runRetention(ctx context.Context, st *store.Store, retentionDays int, logger *slog.Logger) {
	ticker := time.NewTicker(retentionEvery)
	defer ticker.Stop()
	for {
		cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays)
		n, err := st.DeleteCallsBefore(ctx, cutoff)
		switch {
		case err != nil && ctx.Err() == nil:
			logger.Error("retention cleanup failed", slog.String("error", err.Error()))
		case err == nil:
			logger.Info("retention cleanup", slog.Int64("deleted", n), slog.Int("retention_days", retentionDays))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
