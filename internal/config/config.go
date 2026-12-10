// Package config loads and validates dwarpal.yaml.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Config is the operator configuration in dwarpal.yaml.
type Config struct {
	Listen        string   `yaml:"listen"`         // default "127.0.0.1:4318"
	PublicURL     string   `yaml:"public_url"`     // URL laptops send to; derived from listen in plain loopback mode; required by export with TLS
	TLS           TLS      `yaml:"tls"`            // both files or neither
	DataDir       string   `yaml:"data_dir"`       // required
	RetentionDays int      `yaml:"retention_days"` // default 90, min 1
	Learn         Learn    `yaml:"learn"`
	DenyList      DenyList `yaml:"deny_list"`
}

// TLS holds the server certificate and key paths.
type TLS struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// Learn holds the learning thresholds.
type Learn struct {
	WindowDays           int `yaml:"window_days"`             // default 30
	MinDevelopers        int `yaml:"min_developers"`          // default 3, min 1
	MinCalls             int `yaml:"min_calls"`               // default 10, min 1
	MinFilesForDirGlob   int `yaml:"min_files_for_dir_glob"`  // default 5, min 2
	CompanyFloorMinRepos int `yaml:"company_floor_min_repos"` // default 3, min 2
}

// DenyList extends or trims the built-in deny list.
type DenyList struct {
	ExtraFile string            `yaml:"extra_file"`
	Disable   []DisabledBuiltin `yaml:"disable"`
}

// DisabledBuiltin turns off one built-in deny entry, with a mandatory reason.
type DisabledBuiltin struct {
	Rule   string `yaml:"rule"`
	Reason string `yaml:"reason"`
}

// Defaults returns a Config with every default applied and no required fields set.
func Defaults() Config {
	return Config{
		Listen:        "127.0.0.1:4318",
		RetentionDays: 90,
		Learn: Learn{
			WindowDays:           30,
			MinDevelopers:        3,
			MinCalls:             10,
			MinFilesForDirGlob:   5,
			CompanyFloorMinRepos: 3,
		},
	}
}

// SoloYAML renders the dwarpal.yaml that init writes for one developer: plain HTTP on loopback
// and learning thresholds one person can meet. The built-in defaults stay strict for teams.
func SoloYAML(dataDir string) ([]byte, error) {
	type learn struct {
		MinDevelopers int `yaml:"min_developers"`
		MinCalls      int `yaml:"min_calls"`
	}
	doc := struct {
		Listen  string `yaml:"listen"`
		DataDir string `yaml:"data_dir"`
		Learn   learn  `yaml:"learn"`
	}{Listen: "127.0.0.1:4318", DataDir: dataDir, Learn: learn{MinDevelopers: 1, MinCalls: 3}}
	body, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("solo config: %w", err)
	}
	return append([]byte("# Written by dwarpal init: one developer, this machine only.\n"), body...), nil
}

// Load reads YAML from path (unknown keys are errors), applies defaults and validates.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the operator chooses the config path
	if err != nil {
		return Config{}, fmt.Errorf("load config: %w", err)
	}
	cfg := Defaults()
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("load config %s: %w", path, err)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		// Not wrapped: the decoder error could quote file content.
		return Config{}, fmt.Errorf("load config %s: file must hold a single YAML document", path)
	}
	cfg.derivePublicURL()
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("load config %s: %w", path, err)
	}
	return cfg, nil
}

// derivePublicURL fills an empty public_url in plain loopback mode from listen, so a solo
// install needs none. "localhost" becomes 127.0.0.1 because that is what serve binds. With TLS
// the server's public name is unknowable here, so public_url stays empty and export asks for it.
func (c *Config) derivePublicURL() {
	if c.PublicURL != "" || c.TLS.CertFile != "" || c.TLS.KeyFile != "" {
		return
	}
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil || !IsLoopbackHost(host) {
		return // Validate reports the listen problem
	}
	if port == "0" {
		return // the kernel picks the port at bind time, so no URL can name it now
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	c.PublicURL = "http://" + net.JoinHostPort(host, port)
}

// Validate checks required fields, minimums and the TLS/loopback rule.
func (c Config) Validate() error {
	var errs []error
	if c.DataDir == "" {
		errs = append(errs, errors.New("data_dir is required"))
	}
	if c.RetentionDays < 1 {
		errs = append(errs, errors.New("retention_days must be at least 1"))
	}
	errs = append(errs, c.Learn.validate()...)
	errs = append(errs, c.DenyList.validate()...)
	errs = append(errs, c.validateTransport()...)
	return errors.Join(errs...)
}

func (l Learn) validate() []error {
	var errs []error
	minimums := []struct {
		name  string
		value int
		min   int
	}{
		{"learn.window_days", l.WindowDays, 1},
		{"learn.min_developers", l.MinDevelopers, 1},
		{"learn.min_calls", l.MinCalls, 1},
		{"learn.min_files_for_dir_glob", l.MinFilesForDirGlob, 2},
		{"learn.company_floor_min_repos", l.CompanyFloorMinRepos, 2},
	}
	for _, m := range minimums {
		if m.value < m.min {
			errs = append(errs, fmt.Errorf("%s must be at least %d", m.name, m.min))
		}
	}
	return errs
}

func (d DenyList) validate() []error {
	var errs []error
	for i, item := range d.Disable {
		if strings.TrimSpace(item.Rule) == "" {
			errs = append(errs, fmt.Errorf("deny_list.disable[%d].rule is required", i))
		}
		if strings.TrimSpace(item.Reason) == "" {
			errs = append(errs, fmt.Errorf("deny_list.disable[%d].reason is required", i))
		}
	}
	return errs
}

func (c Config) validateTransport() []error {
	var errs []error
	hasCert, hasKey := c.TLS.CertFile != "", c.TLS.KeyFile != ""
	if hasCert != hasKey {
		errs = append(errs, errors.New("tls.cert_file and tls.key_file must be set together"))
	}
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil {
		errs = append(errs, fmt.Errorf("listen %q: %w", c.Listen, err))
	} else if !hasCert && !hasKey && !IsLoopbackHost(host) {
		errs = append(errs, fmt.Errorf("listen %q: plain HTTP is allowed only on 127.0.0.1, ::1 or localhost; set tls.cert_file and tls.key_file", c.Listen))
	}
	if c.PublicURL != "" {
		errs = append(errs, validatePublicURL(c.PublicURL)...)
	}
	return errs
}

// validatePublicURL never echoes the value: it is written into managed settings
// and a mistyped one may carry credentials that must not reach logs.
func validatePublicURL(raw string) []error {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Hostname() == "":
		return []error{errors.New("public_url is not an absolute URL")}
	case strings.ContainsAny(raw, "?#"):
		return []error{errors.New("public_url must not contain a query or fragment")}
	case u.User != nil:
		return []error{errors.New("public_url must not contain credentials")}
	case u.Scheme == "https", u.Scheme == "http" && IsLoopbackHost(u.Hostname()):
		return nil
	default:
		return []error{errors.New("public_url must use https unless the host is loopback")}
	}
}

// IsLoopbackHost reports whether host is one of the literal loopback names.
func IsLoopbackHost(host string) bool {
	switch host {
	case "127.0.0.1", "::1", "localhost":
		return true
	default:
		return false
	}
}
