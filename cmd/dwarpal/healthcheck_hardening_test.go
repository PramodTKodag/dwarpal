package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

// signedCert issues a certificate for tmpl signed by parent with signer, and returns its DER bytes.
func signedCert(t *testing.T, tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey, signer *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func writePEM(t *testing.T, ders ...[]byte) string {
	t.Helper()
	var buf []byte
	for _, der := range ders {
		buf = append(buf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	path := filepath.Join(t.TempDir(), "chain.crt")
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func leafTemplate(serial int64, dns []string, ips []net.IP, notBefore, notAfter time.Time) *x509.Certificate {
	return &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "dwarpal-healthcheck-hardening"},
		DNSNames:     dns,
		IPAddresses:  ips,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// plainTarget builds the probe target for a plain HTTP httptest server through the real config path.
func plainTarget(t *testing.T, srv *httptest.Server) healthTarget {
	t.Helper()
	cfg := config.Defaults()
	cfg.Listen = srv.Listener.Addr().String()
	target, err := newHealthTarget(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

// holdOpen returns a channel that is closed at cleanup, before the server waits for its handlers.
func holdOpen(t *testing.T) <-chan struct{} {
	t.Helper()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return release
}

func TestNewHealthTargetListenForms(t *testing.T) {
	_, certFile := testCert(t, []string{"dwarpal.acme.example"}, nil)
	tests := []struct {
		name, listen string
		tls          bool
		wantURL      string
		wantErr      string
	}{
		{"localhost plain dials the literal the server binds", "localhost:4318", false, "http://127.0.0.1:4318/healthz", ""},
		{"IPv6 loopback plain", "[::1]:4318", false, "http://[::1]:4318/healthz", ""},
		{"IPv4 loopback plain", "127.0.0.1:4318", false, "http://127.0.0.1:4318/healthz", ""},
		{"localhost TLS dials a literal too", "localhost:4318", true, "https://127.0.0.1:4318/healthz", ""},
		{"empty host TLS", ":4318", true, "https://127.0.0.1:4318/healthz", ""},
		{"IPv4 wildcard TLS", "0.0.0.0:4318", true, "https://127.0.0.1:4318/healthz", ""},
		{"IPv6 wildcard TLS", "[::]:4318", true, "https://127.0.0.1:4318/healthz", ""},
		{"routable address refused", "10.0.0.5:4318", true, "", "loopback"},
		{"hostname refused", "dwarpal.acme.example:4318", true, "", "loopback"},
		{"empty port refused", "127.0.0.1:", false, "", "port"},
		{"port zero refused", "127.0.0.1:0", false, "", "port"},
		{"named port refused", "127.0.0.1:http", false, "", "port"},
		{"port above range refused", "127.0.0.1:65536", false, "", "port"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Defaults()
			cfg.Listen = tt.listen
			if tt.tls {
				cfg.TLS.CertFile = certFile
			}
			got, err := newHealthTarget(cfg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("newHealthTarget(%q) = %+v, %v; want error containing %q", tt.listen, got, err, tt.wantErr)
				}
				return
			}
			if err != nil || got.url != tt.wantURL {
				t.Fatalf("newHealthTarget(%q) = %q, %v; want %q", tt.listen, got.url, err, tt.wantURL)
			}
		})
	}
}

func TestNewHealthTargetTLSConfigIsStrict(t *testing.T) {
	_, certFile := testCert(t, []string{"dwarpal.acme.example"}, []net.IP{net.ParseIP("127.0.0.1")})
	cfg := config.Defaults()
	cfg.Listen = "127.0.0.1:4318"
	cfg.TLS.CertFile = certFile
	target, err := newHealthTarget(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := target.tls
	if c == nil || c.InsecureSkipVerify || c.RootCAs == nil || c.MinVersion < tls.VersionTLS12 || c.ServerName != "127.0.0.1" {
		t.Fatalf("tls config %+v must verify against the cert file, name 127.0.0.1, TLS 1.2 or newer", c)
	}
	if c.VerifyConnection != nil || c.VerifyPeerCertificate != nil {
		t.Fatal("tls config must not replace the standard verification")
	}
}

// A wildcard "::" listener is dual-stack (or IPv4-only when the host has no IPv6), so 127.0.0.1 reaches it
// in both cases; dialing ::1 would fail in a container with IPv6 disabled.
func TestProbeReachesDualStackWildcardListener(t *testing.T) {
	ln, err := net.Listen("tcp", "[::]:0")
	if err != nil {
		t.Skipf("no IPv6 wildcard listener on this host: %v", err)
	}
	cert, certFile := testCert(t, []string{"dwarpal.acme.example"}, []net.IP{net.ParseIP("127.0.0.1")})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Listener = ln
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Listen = net.JoinHostPort("::", port)
	cfg.TLS.CertFile = certFile
	target, err := newHealthTarget(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := target.probe(context.Background()); err != nil {
		t.Fatalf("probe of a [::] listener via %s: %v", target.url, err)
	}
}

func TestProbeOnlyStatus200IsHealthy(t *testing.T) {
	for _, status := range []int{200, 201, 202, 204, 301, 302, 307, 400, 401, 404, 500, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			t.Cleanup(srv.Close)
			err := plainTarget(t, srv).probe(context.Background())
			if (err == nil) != (status == http.StatusOK) {
				t.Fatalf("status %d: probe error %v", status, err)
			}
			if err != nil && !strings.Contains(err.Error(), "status "+strconv.Itoa(status)) {
				t.Fatalf("status %d: error %q does not name the status", status, err)
			}
		})
	}
}

func TestProbeDoesNotFollowRedirects(t *testing.T) {
	var offBoxHits atomic.Int32
	offBox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		offBoxHits.Add(1)
	}))
	t.Cleanup(offBox.Close)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, offBox.URL+"/healthz", http.StatusFound)
	}))
	t.Cleanup(redirector.Close)

	err := plainTarget(t, redirector).probe(context.Background())
	if err == nil || !strings.Contains(err.Error(), "status 302") {
		t.Fatalf("redirect: probe error %v, want a status 302 failure", err)
	}
	if hits := offBoxHits.Load(); hits != 0 {
		t.Fatalf("probe followed the redirect: %d request(s) reached the redirect target", hits)
	}
}

