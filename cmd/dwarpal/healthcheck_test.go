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
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// testCert returns a self-signed server certificate for the given names and its PEM file.
func testCert(t *testing.T, dnsNames []string, ips []net.IP) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "dwarpal-healthcheck-test"},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(t.TempDir(), "tls.crt")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, certFile
}

func TestLoopbackHost(t *testing.T) {
	tests := []struct {
		listenHost, want string
		wantErr          bool
	}{
		{"", "127.0.0.1", false},
		{"0.0.0.0", "127.0.0.1", false},
		{"::", "127.0.0.1", false},
		{"127.0.0.1", "127.0.0.1", false},
		{"::1", "::1", false},
		{"localhost", "127.0.0.1", false},
		{"10.0.0.5", "", true},
		{"dwarpal.acme.example", "", true},
	}
	for _, tt := range tests {
		got, err := loopbackHost(tt.listenHost)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("loopbackHost(%q) = %q, %v; want %q, error %v", tt.listenHost, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestServerName(t *testing.T) {
	loopback := []net.IP{net.ParseIP("127.0.0.1")}
	tests := []struct {
		name    string
		dns     []string
		ips     []net.IP
		want    string
		wantErr bool
	}{
		{"loopback IP wins", []string{"dwarpal.acme.example", "localhost"}, loopback, "127.0.0.1", false},
		{"localhost next", []string{"dwarpal.acme.example", "localhost"}, nil, "localhost", false},
		{"first DNS name", []string{"dwarpal.acme.example", "ingest.acme.example"}, nil, "dwarpal.acme.example", false},
		{"no usable name", nil, []net.IP{net.ParseIP("10.0.0.5")}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cert, _ := testCert(t, tt.dns, tt.ips)
			leaf, err := x509.ParseCertificate(cert.Certificate[0])
			if err != nil {
				t.Fatal(err)
			}
			got, err := serverName(leaf)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("serverName = %q, %v; want %q, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestNewHealthTargetPlainHTTP(t *testing.T) {
	cfg := config.Defaults()
	cfg.Listen = "127.0.0.1:4318"
	got, err := newHealthTarget(cfg)
	if err != nil || got.url != "http://127.0.0.1:4318/healthz" || got.tls != nil {
		t.Fatalf("newHealthTarget = %+v, %v", got, err)
	}
}

// healthServer serves the real ingest handler and returns the store so tests can break it.
// /healthz never redacts, so the handler gets no redactor.
func healthServer(t *testing.T, cert *tls.Certificate) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := httptest.NewUnstartedServer(ingest.NewHandler(config.Defaults(), st, nil, slog.New(slog.NewTextHandler(io.Discard, nil))))
	if cert != nil {
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS12}
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv, st
}

// writeHealthConfig writes a config whose listen address is the test server's address.
func writeHealthConfig(t *testing.T, srv *httptest.Server, certFile string) string {
	t.Helper()
	body := "listen: " + srv.Listener.Addr().String() + "\ndata_dir: " + filepath.Join(t.TempDir(), "unused") + "\n"
	if certFile != "" {
		body += "tls:\n  cert_file: " + certFile + "\n  key_file: " + filepath.Join(t.TempDir(), "unused.key") + "\n"
	}
	path := filepath.Join(t.TempDir(), "dwarpal.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHealthcheckCommand(t *testing.T) {
	loopback := []net.IP{net.ParseIP("127.0.0.1")}
	serverCert, serverCertFile := testCert(t, []string{"dwarpal.acme.example"}, loopback)
	_, otherCertFile := testCert(t, []string{"dwarpal.acme.example"}, loopback)

	t.Run("TLS healthy", func(t *testing.T) {
		srv, _ := healthServer(t, &serverCert)
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, serverCertFile), "healthcheck")
		if r.err != nil || code(r.err) != 0 {
			t.Fatalf("healthcheck: %v (stderr %q)", r.err, r.stderr)
		}
	})
	t.Run("TLS untrusted certificate fails", func(t *testing.T) {
		srv, _ := healthServer(t, &serverCert)
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, otherCertFile), "healthcheck")
		if code(r.err) != 1 || !strings.Contains(r.stderr, "certificate") {
			t.Fatalf("healthcheck with wrong trust: code %d, stderr %q", code(r.err), r.stderr)
		}
	})
	t.Run("plain HTTP on loopback healthy", func(t *testing.T) {
		srv, _ := healthServer(t, nil)
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, ""), "healthcheck")
		if r.err != nil {
			t.Fatalf("healthcheck: %v", r.err)
		}
	})
	t.Run("store down fails", func(t *testing.T) {
		srv, st := healthServer(t, nil)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, ""), "healthcheck")
		if code(r.err) != 1 || !strings.Contains(r.stderr, "status 503") {
			t.Fatalf("healthcheck with store down: code %d, stderr %q", code(r.err), r.stderr)
		}
	})
	t.Run("nothing listening fails", func(t *testing.T) {
		srv, _ := healthServer(t, nil)
		path := writeHealthConfig(t, srv, "")
		srv.Close()
		if r := runCLI(t, nil, "--config", path, "healthcheck"); code(r.err) != 1 {
			t.Fatalf("healthcheck with no server: code %d", code(r.err))
		}
	})
}
