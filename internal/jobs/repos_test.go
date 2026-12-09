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

// validGitDir creates a git dir outside reposDir whose config has a valid origin, so a
// refusal test can only fail through the S24 guard, never through a missing file.
func validGitDir(t *testing.T) string {
	t.Helper()
	gitDir := filepath.Join(t.TempDir(), "web.git")
	writeFile(t, filepath.Join(gitDir, "config"), originConfig("https://github.com/acme/web"))
	return gitDir
}

// TestDiscoverReposRefusesNonRegularFiles covers S24 for git metadata: the .git pointer
// file, the commondir pointer and the config file must be regular files at most 1 MiB.
// Every setup would otherwise resolve to a valid origin config.
func TestDiscoverReposRefusesNonRegularFiles(t *testing.T) {
	tests := map[string]struct {
		setup func(t *testing.T, web, target string)
		want  error
	}{
		".git pointer symlink": {func(t *testing.T, web, target string) {
			writeFile(t, target, "gitdir: "+validGitDir(t)+"\n")
			symlink(t, target, filepath.Join(web, ".git"))
		}, errNotRegularFile},
		".git symlink to a git directory": {func(t *testing.T, web, _ string) {
			symlink(t, validGitDir(t), filepath.Join(web, ".git"))
		}, errNotRegularFile},
		"oversized .git pointer": {func(t *testing.T, web, _ string) {
			writeFile(t, filepath.Join(web, ".git"), "gitdir: "+validGitDir(t)+"\n"+oversized())
		}, errFileTooLarge},
		"config symlink": {func(t *testing.T, web, target string) {
			writeFile(t, target, originConfig("https://github.com/acme/web"))
			symlink(t, target, filepath.Join(web, ".git", "config"))
		}, errNotRegularFile},
		"config symlink to /dev/zero": {func(t *testing.T, web, _ string) {
			symlink(t, "/dev/zero", filepath.Join(web, ".git", "config"))
		}, errNotRegularFile},
		"config is a directory": {func(t *testing.T, web, _ string) {
			if err := os.MkdirAll(filepath.Join(web, ".git", "config"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, errNotRegularFile},
		"commondir symlink": {func(t *testing.T, web, target string) {
			writeFile(t, target, validGitDir(t)+"\n")
			symlink(t, target, filepath.Join(web, ".git", "commondir"))
		}, errNotRegularFile},
		"oversized commondir": {func(t *testing.T, web, _ string) {
			writeFile(t, filepath.Join(web, ".git", "commondir"), validGitDir(t)+"\n"+oversized())
		}, errFileTooLarge},
		"oversized config": {func(t *testing.T, web, _ string) {
			writeFile(t, filepath.Join(web, ".git", "config"), oversized())
		}, errFileTooLarge},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			reposDir := t.TempDir()
			web := filepath.Join(reposDir, "web")
			if err := os.MkdirAll(web, 0o755); err != nil {
				t.Fatal(err)
			}
			tt.setup(t, web, filepath.Join(t.TempDir(), "target"))
			err := errWithin(t, func() error {
				_, err := DiscoverRepos(t.Context(), reposDir)
				return err
			})
			if !errors.Is(err, tt.want) {
				t.Fatalf("DiscoverRepos error = %v, want %v", err, tt.want)
			}
			if strings.Contains(err.Error(), "SECRET-MARKER") || strings.Contains(err.Error(), "acme") {
				t.Errorf("DiscoverRepos error %q echoes file content", err)
			}
		})
	}
}

// TestDiscoverReposErrorOmitsPointerText: a gitdir or commondir pointer names a path that
// is repo-controlled text, so a missing target must not echo it (only base names).
func TestDiscoverReposErrorOmitsPointerText(t *testing.T) {
	const marker = "POINTER-MARKER"
	tests := map[string]func(t *testing.T, web string){
		"gitdir": func(t *testing.T, web string) {
			writeFile(t, filepath.Join(web, ".git"), "gitdir: "+filepath.Join(t.TempDir(), marker)+"\n")
		},
		"commondir": func(t *testing.T, web string) {
			writeFile(t, filepath.Join(web, ".git", "commondir"), filepath.Join(t.TempDir(), marker)+"\n")
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			reposDir := t.TempDir()
			setup(t, filepath.Join(reposDir, "web"))
			_, err := DiscoverRepos(t.Context(), reposDir)
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("DiscoverRepos error = %v, want fs.ErrNotExist", err)
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("DiscoverRepos error %q echoes pointer text", err)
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
	// Valid JSON padded past the cap, so only the size guard can refuse it.
	oversizedSettings := `{"permissions":{"deny":["Bash(sudo *)"]},"pad":"` + oversized() + `"}`
	tests := map[string]struct {
		setup func(t *testing.T, settings string)
		want  error
	}{
		"symlink to a regular file": {func(t *testing.T, settings string) {
			target := filepath.Join(t.TempDir(), "settings.json")
			writeFile(t, target, valid)
			symlink(t, target, settings)
		}, errNotRegularFile},
		"symlink to /dev/zero": {func(t *testing.T, settings string) {
			symlink(t, "/dev/zero", settings)
		}, errNotRegularFile},
		"directory": {func(t *testing.T, settings string) {
			if err := os.MkdirAll(settings, 0o755); err != nil {
				t.Fatal(err)
			}
		}, errNotRegularFile},
		"oversized": {func(t *testing.T, settings string) {
			writeFile(t, settings, oversizedSettings)
		}, errFileTooLarge},
	}
	for name, tt := range tests {
		t.Run("repo "+name, func(t *testing.T) {
			reposDir := t.TempDir()
			web := checkout(t, reposDir, "web", "https://github.com/acme/web.git")
			tt.setup(t, filepath.Join(web, ".claude", "settings.json"))
			err := errWithin(t, func() error {
				_, _, err := LoadExisting(t.Context(), Options{ReposDir: reposDir})
				return err
			})
			assertRefused(t, err, tt.want)
		})
		t.Run("company "+name, func(t *testing.T) {
			company := filepath.Join(t.TempDir(), "managed-settings.json")
			tt.setup(t, company)
			err := errWithin(t, func() error {
				_, _, err := LoadExisting(t.Context(), Options{CompanyFile: company})
				return err
			})
			assertRefused(t, err, tt.want)
		})
	}
}

// A committed .claude symlink could point at the operator's ~/.claude or at another checkout.
// Its settings are not this repo's rules, so Suggest and LoadExisting refuse anything at
// <checkout>/.claude that is not a real directory before reading through it.
func TestLoadExistingRefusesNonDirectoryClaude(t *testing.T) {
	tests := map[string]func(t *testing.T, claudeDir string){
		"symlink to a directory outside the checkout": func(t *testing.T, claudeDir string) {
			target := t.TempDir()
			writeFile(t, filepath.Join(target, "settings.json"), `{"permissions":{"deny":["Bash(SECRET-MARKER *)"]}}`)
			symlink(t, target, claudeDir)
		},
		"symlink to /dev/null": func(t *testing.T, claudeDir string) {
			symlink(t, "/dev/null", claudeDir)
		},
		"regular file": func(t *testing.T, claudeDir string) {
			writeFile(t, claudeDir, `{"permissions":{"deny":["Bash(SECRET-MARKER *)"]}}`)
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			reposDir := t.TempDir()
			web := checkout(t, reposDir, "web", "https://github.com/acme/web.git")
			setup(t, filepath.Join(web, ".claude"))
			for caller, run := range map[string]func() error{
				"LoadExisting": func() error {
					_, _, err := LoadExisting(t.Context(), Options{ReposDir: reposDir})
					return err
				},
				"Suggest": func() error {
					st, cfg := seededStore(t)
					_, _, err := Suggest(t.Context(), st, cfg, Options{ReposDir: reposDir, Now: fixtureNow})
					return err
				},
			} {
				err := errWithin(t, run)
				if !errors.Is(err, errNotDirectory) {
					t.Fatalf("%s error = %v, want errNotDirectory", caller, err)
				}
				if msg := err.Error(); strings.Contains(msg, "SECRET-MARKER") || strings.Contains(msg, reposDir) {
					t.Errorf("%s error %q echoes content or a path", caller, msg)
				}
			}
		})
	}
}

func assertRefused(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("LoadExisting error = %v, want %v", err, want)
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
	_, err = readRegularFile(path)
	if !errors.Is(err, errFileTooLarge) {
		t.Fatalf("readRegularFile over the cap error = %v, want errFileTooLarge", err)
	}
	if want := "read settings.json: file larger than 1 MiB"; err.Error() != want {
		t.Errorf("readRegularFile error = %q, want %q", err, want)
	}
}

func TestReadRegularFileMissing(t *testing.T) {
	dir := t.TempDir()
	_, err := readRegularFile(filepath.Join(dir, "missing"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("readRegularFile error = %v, want fs.ErrNotExist", err)
	}
	if strings.Contains(err.Error(), dir) {
		t.Errorf("readRegularFile error %q names the full path, want the base name only", err)
	}
}

// TestLoadExistingFirstErrorIsDeterministic: repos are read in sorted order, so with two
// bad settings files the error always names the first repo.
func TestLoadExistingFirstErrorIsDeterministic(t *testing.T) {
	reposDir := t.TempDir()
	for _, name := range []string{"web", "api"} {
		dir := checkout(t, reposDir, name, "https://github.com/acme/"+name+".git")
		writeFile(t, filepath.Join(dir, ".claude", "settings.json"), `{"permissions":{"allow":["Bash("]}}`)
	}
	for range 20 {
		_, _, err := LoadExisting(t.Context(), Options{ReposDir: reposDir})
		if err == nil || !strings.Contains(err.Error(), "github.com/acme/api:") {
			t.Fatalf("LoadExisting error = %v, want the github.com/acme/api error", err)
		}
	}
}
