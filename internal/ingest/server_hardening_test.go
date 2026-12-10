package ingest

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

func TestTLSConfigMinimumVersionAndDefaults(t *testing.T) {
	certFile, keyFile, _ := selfSignedCert(t)
	cfg := baseConfig(newFixture(t))
	cfg.TLS = config.TLS{CertFile: certFile, KeyFile: keyFile}

	tlsCfg, err := tlsConfigFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if tlsCfg == nil {
		t.Fatal("tlsConfigFor returned nil for a TLS config")
	}
	if tlsCfg.MinVersion < tls.VersionTLS12 {
		t.Errorf("MinVersion = %#x, want at least TLS 1.2 (%#x)", tlsCfg.MinVersion, tls.VersionTLS12)
	}
	if tlsCfg.CipherSuites != nil || tlsCfg.CurvePreferences != nil {
		t.Errorf("cipher suites %v and curves %v must stay nil so Go's secure defaults apply",
			tlsCfg.CipherSuites, tlsCfg.CurvePreferences)
	}
	if len(tlsCfg.Certificates) != 1 {
		t.Errorf("certificates = %d, want 1", len(tlsCfg.Certificates))
	}
}

func TestPlainConfigHasNoTLSConfig(t *testing.T) {
	tlsCfg, err := tlsConfigFor(baseConfig(newFixture(t)))
	if err != nil || tlsCfg != nil {
		t.Fatalf("tlsConfigFor = %v, %v; want nil, nil", tlsCfg, err)
	}
}

func TestHTTPServerTimeoutsAreSet(t *testing.T) {
	srv := newHTTPServer(http.NotFoundHandler(), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	checks := []struct {
		name string
		got  time.Duration
		want time.Duration
	}{
		{"ReadHeaderTimeout", srv.ReadHeaderTimeout, readHeaderTimeout},
		{"ReadTimeout", srv.ReadTimeout, readTimeout},
		{"WriteTimeout", srv.WriteTimeout, writeTimeout},
		{"IdleTimeout", srv.IdleTimeout, idleTimeout},
	}
	for _, c := range checks {
		if c.got <= 0 || c.got != c.want {
			t.Errorf("%s = %v, want the positive constant %v", c.name, c.got, c.want)
		}
	}
	if srv.MaxHeaderBytes != maxHeaderBytes || maxHeaderBytes != 64<<10 {
		t.Errorf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, 64<<10)
	}
}

func TestServeTLSAcceptsTLS12(t *testing.T) {
	f := newFixture(t)
	certFile, keyFile, pool := selfSignedCert(t)
	cfg := baseConfig(f)
	cfg.TLS = config.TLS{CertFile: certFile, KeyFile: keyFile}
	srv := startServer(t, f, cfg)

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		RootCAs: pool, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12,
	}}}
	if status, body := postFixture(t, client, srv.url); status != http.StatusOK {
		t.Fatalf("TLS 1.2 status = %d, body %q", status, body)
	}
}

func TestServeBadTLSMaterialFailsStartup(t *testing.T) {
	goodCert, goodKey, _ := selfSignedCert(t)
	otherCert, otherKey, _ := selfSignedCert(t)
	garbage := filepath.Join(t.TempDir(), "garbage.pem")
	if err := os.WriteFile(garbage, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing.pem")
	tests := []struct {
		name string
		tls  config.TLS
	}{
		{"missing cert file", config.TLS{CertFile: missing, KeyFile: goodKey}},
		{"missing key file", config.TLS{CertFile: goodCert, KeyFile: missing}},
		{"garbage cert", config.TLS{CertFile: garbage, KeyFile: goodKey}},
		{"garbage key", config.TLS{CertFile: goodCert, KeyFile: garbage}},
		{"key does not match cert", config.TLS{CertFile: goodCert, KeyFile: otherKey}},
		{"cert without key", config.TLS{CertFile: otherCert}},
		{"key without cert", config.TLS{KeyFile: otherKey}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			cfg := baseConfig(f)
			cfg.TLS = tt.tls
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			if err := serveOn(context.Background(), ln, cfg, f.store, logger); err == nil {
				t.Fatal("serveOn succeeded with unusable TLS material, want startup failure")
			}
			assertListenerClosed(t, ln)
		})
	}
}

// stubAddrListener reports a fixed address, so a test can present a non-loopback listener
// without binding a real external interface.
type stubAddrListener struct {
	net.Listener
	addr net.Addr
}

func (l stubAddrListener) Addr() net.Addr { return l.addr }

func TestServePlainHTTPRefusesNonLoopbackListener(t *testing.T) {
	tests := []struct {
		name string
		addr net.Addr
	}{
		{"IPv4 wildcard", &net.TCPAddr{IP: net.IPv4zero, Port: 4318}},
		{"IPv6 wildcard", &net.TCPAddr{IP: net.IPv6unspecified, Port: 4318}},
		{"routable IPv4", &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 4318}},
		{"not a TCP address", &net.UnixAddr{Name: "/tmp/dwarpal.sock", Net: "unix"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			real, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ln := stubAddrListener{Listener: real, addr: tt.addr}
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			err = serveOn(context.Background(), ln, baseConfig(f), f.store, logger)
			if err == nil || !strings.Contains(err.Error(), "loopback") {
				t.Fatalf("serveOn err = %v, want loopback refusal", err)
			}
			assertListenerClosed(t, real)
		})
	}
}