func TestProbeSendsNoCredentials(t *testing.T) {
	var mu sync.Mutex
	var seen http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = r.Header.Clone()
	}))
	t.Cleanup(srv.Close)
	if err := plainTarget(t, srv).probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie"} {
		if v := seen.Get(name); v != "" {
			t.Errorf("probe sent %s header", name)
		}
	}
}

// A 200 whose body never ends or never starts must not delay or change the verdict.
func TestProbeIgnoresResponseBody(t *testing.T) {
	tests := map[string]func(w http.ResponseWriter, r *http.Request, release <-chan struct{}){
		"endless body": func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
			chunk := []byte(strings.Repeat("x", 4<<10))
			for r.Context().Err() == nil {
				if _, err := w.Write(chunk); err != nil {
					return
				}
				w.(http.Flusher).Flush()
			}
		},
		"stalled body": func(w http.ResponseWriter, r *http.Request, release <-chan struct{}) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
			}
		},
	}
	for name, handler := range tests {
		t.Run(name, func(t *testing.T) {
			release := holdOpen(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				handler(w, r, release)
			}))
			t.Cleanup(srv.Close)
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			start := time.Now()
			err := plainTarget(t, srv).probe(ctx)
			if err != nil || time.Since(start) > time.Second {
				t.Fatalf("probe = %v after %s; want healthy right after the headers", err, time.Since(start))
			}
		})
	}
}

func TestProbeRejectsOversizedHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Padding", strings.Repeat("a", 256<<10))
	}))
	t.Cleanup(srv.Close)
	if err := plainTarget(t, srv).probe(context.Background()); err == nil {
		t.Fatal("probe accepted a 256 KiB response header")
	}
}

func TestProbeHonoursContext(t *testing.T) {
	t.Run("server never answers: cancel", func(t *testing.T) {
		release := holdOpen(t)
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(srv.Close)
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		start := time.Now()
		err := plainTarget(t, srv).probe(ctx)
		if !errors.Is(err, context.Canceled) || time.Since(start) > 2*time.Second {
			t.Fatalf("probe = %v after %s; want context canceled promptly", err, time.Since(start))
		}
	})
	t.Run("TLS handshake never completes: deadline", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		var conns []net.Conn
		var mu sync.Mutex
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				mu.Lock()
				conns = append(conns, c)
				mu.Unlock()
			}
		}()
		t.Cleanup(func() {
			_ = ln.Close()
			mu.Lock()
			defer mu.Unlock()
			for _, c := range conns {
				_ = c.Close()
			}
		})
		_, certFile := testCert(t, []string{"dwarpal.acme.example"}, nil)
		cfg := config.Defaults()
		cfg.Listen = ln.Addr().String()
		cfg.TLS.CertFile = certFile
		target, err := newHealthTarget(cfg)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		start := time.Now()
		err = target.probe(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
			t.Fatalf("probe = %v after %s; want deadline exceeded promptly", err, time.Since(start))
		}
	})
}

