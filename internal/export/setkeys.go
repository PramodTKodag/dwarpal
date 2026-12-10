package export

import "fmt"

// KeyChange is one key SetStringKeys added or replaced. Key is a top-level key or "env.<NAME>".
// It names the key only, never a value.
type KeyChange struct {
	Key      string
	Replaced bool // the key held a different value; false means it was added
}

// SetStringKeys sets env entries under "env" and top entries as top-level keys of a settings
// file. Every other key and the order of existing keys are kept. Keys that already hold the
// wanted value are left alone, so repeating a call changes nothing; when nothing changes the
// input bytes are returned as they are. Invalid input wraps ErrInvalidSettings and the error
// never quotes the file.
func SetStringKeys(existing []byte, env, top []EnvVar) (out []byte, changes []KeyChange, err error) {
	root, err := parseObject(existing)
	if err != nil {
		return nil, nil, fmt.Errorf("set settings keys: %w", err)
	}
	envObj, err := childObject(root, "env")
	if err != nil {
		return nil, nil, fmt.Errorf("set settings keys: %w", err)
	}
	for _, c := range setStrings(envObj, env) {
		changes = append(changes, KeyChange{Key: "env." + c.Key, Replaced: c.Replaced})
	}
	if len(changes) > 0 {
		root.set("env", envObj)
	}
	changes = append(changes, setStrings(root, top)...)
	if len(changes) == 0 {
		return existing, nil, nil
	}
	out, err = encode(root)
	if err != nil {
		return nil, nil, fmt.Errorf("set settings keys: %w", err)
	}
	return out, changes, nil
}

// EnvOverrides names the env keys in settings that take precedence over the telemetry Dwarpal
// writes: the logs-specific OTLP keys, then any extra key the caller does not write itself, in
// that order. It reads key names only, never values. Invalid input wraps ErrInvalidSettings.
func EnvOverrides(settings []byte, extra ...string) ([]string, error) {
	root, err := parseObject(settings)
	if err != nil {
		return nil, fmt.Errorf("env overrides: %w", err)
	}
	env, err := childObject(root, "env")
	if err != nil {
		return nil, fmt.Errorf("env overrides: %w", err)
	}
	return append(presentKeys(env, logsOverrideKeys), presentKeys(env, extra)...), nil
}