func TestServeTLSAllowsNonLoopbackListener(t *testing.T) {
	f := newFixture(t)
	certFile, keyFile, pool := selfSignedCert(t)
	cfg := baseConfig(f)
	cfg.TLS = config.TLS{CertFile: certFile, KeyFile: keyFile}
	real, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := stubAddrListener{Listener: real, addr: &net.TCPAddr{IP: net.IPv4zero, Port: 4318}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveOn(ctx, ln, cfg, f.store, slog.New(slog.NewTextHandler(io.Discard, nil))) }()

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	if status, body := postFixture(t, client, "https://"+real.Addr().String()+LogsPath); status != http.StatusOK {
		t.Fatalf("status = %d, body %q", status, body)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serveOn with TLS on a wildcard address = %v, want nil", err)
	}
}

func TestListenResolvesLocalhostToLoopbackLiteral(t *testing.T) {
	f := newFixture(t)
	cfg := baseConfig(f)
	cfg.Listen = "localhost:0"
	ln, err := listen(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		t.Fatalf("bound address %v is not a loopback TCP address", ln.Addr())
	}
	if !tcp.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		t.Fatalf("bound address %v, want the literal 127.0.0.1 and not a resolved name", ln.Addr())
	}
}

func TestListenPlainRefusesNonLoopback(t *testing.T) {
	f := newFixture(t)
	for _, listenAddr := range []string{":4318", "0.0.0.0:4318", "[::]:4318", "192.0.2.10:4318", "example.com:4318", "4318"} {
		t.Run(listenAddr, func(t *testing.T) {
			cfg := baseConfig(f)
			cfg.Listen = listenAddr
			ln, err := listen(context.Background(), cfg)
			if err == nil {
				_ = ln.Close()
				t.Fatalf("listen(%q) bound %v, want refusal", listenAddr, ln.Addr())
			}
		})
	}
}

func TestServeWithoutTokenFailsClosedThenAcceptsNewToken(t *testing.T) {
	f := newFixtureWithoutToken(t)
	srv := startServer(t, f, baseConfig(f))
	if status, _ := postFixture(t, http.DefaultClient, srv.url); status != http.StatusUnauthorized {
		t.Fatalf("status without a stored token = %d, want 401", status)
	}
	if err := f.store.SetIngestTokenHash(context.Background(), HashToken(testToken)); err != nil {
		t.Fatal(err)
	}
	if status, body := postFixture(t, http.DefaultClient, srv.url); status != http.StatusOK {
		t.Fatalf("status after token create = %d, body %q", status, body)
	}
	srv.stop(t)
	if logs := f.logs.String(); !strings.Contains(logs, "dwarpal token create") {
		t.Errorf("startup log lacks the actionable token hint: %s", logs)
	}
}

func TestServeLogsCarryNoSecrets(t *testing.T) {
	f := newFixture(t)
	certFile, keyFile, pool := selfSignedCert(t)
	cfg := baseConfig(f)
	cfg.TLS = config.TLS{CertFile: certFile, KeyFile: keyFile}
	srv := startServer(t, f, cfg)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	if status, _ := postFixture(t, client, srv.url); status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	srv.stop(t)
	logs := f.logs.String()
	for _, secret := range []string{testToken, certFile, keyFile, "npm test"} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs contain %q", secret)
		}
	}
}

func TestServeStopsRetentionBeforeReturning(t *testing.T) {
	f := newFixture(t)
	srv := startServer(t, f, baseConfig(f))
	if status, body := postFixture(t, http.DefaultClient, srv.url); status != http.StatusOK {
		t.Fatalf("status = %d, body %q", status, body)
	}
	srv.stop(t)
	buf := make([]byte, 1<<20)
	stacks := string(buf[:runtime.Stack(buf, true)])
	if strings.Contains(stacks, "ingest.runRetention") {
		t.Fatalf("retention goroutine still running after serveOn returned:\n%s", stacks)
	}
}

func TestServeShutdownIsBoundedWhenARequestHangs(t *testing.T) {
	f := newFixture(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() { done <- serveWithin(ctx, ln, baseConfig(f), f.store, logger, 200*time.Millisecond) }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	// An authenticated request that promises a body and never sends it holds a decode slot.
	partial := "POST " + LogsPath + " HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer " + testToken +
		"\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{"
	if _, err := conn.Write([]byte(partial)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "shutdown") {
			t.Fatalf("serve err = %v, want a shutdown error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return within the bounded drain")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("shutdown took %v", elapsed)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadAll(conn); err != nil && !strings.Contains(err.Error(), "reset") {
		t.Errorf("hung connection was not closed by shutdown: %v", err)
	}
}

func assertListenerClosed(t *testing.T, ln net.Listener) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err == nil {
		_ = conn.Close()
		t.Error("listener still accepts connections after a failed startup")
	}
}
