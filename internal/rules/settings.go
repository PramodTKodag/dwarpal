package rules

import (
	"encoding/json"
	"fmt"
)

// FromSettingsJSON reads permissions.allow/ask/deny from a Claude Code settings file.
// Every other key is ignored. Keys match exactly, as in Claude Code: "Allow" or "DENY" is
// another key, so it can neither add rules nor erase a list (encoding/json struct decoding
// would match keys case-insensitively, last one winning). A null or missing list is empty.
// Errors name the list and index only, never the rule text.
func FromSettingsJSON(data []byte) (Set, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return Set{}, fmt.Errorf("settings json: %w", err)
	}
	var perms map[string]json.RawMessage
	if raw, ok := top["permissions"]; ok {
		if err := json.Unmarshal(raw, &perms); err != nil {
			return Set{}, fmt.Errorf("settings json: permissions: %w", err)
		}
	}
	var s Set
	var err error
	if s.Allow, err = parseList("allow", perms["allow"]); err != nil {
		return Set{}, err
	}
	if s.Ask, err = parseList("ask", perms["ask"]); err != nil {
		return Set{}, err
	}
	if s.Deny, err = parseList("deny", perms["deny"]); err != nil {
		return Set{}, err
	}
	return s, nil
}

// parseList parses one permissions list. raw is nil when the key is absent.
func parseList(name string, raw json.RawMessage) ([]Rule, error) {
	if raw == nil {
		return nil, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("settings json: permissions.%s: %w", name, err)
	}
	var out []Rule
	for i, entry := range entries {
		var text string
		if err := json.Unmarshal(entry, &text); err != nil {
			return nil, fmt.Errorf("settings json: permissions.%s[%d]: %w", name, i, err)
		}
		r, err := Parse(text)
		if err != nil {
			return nil, fmt.Errorf("settings json: permissions.%s[%d]: %w", name, i, err)
		}
		out = append(out, r)
	}
	return out, nil
}
