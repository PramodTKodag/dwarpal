// Package clientsetup plans the opt-in edit `dwarpal client setup` makes to the user's Claude Code
// settings: the telemetry env block and the otelHeadersHelper entry, nothing else. It is pure:
// bytes and values in, new bytes, a masked diff and a change list out.
package clientsetup

import (
	"errors"
	"fmt"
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

// MaskedDiff is a unified diff of two settings files as they are on disk, with every secret env
// value masked in place. old nil means the file is new; new nil means the file is removed.
func MaskedDiff(old, new []byte) (string, error) {
	oldMasked, err := export.MaskEnvSecretsRaw(old)
	if err != nil {
		return "", fmt.Errorf("masked diff: %w", err)
	}
	newMasked, err := export.MaskEnvSecretsRaw(new)
	if err != nil {
		return "", fmt.Errorf("masked diff: %w", err)
	}
	return export.UnifiedDiff(diffPath, oldMasked, newMasked), nil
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
