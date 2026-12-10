package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var (
	errSettingsChanged = errors.New("the settings file changed while waiting for confirmation; nothing written, run the command again")
	errNoBackup        = errors.New("no client setup backup to restore")
	errNoHome          = errors.New("HOME is not an absolute path")
	errSettingsSymlink = errors.New("the Claude Code user settings file is a symlink; dwarpal writes only a regular file, so edit it by hand")
)

// settingsName names the settings file in errors, which never carry its path.
const settingsName = "settings.json"

// settingsFile is a snapshot of the user's Claude Code settings file.
type settingsFile struct {
	path   string
	data   []byte // nil when the file does not exist
	exists bool
	perm   os.FileMode
}

// userSettingsPath is $HOME/.claude/settings.json. A symlink there is refused: writing through
// it would change a file outside ~/.claude, and replacing it would break the user's link.
func userSettingsPath(getenv func(string) string) (string, error) {
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return "", errNoHome
	}
	path := filepath.Join(home, ".claude", settingsName)
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		return "", errSettingsSymlink
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return path, nil
	default:
		return "", fileError("read", settingsName, err)
	}
}

// settingsBackupPath holds settings.json as it was before the first client setup write. It sits
// in dwarpal's config directory (0700 after init), not in ~/.claude, at 0600: it can hold secrets.
func settingsBackupPath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "claude-settings.backup")
}

// settingsCreatedPath marks that client setup created settings.json, so undo removes it.
func settingsCreatedPath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "claude-settings.created")
}

// readSettingsFile snapshots path. A missing file is an empty snapshot; anything but a regular
// file is refused (openRegularFile).
func readSettingsFile(path string) (settingsFile, error) {
	f, info, err := openRegularFile(path, settingsName)
	if errors.Is(err, fs.ErrNotExist) {
		return settingsFile{path: path, perm: 0o600}, nil
	}
	if err != nil {
		return settingsFile{}, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		return settingsFile{}, fileError("read", settingsName, err)
	}
	return settingsFile{path: path, data: data, exists: true, perm: info.Mode().Perm()}, nil
}

// unchanged reports whether the file on disk still matches the snapshot.
func (s settingsFile) unchanged() (bool, error) {
	now, err := readSettingsFile(s.path)
	if err != nil {
		return false, err
	}
	return now.exists == s.exists && bytes.Equal(now.data, s.data), nil
}

// writeFileOnce creates path with data (perm) unless something is already there. The hard link
// from a synced temp file is atomic and fails on an existing name, so an existing file is never
// overwritten or left half-written.
func writeFileOnce(path string, data []byte, perm os.FileMode) error {
	pending, err := stageFile(path, data, perm)
	if err != nil {
		return err
	}
	defer pending.discard()
	if err := os.Link(pending.tmp, path); err != nil && !errors.Is(err, fs.ErrExist) {
		return fileError("write", filepath.Base(path), err)
	}
	return nil
}

// recordOriginal keeps what undo needs, once: the original bytes when settings.json existed, else
// a marker that setup created it. A later setup keeps the first record.
func recordOriginal(snap settingsFile, cfgPath string) error {
	for _, record := range []string{settingsBackupPath(cfgPath), settingsCreatedPath(cfgPath)} {
		_, err := os.Lstat(record)
		if err == nil {
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fileError("read", filepath.Base(record), err)
		}
	}
	if snap.exists {
		return writeFileOnce(settingsBackupPath(cfgPath), snap.data, 0o600)
	}
	return writeFileOnce(settingsCreatedPath(cfgPath), nil, 0o600)
}

// commitSettings re-checks the snapshot, records the original, then writes next atomically with
// the file's existing mode.
func commitSettings(snap settingsFile, next []byte, cfgPath string) error {
	same, err := snap.unchanged()
	if err != nil {
		return err
	}
	if !same {
		return errSettingsChanged
	}
	if err := os.MkdirAll(filepath.Dir(snap.path), 0o700); err != nil {
		return fileError("write", ".claude dir", err)
	}
	if err := recordOriginal(snap, cfgPath); err != nil {
		return err
	}
	return writeFileAtomic(snap.path, next, snap.perm)
}

// readOriginal returns what undo restores and the record to remove afterwards: the backup's bytes
// (non-nil, possibly empty), or nil when setup created the file.
func readOriginal(cfgPath string) ([]byte, string, error) {
	backup := settingsBackupPath(cfgPath)
	f, _, err := openRegularFile(backup, filepath.Base(backup))
	if err == nil {
		defer func() { _ = f.Close() }()
		data, readErr := io.ReadAll(f)
		if readErr != nil {
			return nil, "", fileError("read", filepath.Base(backup), readErr)
		}
		return data, backup, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	created := settingsCreatedPath(cfgPath)
	if _, err := os.Lstat(created); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", errNoBackup
		}
		return nil, "", fileError("read", filepath.Base(created), err)
	}
	return nil, created, nil
}
