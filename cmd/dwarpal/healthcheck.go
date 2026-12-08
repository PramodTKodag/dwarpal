package main

// This file holds Dwarpal's only HTTP client: a loopback GET of /healthz for container health
// checks. .golangci.yml exempts this one file from the outbound-network ban.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
)

const (
	healthTimeout = 5 * time.Second
	// maxHealthHeaderBytes bounds the response headers the probe reads; a real /healthz sends a few hundred.
	maxHealthHeaderBytes = 16 << 10
)

var errNoServerName = errors.New("tls.cert_file has no DNS name and no 127.0.0.1 address")

func newHealthcheckCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "healthcheck",
		Short: "Exit 0 when the local dwarpal serve answers /healthz, else 1",
		Long: "Probes /healthz on the loopback form of listen. With TLS it verifies the server " +
			"certificate against tls.cert_file; it never skips verification.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return singleLine(runHealthcheck(cmd.Context(), g))
		},
	}
}

func runHealthcheck(ctx context.Context, g *globals) error {
	cfg, err := g.loadConfig()
	if err != nil {
		return err
	}
	target, err := newHealthTarget(cfg)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	if err := target.probe(ctx); err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	return nil
}

// singleLineError keeps the wrapped chain but prints on one line: the container runtime stores the
// health output, and config validation joins several errors with newlines.
type singleLineError struct{ err error }

func (e singleLineError) Error() string {
	var parts []string
	for line := range strings.SplitSeq(e.err.Error(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, "; ")
}

func (e singleLineError) Unwrap() error { return e.err }

func singleLine(err error) error {
	if err == nil {
		return nil
	}
	return singleLineError{err}
}

// healthTarget is the loopback URL of /healthz and, with TLS, the verifying client config.
type healthTarget struct {
	url string
	tls *tls.Config
}

func newHealthTarget(cfg config.Config) (healthTarget, error) {
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return healthTarget{}, fmt.Errorf("listen %q: %w", cfg.Listen, err)
	}
	if err := checkPort(port); err != nil {
		return healthTarget{}, fmt.Errorf("listen %q: %w", cfg.Listen, err)
	}
	host, err = loopbackHost(host)
	if err != nil {
		return healthTarget{}, err
	}
	addr := net.JoinHostPort(host, port)
	if cfg.TLS.CertFile == "" {
		return healthTarget{url: "http://" + addr + ingest.HealthPath}, nil
	}
	tlsConfig, err := verifyingTLSConfig(cfg.TLS.CertFile)
	if err != nil {
		return healthTarget{}, err
	}
	return healthTarget{url: "https://" + addr + ingest.HealthPath, tls: tlsConfig}, nil
}

// checkPort wants a literal port in 1-65535: an empty, zero or named port would send the probe to
// a different service than the one serve bound.
func checkPort(port string) error {
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return errors.New("port must be a number from 1 to 65535")
	}
	return nil
}

// loopbackHost maps the listen host to the literal address the probe dials, never a name: wildcard
// hosts and "localhost" become 127.0.0.1 (serve binds that literal for "localhost" on plain HTTP, and
// a "::" listener is dual-stack or IPv4-only), and 127.0.0.1 and ::1 stay. Any other host is refused,
// so the probe never leaves the machine.
func loopbackHost(host string) (string, error) {
	switch host {
	case "", "0.0.0.0", "::", "localhost":
		return "127.0.0.1", nil
	case "127.0.0.1", "::1":
		return host, nil
	default:
		return "", fmt.Errorf("listen host %q is neither a wildcard nor loopback; healthcheck probes loopback only", host)
	}
}

// verifyingTLSConfig trusts the certificates in the server's own cert file and names the server
// by the leaf certificate's loopback identity, so verification is real.
func verifyingTLSConfig(certFile string) (*tls.Config, error) {
	raw, err := os.ReadFile(certFile) //nolint:gosec // G304: the operator chooses the cert path
	if err != nil {
		return nil, fmt.Errorf("read tls.cert_file: %w", err)
	}
	pool := x509.NewCertPool()
	var leaf *x509.Certificate
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse tls.cert_file: %w", err)
		}
		if leaf == nil {
			leaf = cert
		}
		pool.AddCert(cert)
	}
	if leaf == nil {
		return nil, errors.New("tls.cert_file holds no PEM certificate")
	}
	name, err := serverName(leaf)
	if err != nil {
		return nil, err
	}
	return &tls.Config{RootCAs: pool, ServerName: name, MinVersion: tls.VersionTLS12}, nil
}

// serverName prefers 127.0.0.1, then localhost, then the first DNS name in the certificate.
func serverName(leaf *x509.Certificate) (string, error) {
	if slices.ContainsFunc(leaf.IPAddresses, func(ip net.IP) bool { return ip.Equal(net.IPv4(127, 0, 0, 1)) }) {
		return "127.0.0.1", nil
	}
	if slices.Contains(leaf.DNSNames, "localhost") {
		return "localhost", nil
	}
	if len(leaf.DNSNames) > 0 {
		return leaf.DNSNames[0], nil
	}
	return "", errNoServerName
}

// newHealthClient builds the probe client. The transport leaves Proxy nil, so HTTP_PROXY and
// HTTPS_PROXY are ignored, and keeps no connections; redirects are never followed and there is no
// cookie jar, so nothing stored can ride along.
func newHealthClient(tlsConfig *tls.Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:        tlsConfig,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: maxHealthHeaderBytes,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// probe GETs the health URL and wants 200. It never reads the body: only the status decides, so a
// hostile or stalled body cannot delay or change the verdict.
func (t healthTarget) probe(ctx context.Context) error {
	client := newHealthClient(t.tls)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.url, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err // the message already names the URL
		}
		return fmt.Errorf("GET %s: %w", t.url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", t.url, resp.StatusCode)
	}
	return nil
}