func TestHealthcheckCommandHardTimeout(t *testing.T) {
	t.Parallel()
	release := holdOpen(t)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	start := time.Now()
	r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, ""), "healthcheck")
	elapsed := time.Since(start)
	if code(r.err) != 1 || !strings.Contains(r.stderr, "deadline exceeded") || elapsed > healthTimeout+2*time.Second {
		t.Fatalf("hung server: code %d after %s, stderr %q", code(r.err), elapsed, r.stderr)
	}
}

func TestHealthcheckCommandCancelledContext(t *testing.T) {
	srv, _ := healthServer(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr syncBuffer
	err := run(ctx, []string{"--config", writeHealthConfig(t, srv, ""), "healthcheck"},
		func(string) string { return "" }, strings.NewReader(""), &stdout, &stderr)
	if code(err) != 1 || !strings.Contains(stderr.String(), "canceled") {
		t.Fatalf("cancelled context: code %d, stderr %q", code(err), stderr.String())
	}
}

func TestHealthcheckCommandFailureIsOneLine(t *testing.T) {
	srv, _ := healthServer(t, nil)
	path := writeHealthConfig(t, srv, "")
	srv.Close()
	r := runCLI(t, nil, "--config", path, "healthcheck")
	if code(r.err) != 1 {
		t.Fatalf("code %d", code(r.err))
	}
	if strings.Count(r.stderr, "\n") != 1 || strings.Count(r.stderr, "/healthz") != 1 {
		t.Fatalf("want one line naming the probe URL once, got %q", r.stderr)
	}
}

func TestHealthcheckCommandBadConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct{ name, path, want string }{
		{"missing file", filepath.Join(dir, "absent.yaml"), "load config"},
		{"malformed yaml", write("bad.yaml", "listen: [unterminated\n"), "load config"},
		{"unknown key", write("unknown.yaml", "data_dir: /d\nbogus: 1\n"), "load config"},
		{"several validation errors", write("invalid.yaml", "listen: 10.0.0.5:4318\nretention_days: 0\n"), "data_dir is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runCLI(t, nil, "--config", tt.path, "healthcheck")
			if code(r.err) != 1 || !strings.Contains(r.stderr, tt.want) || strings.Count(r.stderr, "\n") != 1 {
				t.Fatalf("code %d, stderr %q; want one line containing %q", code(r.err), r.stderr, tt.want)
			}
		})
	}
}

func TestHealthcheckCommandRefusesNonLoopbackListen(t *testing.T) {
	_, certFile := testCert(t, []string{"dwarpal.acme.example"}, nil)
	path := filepath.Join(t.TempDir(), "dwarpal.yaml")
	body := "listen: 10.0.0.5:4318\ndata_dir: /d\ntls:\n  cert_file: " + certFile + "\n  key_file: /k\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r := runCLI(t, nil, "--config", path, "healthcheck")
	if code(r.err) != 1 || !strings.Contains(r.stderr, "loopback") || time.Since(start) > time.Second {
		t.Fatalf("code %d after %s, stderr %q; want an immediate loopback refusal", code(r.err), time.Since(start), r.stderr)
	}
}

