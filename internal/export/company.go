package export

import (
	"bytes"
	"encoding/json"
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

// EnvOTLPHeaders is the static OTLP headers variable; it carries the ingest token.
const EnvOTLPHeaders = "OTEL_EXPORTER_OTLP_HEADERS"

const (
	ingestTokenHead = "dwp_"
	managedOnlyKey  = "allowManagedPermissionRulesOnly"
)

// Warnings returned by CompanySettings. The last two apply to every export, company file or not.
const (
	warnManagedOnly = "The existing company file sets allowManagedPermissionRulesOnly, so Claude Code " +
		"ignores every rule in repo .claude/settings.json files. Dwarpal kept the setting; remove it " +
		"if repo rules should apply."
	warnNoIngestToken = "No ingest token was given, so the company file has no " + EnvOTLPHeaders +
		". A solo setup does not need it: the client helper sends the token. For a team export, add " +
		EnvOTLPHeaders + "=Authorization=Bearer <token> before deploying, or re-run with --ingest-token-file."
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

// EnvVar is one settings key and its string value.
type EnvVar struct{ Name, Value string }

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
	warnings = append(warnings, warnServerManaged)
	warnings = append(warnings, AlwaysWarnings()...)
	out, err = encode(root)
	if err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	return out, warnings, nil
}

// AlwaysWarnings are the warnings every export carries, last in the list: they concern the
// repo rules as much as the company file, so an export without the company file keeps them.
func AlwaysWarnings() []string {
	return []string{warnNotSecurityBoundary, warnRepoRoot}
}

func validateTelemetry(t Telemetry) error {
	if t.Endpoint == "" {
		return ErrNoEndpoint
	}
	if t.IngestToken != "" && !ValidIngestToken(t.IngestToken) {
		return ErrInvalidIngestToken
	}
	return nil
}

// ValidIngestToken accepts "dwp_" followed by base64url characters, the form token create
// prints. Anything else (whitespace, ',', '=', control or non-ASCII runes) could corrupt or
// extend the OTLP headers list.
func ValidIngestToken(token string) bool {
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
	for _, c := range setStrings(env, TelemetryEnv(t)) {
		if c.Replaced {
			warnings = append(warnings, fmt.Sprintf(
				"The existing company file set %s to a different value; Dwarpal replaced it.", c.Key))
		}
	}
	root.set("env", env)
	for _, key := range presentKeys(env, logsOverrideKeys) {
		warnings = append(warnings, fmt.Sprintf("The existing company file sets %s, which overrides "+
			"the setting Dwarpal writes; remove it or telemetry will not reach Dwarpal.", key))
	}
	if _, ok := env.get(EnvOTLPHeaders); !ok {
		warnings = append(warnings, warnNoIngestToken)
	}
	return warnings, nil
}

// TelemetryEnv lists the variables Claude Code needs to send tool-call events, in output order.
func TelemetryEnv(t Telemetry) []EnvVar {
	vars := []EnvVar{
		{"CLAUDE_CODE_ENABLE_TELEMETRY", "1"},
		{"OTEL_LOGS_EXPORTER", "otlp"},
		{"OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf"},
		{"OTEL_EXPORTER_OTLP_ENDPOINT", t.Endpoint},
		{"OTEL_LOG_TOOL_DETAILS", "1"},
		{"OTEL_METRICS_INCLUDE_REPOSITORY", "true"},
	}
	if t.IngestToken != "" {
		vars = append(vars, EnvVar{EnvOTLPHeaders, "Authorization=Bearer " + t.IngestToken})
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
// variable TelemetryEnv writes except OTEL_EXPORTER_OTLP_HEADERS, which carries the token.
func isPublicEnv(name string) bool {
	switch name {
	case "CLAUDE_CODE_ENABLE_TELEMETRY", "OTEL_LOGS_EXPORTER", "OTEL_EXPORTER_OTLP_PROTOCOL",
		"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_LOG_TOOL_DETAILS", "OTEL_METRICS_INCLUDE_REPOSITORY":
		return true
	}
	return false
}

// MaskEnvSecretsRaw is MaskEnvSecrets without re-encoding: each secret value under the top-level
// env is replaced by "***" where it stands and every other byte is kept, so a diff against it
// shows every change a rewrite makes on disk. nil or JSON-whitespace-only input is returned as
// is. Errors never carry a value.
func MaskEnvSecretsRaw(settings []byte) ([]byte, error) {
	if len(bytes.Trim(settings, jsonWhitespace)) == 0 {
		return settings, nil
	}
	root, err := parseObject(settings) // one parser decides what is valid
	if err != nil {
		return nil, fmt.Errorf("mask env: %w", err)
	}
	if _, err := childObject(root, "env"); err != nil {
		return nil, fmt.Errorf("mask env: %w", err)
	}
	spans, err := secretEnvSpans(settings)
	if err != nil {
		return nil, fmt.Errorf("mask env: %w", err)
	}
	return maskSpans(settings, spans), nil
}

// MaskTopLevelRaw replaces, in place, the value of each named top-level key with "***" and keeps
// every other byte, whatever type the value has. Callers use it for keys that hold a command or
// credential. nil or JSON-whitespace-only input is returned as is. Errors never carry a value.
func MaskTopLevelRaw(settings []byte, keys ...string) ([]byte, error) {
	if len(bytes.Trim(settings, jsonWhitespace)) == 0 {
		return settings, nil
	}
	if _, err := parseObject(settings); err != nil { // one parser decides what is valid
		return nil, fmt.Errorf("mask top-level keys: %w", err)
	}
	spans, err := topLevelValueSpans(settings, keys)
	if err != nil {
		return nil, fmt.Errorf("mask top-level keys: %w", err)
	}
	return maskSpans(settings, spans), nil
}

// MaskNestedCommandsRaw replaces, in place, the command values Claude Code runs from two nested
// places and keeps every other byte: statusLine.command and, for every event under hooks, each
// hooks.<Event>[].hooks[].command. No other nested shape is covered. A value of another shape than
// expected (a string where an object belongs, a missing key) is left alone. nil or
// JSON-whitespace-only input is returned as is. Errors never carry a value.
func MaskNestedCommandsRaw(settings []byte) ([]byte, error) {
	if len(bytes.Trim(settings, jsonWhitespace)) == 0 {
		return settings, nil
	}
	if _, err := parseObject(settings); err != nil { // one parser decides what is valid
		return nil, fmt.Errorf("mask nested commands: %w", err)
	}
	statusLine, err := walkSpans(settings, member("statusLine"), member("command"))
	if err != nil {
		return nil, fmt.Errorf("mask nested commands: %w", err)
	}
	hooks, err := walkSpans(settings, member("hooks"), eachMember(), eachElement(), member("hooks"), eachElement(), member("command"))
	if err != nil {
		return nil, fmt.Errorf("mask nested commands: %w", err)
	}
	spans := append(statusLine, hooks...)
	slices.SortFunc(spans, func(a, b [2]int) int { return a[0] - b[0] }) // maskSpans needs file order
	return maskSpans(settings, spans), nil
}

// spanStep maps the byte range of one value to the byte ranges of its children it selects.
// Values of another shape select nothing.
type spanStep func(data []byte, from [2]int) ([][2]int, error)

// walkSpans follows steps from the top-level object of data and returns the ranges it reaches.
// data has passed parseObject.
func walkSpans(data []byte, steps ...spanStep) ([][2]int, error) {
	spans := [][2]int{{0, len(data)}}
	for _, step := range steps {
		var next [][2]int
		for _, sp := range spans {
			found, err := step(data, sp)
			if err != nil {
				return nil, err
			}
			next = append(next, found...)
		}
		spans = next
	}
	return spans, nil
}

// member selects the value of key in an object.
func member(key string) spanStep { return members(func(k string) bool { return k == key }) }

// eachMember selects every value of an object.
func eachMember() spanStep { return members(func(string) bool { return true }) }

func members(match func(key string) bool) spanStep {
	return func(data []byte, from [2]int) ([][2]int, error) {
		dec, ok := openContainer(data, from, '{')
		if !ok {
			return nil, nil
		}
		var spans [][2]int
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, syntaxError(dec)
			}
			var value json.RawMessage
			if err := dec.Decode(&value); err != nil {
				return nil, syntaxError(dec)
			}
			if key, _ := keyTok.(string); match(key) {
				end := from[0] + int(dec.InputOffset())
				spans = append(spans, [2]int{end - len(value), end})
			}
		}
		return spans, nil
	}
}

// eachElement selects every element of an array.
func eachElement() spanStep {
	return func(data []byte, from [2]int) ([][2]int, error) {
		dec, ok := openContainer(data, from, '[')
		if !ok {
			return nil, nil
		}
		var spans [][2]int
		for dec.More() {
			var value json.RawMessage
			if err := dec.Decode(&value); err != nil {
				return nil, syntaxError(dec)
			}
			end := from[0] + int(dec.InputOffset())
			spans = append(spans, [2]int{end - len(value), end})
		}
		return spans, nil
	}
}

// openContainer returns a decoder positioned inside the value at from, when that value starts
// with open ('{' or '['). Offsets the decoder reports are relative to from[0].
func openContainer(data []byte, from [2]int, open byte) (*json.Decoder, bool) {
	value := data[from[0]:from[1]]
	if first := bytes.TrimLeft(value, jsonWhitespace); len(first) == 0 || first[0] != open {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(value))
	if _, err := dec.Token(); err != nil { // the opening delimiter
		return nil, false
	}
	return dec, true
}

// maskSpans replaces each byte range of settings, in order, with the masked value.
func maskSpans(settings []byte, spans [][2]int) []byte {
	out := make([]byte, 0, len(settings))
	last := 0
	for _, sp := range spans {
		out = append(out, settings[last:sp[0]]...)
		out = append(out, `"`+maskedValue+`"`...)
		last = sp[1]
	}
	return append(out, settings[last:]...)
}

// topLevelValueSpans returns the byte ranges [start, end) of the top-level values whose key is in
// keys. data has passed parseObject, so it is one object without duplicate keys.
func topLevelValueSpans(data []byte, keys []string) ([][2]int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil { // '{'
		return nil, syntaxError(dec)
	}
	var spans [][2]int
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, syntaxError(dec)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, syntaxError(dec)
		}
		if key, _ := keyTok.(string); slices.Contains(keys, key) {
			end := int(dec.InputOffset())
			spans = append(spans, [2]int{end - len(value), end})
		}
	}
	return spans, nil
}

// secretEnvSpans returns the byte ranges [start, end) of the top-level env values isPublicEnv
// does not name. data has passed parseObject, so env, if present, is an object.
func secretEnvSpans(data []byte) ([][2]int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil { // '{'
		return nil, syntaxError(dec)
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, syntaxError(dec)
		}
		if key == "env" {
			return envValueSpans(dec)
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, syntaxError(dec)
		}
	}
	return nil, nil
}

// envValueSpans reads the env object at dec. A decoded RawMessage holds the value's exact bytes
// and InputOffset then points just past them, so the span is [offset-len, offset).
func envValueSpans(dec *json.Decoder) ([][2]int, error) {
	if _, err := dec.Token(); err != nil { // '{'
		return nil, syntaxError(dec)
	}
	var spans [][2]int
	for dec.More() {
		nameTok, err := dec.Token()
		if err != nil {
			return nil, syntaxError(dec)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, syntaxError(dec)
		}
		if name, _ := nameTok.(string); !isPublicEnv(name) {
			end := int(dec.InputOffset())
			spans = append(spans, [2]int{end - len(value), end})
		}
	}
	return spans, nil
}
