package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"
)

// exportDirLayout names each export folder: export-20261208T120000Z.
const exportDirLayout = "20060102T150405Z"

// ErrExportExists means --out already holds an export with the same timestamp.
var ErrExportExists = errors.New("an export with this timestamp already exists in --out")

// writeExport writes files (slash-separated relative path → content) into a temp directory
// <outDir>/.tmp-*, then renames it to <outDir>/export-<at as UTC>. Temp dir and target share a
// filesystem, so the rename also works when outDir is a bind mount. Earlier exports are never
// touched. Directories are 0700 and files 0600: the company file can hold the ingest token.
//
// Every path must be canonical and local: no empty, absolute, ".." or non-clean segments. The
// destination is checked with Lstat, so anything already there (a folder, a file, a symlink,
// even a dangling one) is ErrExportExists. The check and the rename are not atomic together:
// they assume exports into one data/out dir are serialized by the job lock (jobs.WithLock,
// taken by jobs.Export), so no concurrent writer can create the destination in between.
//
// A failed write removes the temp dir, so no partial export folder is ever visible. Errors
// never carry the output path, a file path or file content.
func writeExport(outDir string, at time.Time, files map[string][]byte) (dir string, err error) {
	paths := slices.Sorted(maps.Keys(files))
	for _, rel := range paths {
		if !isCanonicalLocal(rel) {
			return "", errors.New("write export: unsafe relative path")
		}
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return "", exportError(err)
	}
	name := "export-" + at.UTC().Format(exportDirLayout)
	dir = filepath.Join(outDir, name)
	if _, err := os.Lstat(dir); err == nil {
		return "", fmt.Errorf("write export: %s: %w", name, ErrExportExists)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", exportError(err)
	}

	tmp, err := os.MkdirTemp(outDir, ".tmp-*")
	if err != nil {
		return "", exportError(err)
	}
	defer func() {
		if rmErr := os.RemoveAll(tmp); rmErr != nil && err == nil {
			dir, err = "", exportError(rmErr)
		}
	}()
	for _, rel := range paths {
		dest := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return "", exportError(err)
		}
		if err := os.WriteFile(dest, files[rel], 0o600); err != nil {
			return "", exportError(err)
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		return "", exportError(err)
	}
	return dir, nil
}

// isCanonicalLocal reports whether rel is a slash-separated, clean path that stays inside
// the directory it is joined to.
func isCanonicalLocal(rel string) bool {
	return rel != "" && rel != "." && path.Clean(rel) == rel && filepath.IsLocal(filepath.FromSlash(rel))
}

// exportError wraps err without the *fs.PathError path, which would reveal the output path.
func exportError(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = fmt.Errorf("%s: %w", pathErr.Op, pathErr.Err)
	}
	if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
		err = fmt.Errorf("%s: %w", linkErr.Op, linkErr.Err)
	}
	return fmt.Errorf("write export: %w", err)
}

// contentSHA is sha256 over every written file in path order: path, NUL, length, NUL, content.
func contentSHA(files map[string][]byte) string {
	h := sha256.New()
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%s\x00%d\x00", rel, len(files[rel]))
		h.Write(files[rel])
	}
	return hex.EncodeToString(h.Sum(nil))
}
