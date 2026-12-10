package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

func TestWarnTLSWithoutPublicURL(t *testing.T) {
	const secretHost = "dwarpal.warn-test.invalid"
	tlsOn := config.TLS{CertFile: "/etc/dwarpal/tls/tls.crt", KeyFile: "/etc/dwarpal/tls/tls.key"}
	tests := []struct {
		name     string
		cfg      config.Config
		wantWarn bool
	}{
		{"tls without public_url", config.Config{TLS: tlsOn}, true},
		{"tls with public_url", config.Config{TLS: tlsOn, PublicURL: "https://" + secretHost}, false},
		{"plain http", config.Config{PublicURL: "http://127.0.0.1:4318"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			warnTLSWithoutPublicURL(tt.cfg, slog.New(slog.NewTextHandler(&buf, nil)))
			out := buf.String()
			if got := strings.Contains(out, "level=WARN"); got != tt.wantWarn {
				t.Fatalf("warn logged = %v, want %v:\n%s", got, tt.wantWarn, out)
			}
			if tt.wantWarn && (strings.Count(out, "\n") != 1 || !strings.Contains(out, "421")) {
				t.Errorf("want one warning that names the 421 refusal:\n%s", out)
			}
			for _, leaked := range []string{secretHost, tlsOn.CertFile, tlsOn.KeyFile} {
				if strings.Contains(out, leaked) {
					t.Errorf("log leaks a config value:\n%s", out)
				}
			}
		})
	}
}