func TestHealthcheckCommandTLSCertificates(t *testing.T) {
	loopback := []net.IP{net.ParseIP("127.0.0.1")}
	now := time.Now()

	t.Run("expired certificate fails", func(t *testing.T) {
		key := newKey(t)
		tmpl := leafTemplate(1, []string{"dwarpal.acme.example"}, loopback, now.Add(-2*time.Hour), now.Add(-time.Hour))
		der := signedCert(t, tmpl, tmpl, &key.PublicKey, key)
		srv, _ := healthServer(t, &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key})
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, writePEM(t, der)), "healthcheck")
		if code(r.err) != 1 || !strings.Contains(r.stderr, "expired") {
			t.Fatalf("expired certificate: code %d, stderr %q", code(r.err), r.stderr)
		}
	})

	t.Run("CA-issued certificate verifies with the chain file", func(t *testing.T) {
		caKey, leafKey := newKey(t), newKey(t)
		caTmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(2),
			Subject:               pkix.Name{CommonName: "dwarpal-hardening-ca"},
			NotBefore:             now.Add(-time.Hour),
			NotAfter:              now.Add(time.Hour),
			KeyUsage:              x509.KeyUsageCertSign,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
		caDER := signedCert(t, caTmpl, caTmpl, &caKey.PublicKey, caKey)
		ca, err := x509.ParseCertificate(caDER)
		if err != nil {
			t.Fatal(err)
		}
		leafDER := signedCert(t, leafTemplate(3, []string{"dwarpal.acme.example"}, loopback, now.Add(-time.Hour), now.Add(time.Hour)),
			ca, &leafKey.PublicKey, caKey)
		srv, _ := healthServer(t, &tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey})
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, writePEM(t, leafDER, caDER)), "healthcheck")
		if r.err != nil {
			t.Fatalf("CA-issued certificate: %v (stderr %q)", r.err, r.stderr)
		}
	})

	t.Run("server certificate for another name fails", func(t *testing.T) {
		// Trusted file names dwarpal.acme.example; the server presents a cert for a different name
		// under a different key, which the pool does not contain.
		otherKey := newKey(t)
		tmpl := leafTemplate(4, []string{"evil.example"}, nil, now.Add(-time.Hour), now.Add(time.Hour))
		otherDER := signedCert(t, tmpl, tmpl, &otherKey.PublicKey, otherKey)
		_, trustedFile := testCert(t, []string{"dwarpal.acme.example"}, loopback)
		srv, _ := healthServer(t, &tls.Certificate{Certificate: [][]byte{otherDER}, PrivateKey: otherKey})
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, trustedFile), "healthcheck")
		if code(r.err) != 1 {
			t.Fatalf("mismatched certificate: code %d, stderr %q", code(r.err), r.stderr)
		}
	})

	t.Run("plain HTTP server with a TLS config fails", func(t *testing.T) {
		_, certFile := testCert(t, []string{"dwarpal.acme.example"}, loopback)
		srv, _ := healthServer(t, nil)
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, certFile), "healthcheck")
		if code(r.err) != 1 {
			t.Fatalf("TLS probe of a plain server: code %d, stderr %q", code(r.err), r.stderr)
		}
	})
}

func TestHealthcheckCommandUnusableCertFile(t *testing.T) {
	loopback := []net.IP{net.ParseIP("127.0.0.1")}
	serverCert, certFile := testCert(t, []string{"dwarpal.acme.example"}, loopback)
	dir := t.TempDir()
	garbage := filepath.Join(dir, "garbage.crt")
	if err := os.WriteFile(garbage, []byte("not a pem file"), 0o600); err != nil {
		t.Fatal(err)
	}
	unreadable := filepath.Join(dir, "unreadable.crt")
	raw, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unreadable, raw, 0o000); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, file, want string }{
		{"missing", filepath.Join(dir, "absent.crt"), "tls.cert_file"},
		{"not PEM", garbage, "no PEM certificate"},
		{"unreadable", unreadable, "tls.cert_file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "unreadable" && os.Geteuid() == 0 {
				t.Skip("root reads any file")
			}
			srv, _ := healthServer(t, &serverCert)
			r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, tt.file), "healthcheck")
			if code(r.err) != 1 || !strings.Contains(r.stderr, tt.want) || strings.Count(r.stderr, "\n") != 1 {
				t.Fatalf("code %d, stderr %q; want one line containing %q", code(r.err), r.stderr, tt.want)
			}
		})
	}
}

// The probe must never route through a proxy from the environment, keep connections, follow
// redirects or carry stored credentials.
func TestHealthClientSettings(t *testing.T) {
	client := newHealthClient(&tls.Config{MinVersion: tls.VersionTLS12})
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport is %T, want *http.Transport", client.Transport)
	}
	if transport.Proxy != nil {
		t.Error("transport has a proxy func; HTTP_PROXY/HTTPS_PROXY must be ignored")
	}
	if !transport.DisableKeepAlives {
		t.Error("keep-alives must be off")
	}
	if transport.MaxResponseHeaderBytes <= 0 || transport.MaxResponseHeaderBytes > 64<<10 {
		t.Errorf("MaxResponseHeaderBytes = %d, want a small positive bound", transport.MaxResponseHeaderBytes)
	}
	if client.Jar != nil {
		t.Error("client must not keep cookies")
	}
	if err := client.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("CheckRedirect = %v, want http.ErrUseLastResponse", err)
	}
}
