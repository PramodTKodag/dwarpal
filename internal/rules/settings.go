package rules

import (
	"encoding/json"
	"fmt"
)

// settingsFile is the part of a Claude Code settings file Dwarpal reads.
type settingsFile struct {
	Permissions struct {
		Allow []string `json:"allow"`
		Ask   []string `json:"ask"`
		Deny  []string `json:"deny"`
	} `json:"permissions"`
}

// FromSettingsJSON reads permissions.allow/ask/deny from a Claude Code settings file.
// Every other key is ignored. An unparseable rule is an error naming its list and index.
func FromSettingsJSON(data []byte) (Set, error) {
	var f settingsFile
	if err := json.Unmarshal(data, &f); err != nil {
		return Set{}, fmt.Errorf("settings json: %w", err)
	}
	var s Set
	var err error
	if s.Allow, err = parseList("allow", f.Permissions.Allow); err != nil {
		return Set{}, err
	}
	if s.Ask, err = parseList("ask", f.Permissions.Ask); err != nil {
		return Set{}, err
	}
	if s.Deny, err = parseList("deny", f.Permissions.Deny); err != nil {
		return Set{}, err
	}
	return s, nil
}

func parseList(name string, texts []string) ([]Rule, error) {
	var out []Rule
	for i, t := range texts {
		r, err := Parse(t)
		if err != nil {
			return nil, fmt.Errorf("settings json: permissions.%s[%d]: %w", name, i, err)
		}
		out = append(out, r)
	}
	return out, nil
}
