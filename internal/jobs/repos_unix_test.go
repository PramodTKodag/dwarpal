//go:build unix

package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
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
			assertRefused(t, err, errNotRegularFile)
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
	if !errors.Is(err, errNotRegularFile) {
		t.Fatalf("DiscoverRepos error = %v, want errNotRegularFile", err)
	}
}

// TestReadCheckedRefusesSwap covers the window between Lstat and open: the path was a
// regular file when checked and is swapped before the open. A FIFO must not block the open,
// and a symlink to the very file Lstat saw must not be followed.
func TestReadCheckedRefusesSwap(t *testing.T) {
	tests := map[string]func(t *testing.T, path string){
		"fifo": func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			mkfifo(t, path)
		},
		"symlink to the checked file": func(t *testing.T, path string) {
			moved := filepath.Join(t.TempDir(), "moved")
			if err := os.Rename(path, moved); err != nil {
				t.Fatal(err)
			}
			symlink(t, moved, path)
		},
	}
	for name, swap := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			writeFile(t, path, `{"permissions":{"deny":["Bash(sudo *)"]}}`)
			before, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			swap(t, path)
			err = errWithin(t, func() error {
				_, err := readChecked(path, before)
				return err
			})
			if err == nil {
				t.Fatal("readChecked: want an error for a swapped file")
			}
		})
	}
}

func TestEffectiveDenyListExtraFileRefusesFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "deny.fifo")
	mkfifo(t, fifo)
	link := filepath.Join(dir, "deny-link.yaml")
	symlink(t, fifo, link)
	for name, path := range map[string]string{"fifo": fifo, "symlink to fifo": link} {
		t.Run(name, func(t *testing.T) {
			err := errWithin(t, func() error {
				_, err := effectiveDenyList(config.DenyList{ExtraFile: path})
				return err
			})
			if !errors.Is(err, errNotRegularFile) {
				t.Fatalf("err = %v, want errNotRegularFile", err)
			}
			if strings.Contains(err.Error(), dir) {
				t.Errorf("error leaks the file path: %v", err)
			}
		})
	}
}
