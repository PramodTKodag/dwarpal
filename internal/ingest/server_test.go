package ingest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// selfSignedCert writes a cert/key pair for 127.0.0.1 and returns their paths and a pool trusting it.
func selfSignedCert(t *testing.T) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "dwarpal-test"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AddCert(cert)
	return certFile, keyFile, pool
}

type running struct {
	url    string
	cancel context.CancelFunc
	done   chan error
}

func startServer(t *testing.T, f *fixture, cfg config.Config) *running {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewJSONHandler(f.logs, nil))
	go func() { done <- serveOn(ctx, ln, cfg, f.store, logger) }()
	scheme := "http"
	if cfg.TLS.CertFile != "" {
		scheme = "https"
	}
	r := &running{url: scheme + "://" + ln.Addr().String() + LogsPath, cancel: cancel, done: done}
	t.Cleanup(func() { r.stop(t) })
	return r
}

func (r *running) stop(t *testing.T) {
	t.Helper()
	if r.cancel == nil {
		return
	}
	r.cancel()
	r.cancel = nil
	select {
	case err := <-r.done:
		if err != nil {
			t.Errorf("serveOn returned %v", err)
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Error("server did not stop in time")
	}
}

// postFixture posts the shared fixture and returns the status code and body.
func postFixture(t *testing.T, client *http.Client, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(readFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// baseConfig keeps fixture calls (dated December 2026) out of reach of the retention job.
func baseConfig(f *fixture) config.Config {
	cfg := config.Defaults()
	cfg.Listen = "127.0.0.1:0"
	cfg.DataDir = f.dataDir
	cfg.RetentionDays = 100 * 365
	return cfg
}

func TestServeTLS(t *testing.T) {
	f := newFixture(t)
	certFile, keyFile, pool := selfSignedCert(t)
	cfg := baseConfig(f)
	cfg.TLS = config.TLS{CertFile: certFile, KeyFile: keyFile}
	srv := startServer(t, f, cfg)

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	if status, body := postFixture(t, client, srv.url); status != http.StatusOK {
		t.Fatalf("status = %d, body %q", status, body)
	}

	old := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		RootCAs: pool, MinVersion: tls.VersionTLS11, MaxVersion: tls.VersionTLS11,
	}}}
	req, _ := http.NewRequest(http.MethodPost, srv.url, nil)
	if resp, err := old.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("TLS 1.1 handshake succeeded, want failure")
	}
	srv.stop(t)
	if got := len(f.calls(t)); got != 3 {
		t.Fatalf("stored %d calls, want 3", got)
	}
}

func TestServePlainLoopback(t *testing.T) {
	f := newFixture(t)
	srv := startServer(t, f, baseConfig(f))
	if status, body := postFixture(t, http.DefaultClient, srv.url); status != http.StatusOK {
		t.Fatalf("status = %d, body %q", status, body)
	}
}

func TestServeRefusesPlainHTTPOffLoopback(t *testing.T) {
	f := newFixture(t)
	cfg := baseConfig(f)
	cfg.Listen = ":0"
	err := Serve(context.Background(), cfg, f.store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "plain HTTP is allowed only on") {
		t.Fatalf("Serve err = %v, want loopback refusal", err)
	}
}

func TestServeRunsRetentionAtStart(t *testing.T) {
	f := newFixture(t)
	old := toolcall.Call{ToolUseID: "old", OccurredAt: time.Now().UTC().AddDate(0, 0, -91)}
	recent := toolcall.Call{ToolUseID: "recent", OccurredAt: time.Now().UTC().AddDate(0, 0, -1)}
	if err := f.store.UpsertCalls(context.Background(), []toolcall.Call{old, recent}); err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(f)
	cfg.RetentionDays = 90
	srv := startServer(t, f, cfg)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if calls := f.calls(t); len(calls) == 1 && calls[0].ToolUseID == "recent" {
			srv.stop(t)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("retention did not delete the old call; have %d calls", len(f.calls(t)))
}
