package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dwarpal.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAppliesDefaults(t *testing.T) {
	path := writeConfig(t, "listen: 127.0.0.1:4318\ndata_dir: /var/lib/dwarpal\n")
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Defaults()
	want.Listen = "127.0.0.1:4318"
	want.DataDir = "/var/lib/dwarpal"
	want.PublicURL = "http://127.0.0.1:4318"
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Load mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadFullFile(t *testing.T) {
	path := writeConfig(t, `
listen: ":8443"
public_url: https://dwarpal.acme.internal:8443
tls:
  cert_file: /etc/dwarpal/tls.crt
  key_file: /etc/dwarpal/tls.key
data_dir: /var/lib/dwarpal
retention_days: 60
learn:
  window_days: 14
  min_developers: 2
  min_calls: 5
  min_files_for_dir_glob: 4
  company_floor_min_repos: 2
deny_list:
  extra_file: /etc/dwarpal/deny.yaml
  disable:
    - rule: "Bash(git push --force *)"
      reason: "release bot force-pushes tags"
`)
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		Listen:        ":8443",
		PublicURL:     "https://dwarpal.acme.internal:8443",
		TLS:           TLS{CertFile: "/etc/dwarpal/tls.crt", KeyFile: "/etc/dwarpal/tls.key"},
		DataDir:       "/var/lib/dwarpal",
		RetentionDays: 60,
		Learn:         Learn{WindowDays: 14, MinDevelopers: 2, MinCalls: 5, MinFilesForDirGlob: 4, CompanyFloorMinRepos: 2},
		DenyList: DenyList{
			ExtraFile: "/etc/dwarpal/deny.yaml",
			Disable:   []DisabledBuiltin{{Rule: "Bash(git push --force *)", Reason: "release bot force-pushes tags"}},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Load mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	path := writeConfig(t, "listen: 127.0.0.1:4318\ndata_dir: /d\nretention: 5\n")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "retention") {
		t.Fatalf("Load err = %v, want unknown-key error naming retention", err)
	}
}

func TestLoadRejectsInvalidConfig(t *testing.T) {
	path := writeConfig(t, "listen: \":4318\"\ndata_dir: /d\n")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "plain HTTP is allowed only on") {
		t.Fatalf("Load err = %v, want validation error about plain HTTP", err)
	}
}

func TestLoadDocuments(t *testing.T) {
	const doc = "listen: 127.0.0.1:4318\ndata_dir: /d\n"
	tests := []struct {
		name    string
		body    string
		wantErr string // "" means valid
	}{
		{"single document", doc, ""},
		{"leading document marker", "---\n" + doc, ""},
		{"trailing marker with nothing after", doc + "---\n", "single YAML document"},
		{"second document", doc + "---\nlisten: 0.0.0.0:4318\n", "single YAML document"},
		{"second document with secret", doc + "---\npublic_url: https://svc:s3cret@h\n", "single YAML document"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tt.body))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Load err = %v, want containing %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), "s3cret") {
				t.Fatalf("Load error leaks file content: %v", err)
			}
		})
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("Load of missing file: want error")
	}
}

