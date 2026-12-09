// Package export turns a suggestion set into Claude Code settings files and a review report.
// It works on bytes only; reading and writing files is the jobs package's job.
package export

import (
	"fmt"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// MergeSettings adds rules to permissions.allow/ask/deny of an existing settings file, preserving
// all other keys and their order, never removing existing rules; sorted + deduped; 2-space indent,
// trailing newline. existing==nil → new file.
func MergeSettings(existing []byte, add rules.Set) ([]byte, error) {
	root, err := parseObject(existing)
	if err != nil {
		return nil, fmt.Errorf("merge settings: %w", err)
	}
	if err := mergePermissions(root, add); err != nil {
		return nil, fmt.Errorf("merge settings: %w", err)
	}
	out, err := encode(root)
	if err != nil {
		return nil, fmt.Errorf("merge settings: %w", err)
	}
	return out, nil
}
