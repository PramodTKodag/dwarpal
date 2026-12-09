package export

import (
	udiff "github.com/aymanbagabas/go-udiff"
)

// UnifiedDiff returns a git-style unified diff of one output file. old==nil means the file is new.
// Equal contents return "".
func UnifiedDiff(path string, old, new []byte) string {
	oldLabel := "a/" + path
	if old == nil {
		oldLabel = "/dev/null"
	}
	return udiff.Unified(oldLabel, "b/"+path, string(old), string(new))
}
