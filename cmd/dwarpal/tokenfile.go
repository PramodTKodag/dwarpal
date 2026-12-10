package main

import (
	"errors"
	"io"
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