func TestValidate(t *testing.T) {
	valid := func() Config {
		c := Defaults()
		c.Listen = "127.0.0.1:4318"
		c.DataDir = "/d"
		return c
	}
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string // "" means valid
	}{
		{"loopback plain http", func(*Config) {}, ""},
		{"ipv6 loopback", func(c *Config) { c.Listen = "[::1]:4318" }, ""},
		{"localhost", func(c *Config) { c.Listen = "localhost:4318" }, ""},
		{"tls on all interfaces", func(c *Config) {
			c.Listen = ":4318"
			c.TLS = TLS{CertFile: "c", KeyFile: "k"}
		}, ""},
		{"plain http on all interfaces", func(c *Config) { c.Listen = ":4318" }, "plain HTTP is allowed only on"},
		{"plain http on lan ip", func(c *Config) { c.Listen = "10.0.0.5:4318" }, "plain HTTP is allowed only on"},
		{"cert without key", func(c *Config) { c.TLS.CertFile = "c" }, "must be set together"},
		{"bad listen", func(c *Config) { c.Listen = "4318" }, "listen"},
		{"missing data dir", func(c *Config) { c.DataDir = "" }, "data_dir is required"},
		{"zero retention", func(c *Config) { c.RetentionDays = 0 }, "retention_days"},
		{"min developers zero", func(c *Config) { c.Learn.MinDevelopers = 0 }, "learn.min_developers"},
		{"dir glob one", func(c *Config) { c.Learn.MinFilesForDirGlob = 1 }, "learn.min_files_for_dir_glob"},
		{"floor one repo", func(c *Config) { c.Learn.CompanyFloorMinRepos = 1 }, "learn.company_floor_min_repos"},
		{"disable without reason", func(c *Config) {
			c.DenyList.Disable = []DisabledBuiltin{{Rule: "Bash(sudo *)"}}
		}, "reason is required"},
		{"https public url", func(c *Config) { c.PublicURL = "https://dwarpal.acme.internal" }, ""},
		{"http loopback public url", func(c *Config) { c.PublicURL = "http://127.0.0.1:4318" }, ""},
		{"http public url", func(c *Config) { c.PublicURL = "http://dwarpal.acme.internal" }, "must use https"},
		{"relative public url", func(c *Config) { c.PublicURL = "dwarpal.acme.internal" }, "not an absolute URL"},

		// Bypass attempts: only the literal loopback hosts may serve plain HTTP.
		{"listen loopback prefix of attacker host", func(c *Config) { c.Listen = "127.0.0.1.evil.com:4318" }, "plain HTTP is allowed only on"},
		{"listen localhost prefix of attacker host", func(c *Config) { c.Listen = "localhost.evil.com:4318" }, "plain HTTP is allowed only on"},
		{"listen unspecified ipv4", func(c *Config) { c.Listen = "0.0.0.0:4318" }, "plain HTTP is allowed only on"},
		{"listen unspecified ipv6", func(c *Config) { c.Listen = "[::]:4318" }, "plain HTTP is allowed only on"},
		{"listen other 127 address", func(c *Config) { c.Listen = "127.0.0.2:4318" }, "plain HTTP is allowed only on"},
		{"listen ipv4-mapped loopback", func(c *Config) { c.Listen = "[::ffff:127.0.0.1]:4318" }, "plain HTTP is allowed only on"},
		{"listen long form ipv6 loopback", func(c *Config) { c.Listen = "[0:0:0:0:0:0:0:1]:4318" }, "plain HTTP is allowed only on"},
		{"listen empty", func(c *Config) { c.Listen = "" }, "listen"},
		{"key without cert", func(c *Config) { c.TLS.KeyFile = "k" }, "must be set together"},

		// Bypass attempts on public_url.
		{"http public url loopback prefix of attacker host", func(c *Config) { c.PublicURL = "http://127.0.0.1.evil.com" }, "must use https"},
		{"http public url localhost suffix", func(c *Config) { c.PublicURL = "http://localhost.evil.com" }, "must use https"},
		{"http public url userinfo spoofs loopback", func(c *Config) { c.PublicURL = "http://127.0.0.1@evil.com" }, "credentials"},
		{"public url with password", func(c *Config) { c.PublicURL = "https://svc:s3cret@dwarpal.acme.internal" }, "credentials"},
		{"public url with username only", func(c *Config) { c.PublicURL = "https://svc@dwarpal.acme.internal" }, "credentials"},
		{"public url empty host with port", func(c *Config) { c.PublicURL = "https://:443" }, "not an absolute URL"},
		{"public url ftp scheme", func(c *Config) { c.PublicURL = "ftp://dwarpal.acme.internal" }, "must use https"},
		{"public url file scheme", func(c *Config) { c.PublicURL = "file:///etc/passwd" }, "not an absolute URL"},
		{"public url javascript scheme", func(c *Config) { c.PublicURL = "javascript://dwarpal.acme.internal" }, "must use https"},
		{"public url scheme only", func(c *Config) { c.PublicURL = "https://" }, "not an absolute URL"},
		{"public url unparsable", func(c *Config) { c.PublicURL = "https://[::1" }, "not an absolute URL"},
		{"public url with query", func(c *Config) { c.PublicURL = "https://h.acme.internal/p?x=1" }, "query or fragment"},
		{"public url with fragment", func(c *Config) { c.PublicURL = "https://h.acme.internal/p#f" }, "query or fragment"},
		{"public url with empty query", func(c *Config) { c.PublicURL = "https://h.acme.internal/p?" }, "query or fragment"},
		{"public url with empty fragment", func(c *Config) { c.PublicURL = "https://h.acme.internal/p#" }, "query or fragment"},
		{"public url with path", func(c *Config) { c.PublicURL = "https://h.acme.internal:8443/otlp" }, ""},
		{"public url with trailing slash", func(c *Config) { c.PublicURL = "https://h.acme.internal/" }, ""},
		{"http public url ipv6 loopback", func(c *Config) { c.PublicURL = "http://[::1]:4318" }, ""},
		{"http public url unspecified", func(c *Config) { c.PublicURL = "http://0.0.0.0:4318" }, "must use https"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := valid()
			tt.mutate(&c)
			err := c.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Validate err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateErrorsNeverEchoPublicURL(t *testing.T) {
	for _, raw := range []string{
		"https://svc:s3cret@dwarpal.acme.internal",
		"http://svc:s3cret@dwarpal.acme.internal",
		"svc:s3cret@dwarpal.acme.internal",
		"https://dwarpal.acme.internal/p?token=s3cret",
		"https://dwarpal.acme.internal/p#s3cret",
	} {
		c := Defaults()
		c.Listen = "127.0.0.1:4318"
		c.DataDir = "/d"
		c.PublicURL = raw
		err := c.Validate()
		if err == nil {
			t.Fatalf("Validate(%q): want error", raw)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Fatalf("Validate error leaks credentials: %v", err)
		}
	}
}

func TestDefaultsBoot(t *testing.T) {
	c := Defaults()
	if c.Listen != "127.0.0.1:4318" {
		t.Fatalf("default listen = %q, want 127.0.0.1:4318", c.Listen)
	}
	c.DataDir = "/var/lib/dwarpal"
	if err := c.Validate(); err != nil {
		t.Fatalf("a default config must validate: %v", err)
	}
}

func TestLoadDerivesPublicURLOnPlainLoopback(t *testing.T) {
	tests := []struct{ name, listen, want string }{
		{"default listen", "", "http://127.0.0.1:4318"},
		{"ipv4", "127.0.0.1:9000", "http://127.0.0.1:9000"},
		{"localhost is bound as 127.0.0.1", "localhost:4318", "http://127.0.0.1:4318"},
		{"ipv6", "[::1]:4318", "http://[::1]:4318"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := "data_dir: /var/lib/dwarpal\n"
			if tt.listen != "" {
				body += "listen: \"" + tt.listen + "\"\n"
			}
			got, err := Load(writeConfig(t, body))
			if err != nil {
				t.Fatal(err)
			}
			if got.PublicURL != tt.want {
				t.Fatalf("PublicURL = %q, want %q", got.PublicURL, tt.want)
			}
		})
	}
}

func TestLoadDerivesNothingForPortZero(t *testing.T) {
	got, err := Load(writeConfig(t, "listen: 127.0.0.1:0\ndata_dir: /d\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "" {
		t.Fatalf("PublicURL = %q, want empty: port 0 is chosen at bind time", got.PublicURL)
	}
}

func TestLoadKeepsExplicitPublicURL(t *testing.T) {
	got, err := Load(writeConfig(t, "listen: 127.0.0.1:4318\npublic_url: http://localhost:4318\ndata_dir: /d\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "http://localhost:4318" {
		t.Fatalf("PublicURL = %q, want the configured value", got.PublicURL)
	}
}

func TestLoadNeverDerivesPublicURLWithTLS(t *testing.T) {
	got, err := Load(writeConfig(t, "listen: \":8443\"\ntls:\n  cert_file: /c\n  key_file: /k\ndata_dir: /d\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "" {
		t.Fatalf("PublicURL = %q, want empty: a TLS server names itself", got.PublicURL)
	}
}

func TestSoloYAMLLoadsAsSoloConfig(t *testing.T) {
	dataDir := "/Users/a b/Library/Application Support/dwarpal/data: #x"
	raw, err := SoloYAML(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(writeConfig(t, string(raw)))
	if err != nil {
		t.Fatalf("Load(SoloYAML): %v", err)
	}
	if cfg.Listen != "127.0.0.1:4318" || cfg.DataDir != dataDir || cfg.Learn.MinDevelopers != 1 || cfg.Learn.MinCalls != 3 ||
		cfg.TLS != (TLS{}) || cfg.PublicURL != "http://127.0.0.1:4318" {
		t.Fatalf("solo config = %+v", cfg)
	}
	if d := Defaults(); d.Learn.MinDevelopers != 3 || d.Learn.MinCalls != 10 {
		t.Fatal("built-in thresholds must stay strict")
	}
}
