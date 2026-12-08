//go:build unix

package jobs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func mkfifo(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestLoadExistingRefusesFIFO covers S24: opening a FIFO for reading blocks until a writer
// appears, so a settings file that is (or links to) a FIFO must be refused before open.
func TestLoadExistingRefusesFIFO(t *testing.T) {
	tests := map[string]func(t *testing.T, settings string){
		"fifo": func(t *testing.T, settings string) { mkfifo(t, settings) },
		"symlink to fifo": func(t *testing.T, settings string) {
			fifo := filepath.Join(t.TempDir(), "fifo")
			mkfifo(t, fifo)
			symlink(t, fifo, settings)
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			reposDir := t.TempDir()
			web := checkout(t, reposDir, "web", "https://github.com/acme/web.git")
			setup(t, filepath.Join(web, ".claude", "settings.json"))
			err := errWithin(t, func() error {
				_, _, err := LoadExisting(t.Context(), Options{ReposDir: reposDir})
				return err
			})
			assertRefused(t, err)
		})
	}
}

func TestDiscoverReposRefusesFIFOConfig(t *testing.T) {
	reposDir := t.TempDir()
	mkfifo(t, filepath.Join(reposDir, "web", ".git", "config"))
	err := errWithin(t, func() error {
		_, err := DiscoverRepos(t.Context(), reposDir)
		return err
	})
	if err == nil {
		t.Fatal("DiscoverRepos: want an error for a FIFO git config")
	}
}
