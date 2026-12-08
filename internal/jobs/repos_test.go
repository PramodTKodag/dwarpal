package jobs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func originConfig(url string) string {
	return "[core]\n\trepositoryformatversion = 0\n[remote \"origin\"]\n\turl = " + url + "\n"
}

// checkout creates <reposDir>/<name>/.git/config with the given origin.
func checkout(t *testing.T, reposDir, name, url string) string {
	t.Helper()
	dir := filepath.Join(reposDir, name)
	writeFile(t, filepath.Join(dir, ".git", "config"), originConfig(url))
	return dir
}

// errWithin runs fn and fails the test fast if it blocks, so a regression that opens a
// FIFO or device fails instead of hanging the suite.
func errWithin(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("read blocked on a non-regular file")
		return nil
	}
}

// oversized returns content one byte over the read cap, made of a marker that errors
// must never echo.
func oversized() string {
	const marker = "SECRET-MARKER"
	return strings.Repeat(marker, maxReadBytes/len(marker)+1)[:maxReadBytes+1]
}

func TestDiscoverRepos(t *testing.T) {
	reposDir := t.TempDir()
	elsewhere := t.TempDir()

	web := checkout(t, reposDir, "web", "git@github.com:acme/web.git")

	// A linked worktree: .git is a file pointing at <main>/.git/worktrees/api,
	// whose commondir points back at the main git dir holding the config.
	mainGit := filepath.Join(elsewhere, "api-main", ".git")
	writeFile(t, filepath.Join(mainGit, "config"), originConfig("https://github.com/acme/api.git"))
	writeFile(t, filepath.Join(mainGit, "worktrees", "api", "commondir"), "../..\n")
	api := filepath.Join(reposDir, "api")
	writeFile(t, filepath.Join(api, ".git"), "gitdir: "+filepath.Join(mainGit, "worktrees", "api")+"\n")

	// A submodule-style checkout: .git file with a relative gitdir and no commondir.
	writeFile(t, filepath.Join(reposDir, "modules", "lib", "config"), originConfig("https://github.com/acme/lib"))
	lib := filepath.Join(reposDir, "lib")
	writeFile(t, filepath.Join(lib, ".git"), "gitdir: ../modules/lib\n")

	// Skipped: no .git, no origin, an origin that is not a repository URL, a plain file,
	// a symlinked checkout.
	if err := os.MkdirAll(filepath.Join(reposDir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(reposDir, "local", ".git", "config"), "[core]\n\tbare = false\n")
	checkout(t, reposDir, "odd", "not a url")
	writeFile(t, filepath.Join(reposDir, "README.md"), "hi")
	other := checkout(t, elsewhere, "other", "https://github.com/acme/other")
	symlink(t, other, filepath.Join(reposDir, "linked"))

	got, err := DiscoverRepos(t.Context(), reposDir)
	if err != nil {
		t.Fatalf("DiscoverRepos error = %v", err)
	}
	want := map[string]string{
		"github.com/acme/web": web,
		"github.com/acme/api": api,
		"github.com/acme/lib": lib,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("DiscoverRepos mismatch (-want +got):\n%s", diff)
	}
}

func TestDiscoverReposDuplicateOrigin(t *testing.T) {
	reposDir := t.TempDir()
	checkout(t, reposDir, "web", "https://github.com/acme/web.git")
	checkout(t, reposDir, "web-copy", "git@github.com:acme/web.git")
	_, err := DiscoverRepos(t.Context(), reposDir)
	if err == nil || !strings.Contains(err.Error(), "same origin") {
		t.Fatalf("DiscoverRepos error = %v, want a same-origin error", err)
	}
}

func TestDiscoverReposBadConfig(t *testing.T) {
	reposDir := t.TempDir()
	writeFile(t, filepath.Join(reposDir, "web", ".git", "config"), "[remote origin]\n")
	if _, err := DiscoverRepos(t.Context(), reposDir); !errors.Is(err, ErrGitConfig) {
		t.Fatalf("DiscoverRepos error = %v, want ErrGitConfig", err)
	}
}

func TestDiscoverReposBadPointer(t *testing.T) {
	reposDir := t.TempDir()
	writeFile(t, filepath.Join(reposDir, "web", ".git"), "not a pointer\n")
	if _, err := DiscoverRepos(t.Context(), reposDir); !errors.Is(err, ErrGitConfig) {
		t.Fatalf("DiscoverRepos error = %v, want ErrGitConfig", err)
	}
}

func TestDiscoverReposCanceled(t *testing.T) {
	reposDir := t.TempDir()
	checkout(t, reposDir, "web", "https://github.com/acme/web.git")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := DiscoverRepos(ctx, reposDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("DiscoverRepos error = %v, want context.Canceled", err)
	}
}

// TestDiscoverReposRefusesNonRegularFiles covers S24 for git metadata: the .git pointer
// file, the commondir pointer and the config file must be regular files at most 1 MiB.
func TestDiscoverReposRefusesNonRegularFiles(t *testing.T) {
	tests := map[string]func(t *testing.T, reposDir, target string){
		".git pointer symlink": func(t *testing.T, reposDir, target string) {
			writeFile(t, target, "gitdir: "+filepath.Join(reposDir, "modules", "web")+"\n")
			symlink(t, target, filepath.Join(reposDir, "web", ".git"))
		},
		"config symlink": func(t *testing.T, reposDir, target string) {
			writeFile(t, target, originConfig("https://github.com/acme/web"))
			symlink(t, target, filepath.Join(reposDir, "web", ".git", "config"))
		},
		"config symlink to /dev/zero": func(t *testing.T, reposDir, _ string) {
			symlink(t, "/dev/zero", filepath.Join(reposDir, "web", ".git", "config"))
		},
		"config is a directory": func(t *testing.T, reposDir, _ string) {
			if err := os.MkdirAll(filepath.Join(reposDir, "web", ".git", "config"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"commondir symlink": func(t *testing.T, reposDir, target string) {
			writeFile(t, target, "../..\n")
			symlink(t, target, filepath.Join(reposDir, "web", ".git", "commondir"))
		},
		"oversized config": func(t *testing.T, reposDir, _ string) {
			writeFile(t, filepath.Join(reposDir, "web", ".git", "config"), oversized())
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			reposDir := t.TempDir()
			setup(t, reposDir, filepath.Join(t.TempDir(), "target"))
			err := errWithin(t, func() error {
				_, err := DiscoverRepos(t.Context(), reposDir)
				return err
			})
			if err == nil {
				t.Fatal("DiscoverRepos: want an error")
			}
			if strings.Contains(err.Error(), "SECRET-MARKER") || strings.Contains(err.Error(), "acme") {
				t.Errorf("DiscoverRepos error %q echoes file content", err)
			}
		})
	}
}

func TestLoadExisting(t *testing.T) {
	reposDir := t.TempDir()
	web := checkout(t, reposDir, "web", "https://github.com/acme/web.git")
	writeFile(t, filepath.Join(web, ".claude", "settings.json"), `{"permissions":{"allow":["Bash(git status:*)"],"deny":["Read(.env)"]},"model":"opus"}`)
	checkout(t, reposDir, "api", "https://github.com/acme/api.git") // no settings file
	company := filepath.Join(t.TempDir(), "managed-settings.json")
	writeFile(t, company, `{"permissions":{"deny":["Bash(sudo *)"]}}`)

	layers, repos, err := LoadExisting(t.Context(), Options{ReposDir: reposDir, CompanyFile: company})
	if err != nil {
		t.Fatalf("LoadExisting error = %v", err)
	}
	want := rules.Layers{
		Company: rules.Set{Deny: []rules.Rule{{Tool: "Bash", Specifier: "sudo *"}}},
		Repos: map[string]rules.Set{"github.com/acme/web": {
			Allow: []rules.Rule{{Tool: "Bash", Specifier: "git status *"}},
			Deny:  []rules.Rule{{Tool: "Read", Specifier: ".env"}},
		}},
	}
	if diff := cmp.Diff(want, layers); diff != "" {
		t.Errorf("layers mismatch (-want +got):\n%s", diff)
	}
	if len(repos) != 2 {
		t.Errorf("repos = %v, want web and api", repos)
	}
}

func TestLoadExistingNothing(t *testing.T) {
	layers, repos, err := LoadExisting(t.Context(), Options{})
	if err != nil {
		t.Fatalf("LoadExisting error = %v", err)
	}
	if diff := cmp.Diff(rules.Layers{}, layers); diff != "" || len(repos) != 0 {
		t.Errorf("want empty layers and repos, got %+v %v", layers, repos)
	}
}

func TestLoadExistingErrors(t *testing.T) {
	if _, _, err := LoadExisting(t.Context(), Options{CompanyFile: filepath.Join(t.TempDir(), "missing.json")}); err == nil {
		t.Error("missing company file: want error")
	}
	reposDir := t.TempDir()
	web := checkout(t, reposDir, "web", "https://github.com/acme/web.git")
	writeFile(t, filepath.Join(web, ".claude", "settings.json"), `{"permissions":{"allow":["Bash("]}}`)
	if _, _, err := LoadExisting(t.Context(), Options{ReposDir: reposDir}); err == nil {
		t.Error("bad repo rule: want error")
	}
}

// TestLoadExistingRefusesNonRegularSettings covers S24 for settings files: a repo-committed
// .claude/settings.json (or the company file) that is a symlink, a device, a directory or
// over 1 MiB is an error, never followed, opened or read whole.
func TestLoadExistingRefusesNonRegularSettings(t *testing.T) {
	valid := `{"permissions":{"deny":["Bash(sudo *)"]}}`
	tests := map[string]func(t *testing.T, settings string){
		"symlink to a regular file": func(t *testing.T, settings string) {
			target := filepath.Join(t.TempDir(), "settings.json")
			writeFile(t, target, valid)
			symlink(t, target, settings)
		},
		"symlink to /dev/zero": func(t *testing.T, settings string) {
			symlink(t, "/dev/zero", settings)
		},
		"directory": func(t *testing.T, settings string) {
			if err := os.MkdirAll(settings, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"oversized": func(t *testing.T, settings string) {
			writeFile(t, settings, oversized())
		},
	}
	for name, setup := range tests {
		t.Run("repo "+name, func(t *testing.T) {
			reposDir := t.TempDir()
			web := checkout(t, reposDir, "web", "https://github.com/acme/web.git")
			setup(t, filepath.Join(web, ".claude", "settings.json"))
			err := errWithin(t, func() error {
				_, _, err := LoadExisting(t.Context(), Options{ReposDir: reposDir})
				return err
			})
			assertRefused(t, err)
		})
		t.Run("company "+name, func(t *testing.T) {
			company := filepath.Join(t.TempDir(), "managed-settings.json")
			setup(t, company)
			err := errWithin(t, func() error {
				_, _, err := LoadExisting(t.Context(), Options{CompanyFile: company})
				return err
			})
			assertRefused(t, err)
		})
	}
}

func assertRefused(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("LoadExisting: want an error")
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Errorf("LoadExisting error = %v, want a refusal, not a missing file", err)
	}
	if strings.Contains(err.Error(), "SECRET-MARKER") || strings.Contains(err.Error(), "sudo") {
		t.Errorf("LoadExisting error %q echoes file content", err)
	}
}

func TestReadRegularFileCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, strings.Repeat("x", maxReadBytes))
	data, err := readRegularFile(path)
	if err != nil {
		t.Fatalf("readRegularFile at the cap error = %v", err)
	}
	if len(data) != maxReadBytes {
		t.Errorf("readRegularFile read %d bytes, want %d", len(data), maxReadBytes)
	}

	writeFile(t, path, oversized())
	if _, err := readRegularFile(path); !errors.Is(err, errFileTooLarge) {
		t.Errorf("readRegularFile over the cap error = %v, want errFileTooLarge", err)
	}
}

func TestReadRegularFileMissing(t *testing.T) {
	if _, err := readRegularFile(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("readRegularFile error = %v, want fs.ErrNotExist", err)
	}
}
