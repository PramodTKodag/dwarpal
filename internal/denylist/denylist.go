// Package denylist holds the curated deny rules Dwarpal ships in every company file.
// Deny rules beat every learned rule; a learned candidate that a deny entry would
// block is reported as a conflict and never suggested.
package denylist

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// Entry is one deny rule with the reason it exists.
type Entry struct {
	Rule    rules.Rule
	Reason  string
	Builtin bool
}

// ErrInvalid is returned for a malformed deny list or a bad disable entry.
var ErrInvalid = errors.New("invalid deny list")

//go:embed builtin.yaml
var builtinYAML []byte

// Builtin returns the embedded curated list. It panics only if the embedded file is
// invalid, which TestBuiltinParses guards.
func Builtin() []Entry {
	entries, err := Parse(builtinYAML)
	if err != nil {
		panic(fmt.Sprintf("denylist: embedded builtin.yaml is invalid: %v", err))
	}
	for i := range entries {
		entries[i].Builtin = true
	}
	return entries
}

type yamlEntry struct {
	Rule   string `yaml:"rule"`
	Reason string `yaml:"reason"`
}

// Parse reads a YAML list of {rule, reason}. Unknown keys, unparseable rules, empty
// reasons and extra YAML documents are errors; empty input is an empty list. The decoder
// error is not wrapped because it can quote the input.
func Parse(data []byte) ([]Entry, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var raw []yamlEntry
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse deny list: not a list of rule and reason: %w", ErrInvalid)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse deny list: must hold a single YAML document: %w", ErrInvalid)
	}
	entries := make([]Entry, 0, len(raw))
	for i, e := range raw {
		r, err := rules.Parse(e.Rule)
		if err != nil {
			return nil, fmt.Errorf("parse deny list: entry %d: %w: %w", i, ErrInvalid, err)
		}
		reason := strings.TrimSpace(e.Reason)
		if reason == "" {
			return nil, fmt.Errorf("parse deny list: entry %d: reason is required: %w", i, ErrInvalid)
		}
		entries = append(entries, Entry{Rule: r, Reason: reason})
	}
	return entries, nil
}

// Effective returns the builtin list minus disabled entries, plus extra. disabled maps
// a builtin rule string to the reason for switching it off; the reason is required and
// the rule must exist in the builtin list. Errors name a disable entry by its position in
// sorted key order, never by rule text. Duplicates of earlier entries are dropped.
// Disabling a builtin entry does not drop an extra entry for the same rule.
func Effective(extra []Entry, disabled map[string]string) ([]Entry, error) {
	builtin := Builtin()
	off, err := disabledRules(builtin, disabled)
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, e := range builtin {
		if !off[e.Rule] {
			out = appendUnique(out, e)
		}
	}
	for _, e := range extra {
		out = appendUnique(out, e)
	}
	return out, nil
}

// disabledRules validates the disable map against the builtin list. Keys are visited in
// sorted order so the reported error is stable.
func disabledRules(builtin []Entry, disabled map[string]string) (map[rules.Rule]bool, error) {
	off := make(map[rules.Rule]bool, len(disabled))
	for i, text := range slices.Sorted(maps.Keys(disabled)) {
		r, err := rules.Parse(text)
		if err != nil {
			return nil, fmt.Errorf("deny list disable entry %d: %w: %w", i, ErrInvalid, err)
		}
		if strings.TrimSpace(disabled[text]) == "" {
			return nil, fmt.Errorf("deny list disable entry %d: reason is required: %w", i, ErrInvalid)
		}
		if !containsRule(builtin, r) {
			return nil, fmt.Errorf("deny list disable entry %d: not a builtin rule: %w", i, ErrInvalid)
		}
		off[r] = true
	}
	return off, nil
}

func appendUnique(entries []Entry, e Entry) []Entry {
	if containsRule(entries, e.Rule) {
		return entries
	}
	return append(entries, e)
}

func containsRule(entries []Entry, r rules.Rule) bool {
	for _, e := range entries {
		if e.Rule == r {
			return true
		}
	}
	return false
}
