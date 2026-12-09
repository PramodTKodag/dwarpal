package export

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// Telemetry is what laptops need to send tool-call telemetry to the Dwarpal server.
type Telemetry struct {
	Endpoint    string // config.PublicURL
	IngestToken string // "" → no OTEL_EXPORTER_OTLP_HEADERS; report says to add it
}

// ErrNoEndpoint means config.PublicURL is empty, so laptops would not know where to send telemetry.
var ErrNoEndpoint = errors.New("telemetry endpoint is empty; set public_url in the config")

// ErrInvalidIngestToken keeps the token out of the message. Only "dwp_" plus base64url
// characters is accepted, so the token cannot add entries to the OTLP headers list.
var ErrInvalidIngestToken = errors.New("ingest token must be dwp_ followed by letters, digits, '-' or '_'")

const (
	envOTLPHeaders  = "OTEL_EXPORTER_OTLP_HEADERS"
	ingestTokenHead = "dwp_"
	managedOnlyKey  = "allowManagedPermissionRulesOnly"
)

// Warnings returned by CompanySettings. The last three apply to every export.
const (
	warnManagedOnly = "The existing company file sets allowManagedPermissionRulesOnly, so Claude Code " +
		"ignores every rule in repo .claude/settings.json files. Dwarpal kept the setting; remove it " +
		"if repo rules should apply."
	warnNoIngestToken = "No ingest token was given, so the company file has no " + envOTLPHeaders +
		". Add " + envOTLPHeaders + "=Authorization=Bearer <token> before deploying, or re-run " +
		"export with --ingest-token-file."
	warnServerManaged = "Server-managed settings outrank MDM and file-based managed settings. Where " +
		"server-managed settings are in use, Claude Code ignores this file; ship the same content " +
		"through the channel already in use."
	warnNotSecurityBoundary = "Claude Code permission rules for Bash, Read and Edit are not a security " +
		"boundary. Pair them with Claude Code sandboxing."
	warnRepoRoot = "Repo rules in .claude/settings.json apply only when a Claude Code session starts " +
		"at the repository root."
)

// logsOverrideKeys are the logs-specific OTLP settings. Claude Code gives them precedence over
// the general OTEL_EXPORTER_OTLP_* settings Dwarpal writes.
var logsOverrideKeys = []string{
	"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_LOGS_HEADERS",
	"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL",
}

type envVar struct{ name, value string }

// CompanySettings merges floor + deny into existing managed settings and sets the telemetry env.
// Returns ErrManagedOnly-style warning text if existing sets allowManagedPermissionRulesOnly.
// It never sets allowManagedPermissionRulesOnly itself. Warnings name keys, never values.
func CompanySettings(existing []byte, floor rules.Set, deny []denylist.Entry, t Telemetry) (out []byte, warnings []string, err error) {
	if err := validateTelemetry(t); err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	root, err := parseObject(existing)
	if err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	if setsManagedOnly(root) {
		warnings = append(warnings, warnManagedOnly)
	}
	if err := mergePermissions(root, companyRules(floor, deny)); err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	envWarnings, err := setTelemetryEnv(root, t)
	if err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	warnings = append(warnings, envWarnings...)
	warnings = append(warnings, warnServerManaged, warnNotSecurityBoundary, warnRepoRoot)
	out, err = encode(root)
	if err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	return out, warnings, nil
}

func validateTelemetry(t Telemetry) error {
	if t.Endpoint == "" {
		return ErrNoEndpoint
	}
	if t.IngestToken != "" && !validIngestToken(t.IngestToken) {
		return ErrInvalidIngestToken
	}
	return nil
}

// validIngestToken accepts "dwp_" followed by base64url characters, the form token create
// prints. Anything else (whitespace, ',', '=', control or non-ASCII runes) could corrupt or
// extend the OTLP headers list.
func validIngestToken(token string) bool {
	body, ok := strings.CutPrefix(token, ingestTokenHead)
	return ok && body != "" && !strings.ContainsFunc(body, func(r rune) bool { return !isBase64URLRune(r) })
}

func isBase64URLRune(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_'
}

// setsManagedOnly reports whether the existing file may turn on allowManagedPermissionRulesOnly.
// Only an explicit false is harmless; any other value is kept and warned about.
func setsManagedOnly(root *object) bool {
	v, ok := root.get(managedOnlyKey)
	return ok && v != false
}

