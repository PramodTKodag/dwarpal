package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
)

var (
	errTokenFileExposed = errors.New("ingest token file is readable by group or others; run chmod 600 on it")
	errTokenFileInvalid = errors.New("ingest token file does not hold a dwp_ token")
)

// maxTokenFileBytes bounds the read; a token is 47 bytes.
const maxTokenFileBytes = 4 << 10

// tokenFilePath is the token file next to the config file. data_dir is what gets backed up, so
// the plaintext never lives there.
func tokenFilePath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), config.TokenFileName)
}

// readTokenFile reads the ingest token from a regular file only its owner can access (see
// openRegularFile). Errors name the file, never its path or content.
func readTokenFile(path string) (string, error) {
	const name = config.TokenFileName
	f, opened, err := openRegularFile(path, name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	// Windows has no POSIX mode bits; there the directory ACLs apply (as in store.checkMode).
	if runtime.GOOS != "windows" && opened.Mode().Perm()&0o077 != 0 {
		return "", errTokenFileExposed
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTokenFileBytes))
	if err != nil {
		return "", fileError("read", name, err)
	}
	token := strings.TrimSpace(string(data))
	if !export.ValidIngestToken(token) {
		return "", errTokenFileInvalid
	}
	return token, nil
}

// errTokenFileNotUpdated means the new token's hash is stored but ingest-token was not updated.
var errTokenFileNotUpdated = errors.New("the new token is active, but ingest-token was not updated")

// replaceTokenFile runs setHash and, when a token file exists at path, moves it to token through
// installTokenFile. With no file it only runs setHash: rotate never creates a token file, only
// init does.
func replaceTokenFile(path, token string, setHash func() error) (updated bool, err error) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return false, setHash()
	} else if err != nil {
		return false, fileError("check", config.TokenFileName, err)
	}
	if err := installTokenFile(path, token, setHash); err != nil {
		return false, err
	}
	return true, nil
}

// installTokenFile puts token in the file at path in the only safe order: stage the new file
// (0600), store the hash, rename. If staging or setHash fails, the staged file is removed and
// nothing has changed. If the rename fails after setHash, the error wraps errTokenFileNotUpdated.
func installTokenFile(path, token string, setHash func() error) error {
	pending, err := stageFile(path, []byte(token+"\n"), 0o600)
	if err != nil {
		return err
	}
	if err := setHash(); err != nil {
		pending.discard()
		return err
	}
	if err := pending.commit(); err != nil {
		pending.discard()
		return fmt.Errorf("%w: %w", errTokenFileNotUpdated, err)
	}
	return nil
}
