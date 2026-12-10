package config

import (
	"errors"
	"testing"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestResolveUserDirs(t *testing.T) {
	tests := []struct {
		name string
		goos string
		env  map[string]string
		want UserDirs
	}{
		{"macOS", "darwin", map[string]string{"HOME": "/Users/a"},
			UserDirs{Config: "/Users/a/Library/Application Support/dwarpal", Data: "/Users/a/Library/Application Support/dwarpal/data"}},
		{"macOS ignores XDG", "darwin", map[string]string{"HOME": "/Users/a", "XDG_CONFIG_HOME": "/x", "XDG_DATA_HOME": "/y"},
			UserDirs{Config: "/Users/a/Library/Application Support/dwarpal", Data: "/Users/a/Library/Application Support/dwarpal/data"}},
		{"linux defaults", "linux", map[string]string{"HOME": "/home/a"},
			UserDirs{Config: "/home/a/.config/dwarpal", Data: "/home/a/.local/share/dwarpal"}},
		{"linux XDG", "linux", map[string]string{"HOME": "/home/a", "XDG_CONFIG_HOME": "/xc", "XDG_DATA_HOME": "/xd"},
			UserDirs{Config: "/xc/dwarpal", Data: "/xd/dwarpal"}},
		{"linux relative XDG is ignored", "linux", map[string]string{"HOME": "/home/a", "XDG_CONFIG_HOME": "rel", "XDG_DATA_HOME": "rel"},
			UserDirs{Config: "/home/a/.config/dwarpal", Data: "/home/a/.local/share/dwarpal"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveUserDirs(tt.goos, envOf(tt.env))
			if err != nil || got != tt.want {
				t.Fatalf("ResolveUserDirs = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestResolveUserDirsRefuses(t *testing.T) {
	for _, tt := range []struct{ goos, home string }{{"windows", "/home/a"}, {"linux", ""}, {"darwin", "relative"}} {
		if _, err := ResolveUserDirs(tt.goos, envOf(map[string]string{"HOME": tt.home})); !errors.Is(err, ErrNoUserDirs) {
			t.Errorf("%s HOME=%q: err = %v, want ErrNoUserDirs", tt.goos, tt.home, err)
		}
	}
}