// companyRules is the floor plus every deny-list entry in permissions.deny.
func companyRules(floor rules.Set, deny []denylist.Entry) rules.Set {
	add := rules.Set{
		Allow: floor.Allow,
		Ask:   floor.Ask,
		Deny:  slices.Clone(floor.Deny),
	}
	for _, e := range deny {
		add.Deny = append(add.Deny, e.Rule)
	}
	return add
}

// setTelemetryEnv writes the telemetry variables into env, keeping every other env key, and
// returns warnings for replaced values, logs-specific settings left in place that override
// them, and a missing headers variable.
func setTelemetryEnv(root *object, t Telemetry) ([]string, error) {
	env, err := childObject(root, "env")
	if err != nil {
		return nil, err
	}
	var warnings []string
	for _, v := range telemetryEnv(t) {
		if old, ok := env.get(v.name); ok && old != v.value {
			warnings = append(warnings, fmt.Sprintf(
				"The existing company file set %s to a different value; Dwarpal replaced it.", v.name))
		}
		env.set(v.name, v.value)
	}
	root.set("env", env)
	for _, key := range logsOverrideKeys {
		if _, ok := env.get(key); ok {
			warnings = append(warnings, fmt.Sprintf("The existing company file sets %s, which overrides "+
				"the setting Dwarpal writes; remove it or telemetry will not reach Dwarpal.", key))
		}
	}
	if _, ok := env.get(envOTLPHeaders); !ok {
		warnings = append(warnings, warnNoIngestToken)
	}
	return warnings, nil
}

// telemetryEnv lists the variables Claude Code needs to send tool-call events, in output order.
func telemetryEnv(t Telemetry) []envVar {
	vars := []envVar{
		{"CLAUDE_CODE_ENABLE_TELEMETRY", "1"},
		{"OTEL_LOGS_EXPORTER", "otlp"},
		{"OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf"},
		{"OTEL_EXPORTER_OTLP_ENDPOINT", t.Endpoint},
		{"OTEL_LOG_TOOL_DETAILS", "1"},
		{"OTEL_METRICS_INCLUDE_REPOSITORY", "true"},
	}
	if t.IngestToken != "" {
		vars = append(vars, envVar{envOTLPHeaders, "Authorization=Bearer " + t.IngestToken})
	}
	return vars
}

// maskedValue replaces every secret env value MaskEnvSecrets hides.
const maskedValue = "***"

// MaskEnvSecrets returns settings re-encoded with every env value replaced by "***", except the
// telemetry variables CompanySettings writes that hold no secret. The ingest token header and
// any other company env value (a proxy URL with credentials, an API key) are masked, because
// diff.patch is pasted into pull requests and chats. nil or JSON-whitespace-only input is
// returned as is, so an absent file stays absent in the diff. Errors never carry a value.
func MaskEnvSecrets(settings []byte) ([]byte, error) {
	if len(bytes.Trim(settings, jsonWhitespace)) == 0 {
		return settings, nil
	}
	root, err := parseObject(settings)
	if err != nil {
		return nil, fmt.Errorf("mask env: %w", err)
	}
	if _, ok := root.get("env"); ok {
		env, err := childObject(root, "env")
		if err != nil {
			return nil, fmt.Errorf("mask env: %w", err)
		}
		for _, name := range env.keys {
			if !isPublicEnv(name) {
				env.set(name, maskedValue)
			}
		}
	}
	out, err := encode(root)
	if err != nil {
		return nil, fmt.Errorf("mask env: %w", err)
	}
	return out, nil
}

// isPublicEnv reports whether name is a telemetry variable whose value is not a secret: every
// variable telemetryEnv writes except OTEL_EXPORTER_OTLP_HEADERS, which carries the token.
func isPublicEnv(name string) bool {
	switch name {
	case "CLAUDE_CODE_ENABLE_TELEMETRY", "OTEL_LOGS_EXPORTER", "OTEL_EXPORTER_OTLP_PROTOCOL",
		"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_LOG_TOOL_DETAILS", "OTEL_METRICS_INCLUDE_REPOSITORY":
		return true
	}
	return false
}
