package ingest

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

// teamConfig is a TLS config with the given public_url. (server.go already has a
// tlsConfigFor, so this helper has a different name.)
func teamConfig(publicURL string) config.Config {
	c := config.Defaults()
	c.Listen = ":4318"
	c.TLS = config.TLS{CertFile: "/c", KeyFile: "/k"}
	c.PublicURL = publicURL
	return c
}

func TestHandlerHostCheck(t *testing.T) {
	plain := config.Defaults()
	plainWithURL := config.Defaults()
	plainWithURL.PublicURL = "http://dwarpal.example.test:4318"
	team := teamConfig("https://dwarpal.example.test:8443")
	tests := []struct {
		name string
		cfg  config.Config
		host string
		want int
	}{
		{"ipv4 loopback", plain, "127.0.0.1:4318", http.StatusOK},
		{"port is ignored (published container port)", plain, "127.0.0.1:18443", http.StatusOK},
		{"no port", plain, "127.0.0.1", http.StatusOK},
		{"localhost", plain, "localhost:4318", http.StatusOK},
		{"case-insensitive", plain, "LocalHost:4318", http.StatusOK},
		{"ipv6 loopback", plain, "[::1]:4318", http.StatusOK},
		{"rebinding name", plain, "attacker.example:4318", http.StatusMisdirectedRequest},
		{"trailing dot", plain, "localhost.:4318", http.StatusMisdirectedRequest},
		{"empty", plain, "", http.StatusMisdirectedRequest},
		{"public_url host needs TLS", plainWithURL, "dwarpal.example.test:4318", http.StatusMisdirectedRequest},
		{"public_url host with TLS", team, "dwarpal.example.test:8443", http.StatusOK},
		{"public_url host, other port", team, "dwarpal.example.test", http.StatusOK},
		{"public_url lookalike", team, "dwarpal.example.test.attacker.example", http.StatusMisdirectedRequest},
		{"loopback still allowed with TLS", team, "127.0.0.1:8443", http.StatusOK},
		// docker-e2e: TLS, public_url https://localhost:<port>, probes and posts to https://127.0.0.1:<port>.
		{"docker-e2e pattern", teamConfig("https://localhost:18443"), "127.0.0.1:18443", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixtureFor(t, tt.cfg)
			req := httptest.NewRequest(http.MethodGet, HealthPath, nil)
			req.Host = tt.host
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("Host %q: status %d, want %d", tt.host, rec.Code, tt.want)
			}
		})
	}
}

func TestHandlerBadHostStopsBeforeAuthAndStore(t *testing.T) {
	f := newFixture(t)
	req := httptest.NewRequest(http.MethodPost, LogsPath, bytes.NewReader(readFixture(t)))
	req.Host = "attacker.example:4318"
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("status %d, want 421", rec.Code)
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("stored %d calls from a refused request", len(got))
	}
	if bytes.Contains(f.logs.Bytes(), []byte("attacker.example")) {
		t.Fatal("log echoes the request Host")
	}
}

func TestHandlerRefusesAnyOrigin(t *testing.T) {
	for _, origin := range []string{"http://127.0.0.1:4318", "null", "https://attacker.example", ""} {
		for _, target := range []string{HealthPath, LogsPath} {
			f := newFixture(t)
			req := newLoopbackRequest(http.MethodPost, target, bytes.NewReader(readFixture(t)))
			req.Header["Origin"] = []string{origin}
			req.Header.Set("Authorization", "Bearer "+testToken)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s with Origin %q: status %d, want 403", target, origin, rec.Code)
			}
			if got := f.calls(t); len(got) != 0 {
				t.Fatalf("stored %d calls from a browser request", len(got))
			}
		}
	}
}

func TestHandlerValidRequestPassesThrough(t *testing.T) {
	f := newFixture(t)
	if rec := f.post(t, testToken, "application/json", readFixture(t)); rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if len(f.calls(t)) == 0 {
		t.Fatal("valid request stored nothing")
	}
}
