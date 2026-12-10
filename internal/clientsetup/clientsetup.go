// Package clientsetup plans the opt-in edit `dwarpal client setup` makes to the user's Claude Code
// settings: the telemetry env block and the otelHeadersHelper entry, nothing else. It is pure:
// bytes and values in, new bytes, a masked diff and a change list out.
package clientsetup

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/export"
)

// HelperKey is the settings key whose command Claude Code runs to get OTLP headers.
const HelperKey = "otelHeadersHelper"

// diffPath names the file in diff headers.
const diffPath = ".claude/settings.json"

// ErrNoHelperCommand means the caller gave no helper command.
var ErrNoHelperCommand = errors.New("helper command is empty")

// Input is what NewPlan needs. Existing is nil when the settings file does not exist.
type Input struct {
	Existing      []byte
	Endpoint      string // config.PublicURL
	HelperCommand string // see HelperCommand
}

// Plan is the edit. New equals Existing and Diff is "" when Changes is empty.
type Plan struct {
	New      []byte
	Diff     string
	Changes  []export.KeyChange
	Warnings []string // name keys, never values
}

// NewPlan merges the telemetry env and the helper entry into the existing settings.
func NewPlan(in Input) (Plan, error) {
	switch {
	case in.Endpoint == "":
		return Plan{}, export.ErrNoEndpoint
	case in.HelperCommand == "":
		return Plan{}, ErrNoHelperCommand
	}
	env := export.TelemetryEnv(export.Telemetry{Endpoint: in.Endpoint})
	top := []export.EnvVar{{Name: HelperKey, Value: in.HelperCommand}}
	out, changes, err := export.SetStringKeys(in.Existing, env, top)
	if err != nil {
		return Plan{}, fmt.Errorf("client setup plan: %w", err)
	}
	// A static OTEL_EXPORTER_OTLP_HEADERS is an override here: client setup sends the token
	// through the helper and never writes that key.
	overrides, err := export.EnvOverrides(out, export.EnvOTLPHeaders)
	if err != nil {
		return Plan{}, fmt.Errorf("client setup plan: %w", err)
	}
	p := Plan{New: out, Changes: changes}
	for _, key := range overrides {
		p.Warnings = append(p.Warnings, fmt.Sprintf(
			"env.%s is set and overrides what dwarpal configures; remove it so telemetry reaches dwarpal.", key))
	}
	if len(changes) > 0 {
		if p.Diff, err = MaskedDiff(in.Existing, out); err != nil {
			return Plan{}, fmt.Errorf("client setup plan: %w", err)
		}
	}
	return p, nil
}

// commandKeys are top-level settings keys whose values are commands that may embed credentials.
// A diff never shows them, so a neighbouring line cannot leak one. The nested commands
// statusLine.command and hooks.<Event>[].hooks[].command are masked the same way (maskSettings).
var commandKeys = []string{"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "gcpAuthRefresh"}

// MaskedDiff is a unified diff of two settings files as they are on disk. Every secret env value,
// every command key, the statusLine and hook commands and an old HelperKey value that the new file replaces is masked in place;
// the new HelperKey value is shown. old nil means the file is new.
func MaskedDiff(old, new []byte) (string, error) {
	oldKeys := commandKeys
	if !sameHelper(old, new) {
		oldKeys = append(slices.Clone(commandKeys), HelperKey)
	}
	oldMasked, err := maskSettings(old, oldKeys)
	if err != nil {
		return "", fmt.Errorf("masked diff: %w", err)
	}
	newMasked, err := maskSettings(new, commandKeys)
	if err != nil {
		return "", fmt.Errorf("masked diff: %w", err)
	}
	return export.UnifiedDiff(diffPath, oldMasked, newMasked), nil
}

// maskSettings masks the secret env values, the values of the given top-level keys and the nested
// commands export.MaskNestedCommandsRaw covers (statusLine.command and the hook commands).
func maskSettings(settings []byte, keys []string) ([]byte, error) {
	masked, err := export.MaskEnvSecretsRaw(settings)
	if err != nil {
		return nil, err
	}
	if masked, err = export.MaskTopLevelRaw(masked, keys...); err != nil {
		return nil, err
	}
	return export.MaskNestedCommandsRaw(masked)
}

// sameHelper reports whether both files hold the same HelperKey string, so the diff may show it.
// Files that do not decode count as different: the value then stays masked.
func sameHelper(old, new []byte) bool {
	oldValue, oldOK := helperValue(old)
	newValue, newOK := helperValue(new)
	return oldOK && newOK && oldValue == newValue
}

func helperValue(settings []byte) (string, bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal(settings, &top) != nil {
		return "", false
	}
	var value string
	if json.Unmarshal(top[HelperKey], &value) != nil {
		return "", false
	}
	return value, true
}

// HeadersJSON is what `dwarpal client token` prints for otelHeadersHelper.
func HeadersJSON(token string) ([]byte, error) {
	if !export.ValidIngestToken(token) {
		return nil, export.ErrInvalidIngestToken
	}
	return []byte(`{"Authorization":"Bearer ` + token + `"}` + "\n"), nil
}

// HelperCommand is the otelHeadersHelper value: the dwarpal binary running `client token` for
// the given config, each path single-quoted for the POSIX shell Claude Code runs it with.
func HelperCommand(executable, configPath string) string {
	return shellQuote(executable) + " client token --config " + shellQuote(configPath)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
