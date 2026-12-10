package config

import (
	"errors"
	"path/filepath"
)

const (
	// ConfigFileName is the config file in the per-user config directory.
	ConfigFileName = "dwarpal.yaml"
	// TokenFileName holds the ingest token plaintext, next to the config file and never in data_dir.
	TokenFileName = "ingest-token"
	appDirName    = "dwarpal"
)

// ErrNoUserDirs means there is no per-user default: the OS is not macOS or Linux (Windows is
// unsupported here on purpose), or HOME is not an absolute path. Callers add which flag is missing.
var ErrNoUserDirs = errors.New("unsupported: no per-user dwarpal directory (macOS and Linux only, with an absolute HOME)")

// UserDirs are the per-user directories of a solo install.
type UserDirs struct {
	Config string // dwarpal.yaml and ingest-token
	Data   string // default data_dir
}

// ResolveUserDirs returns the OS-native per-user directories. goos and getenv are parameters so
// every platform's layout is testable on any host.
func ResolveUserDirs(goos string, getenv func(string) string) (UserDirs, error) {
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return UserDirs{}, ErrNoUserDirs
	}
	switch goos {
	case "darwin":
		dir := filepath.Join(home, "Library", "Application Support", appDirName)
		return UserDirs{Config: dir, Data: filepath.Join(dir, "data")}, nil
	case "linux":
		return UserDirs{
			Config: filepath.Join(xdgBase(getenv("XDG_CONFIG_HOME"), home, ".config"), appDirName),
			Data:   filepath.Join(xdgBase(getenv("XDG_DATA_HOME"), home, ".local", "share"), appDirName),
		}, nil
	default:
		return UserDirs{}, ErrNoUserDirs
	}
}

// xdgBase returns value when it is absolute (the XDG spec ignores relative values), else
// home joined with fallback.
func xdgBase(value, home string, fallback ...string) string {
	if filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(append([]string{home}, fallback...)...)
}
