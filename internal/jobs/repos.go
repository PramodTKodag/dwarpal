package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// maxReadBytes caps every settings, git config and pointer file read. Real files are a few
// KiB; the cap stops a repo-committed file from exhausting memory.
const maxReadBytes = 1 << 20

var (
	errNotRegularFile = errors.New("not a regular file")
	errFileChanged    = errors.New("file changed while opening")
	errFileTooLarge   = fmt.Errorf("file larger than %d bytes", maxReadBytes)
)

// DiscoverRepos maps normalized repo → absolute checkout path for each immediate child
// directory of reposDir that contains .git. It reads the [remote "origin"] url from the git
// config file directly, so it needs no git binary: a .git directory holds config; a .git
// file ("gitdir: <path>", as in linked worktrees and submodules) points at the git dir, and
// a commondir file there points at the dir holding config.
//
// Skipped silently: entries that are not directories (including a symlink to a checkout),
// children without .git, children whose config has no [remote "origin"] url (the
// [remote.origin] spelling, include and insteadOf are not read), and origins that
// toolcall.NormalizeRepoURL rejects.
//
// Aborts the whole discovery with an error: a .git, commondir or config file that is not a
// regular file (symlinks are never followed) or is over 1 MiB, a malformed pointer or a
// config the reader does not understand (ErrGitConfig), two children with the same
// normalized origin, and a cancelled ctx.
func DiscoverRepos(ctx context.Context, reposDir string) (map[string]string, error) {
	root, err := filepath.Abs(reposDir)
	if err != nil {
		return nil, fmt.Errorf("discover repos: %w", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("discover repos: %w", err)
	}
	repos := map[string]string{}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("discover repos: %w", err)
		}
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		url, ok, err := checkoutOrigin(dir)
		if err != nil {
			return nil, fmt.Errorf("discover repos: %s: %w", e.Name(), err)
		}
		if !ok {
			continue
		}
		repo, err := toolcall.NormalizeRepoURL(url)
		if err != nil {
			continue
		}
		if prev, dup := repos[repo]; dup {
			return nil, fmt.Errorf("discover repos: %s and %s have the same origin %s", filepath.Base(prev), e.Name(), repo)
		}
		repos[repo] = dir
	}
	return repos, nil
}

// checkoutOrigin returns the origin url of the checkout at dir. ok=false when dir has
// no .git or no origin.
func checkoutOrigin(dir string) (string, bool, error) {
	configPath, ok, err := gitConfigPath(dir)
	if err != nil || !ok {
		return "", false, err
	}
	data, err := readRegularFile(configPath)
	if err != nil {
		return "", false, err
	}
	return originURL(data)
}

// gitConfigPath finds the config file of the checkout at dir. A .git directory holds it
// directly. A .git file (worktree or submodule) points with "gitdir: <path>" at the real
// git dir; if that dir has a commondir file, the config lives in the common dir.
// .git is checked with Lstat: a symlinked .git goes to readPointer, which refuses it.
func gitConfigPath(dir string) (string, bool, error) {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Lstat(dotGit)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("stat .git: %w", err)
	}
	gitDir := dotGit
	if !info.IsDir() {
		target, err := readPointer(dotGit, "gitdir:")
		if err != nil {
			return "", false, err
		}
		gitDir = resolveFrom(dir, target)
	}
	common, err := readPointer(filepath.Join(gitDir, "commondir"), "")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return filepath.Join(gitDir, "config"), true, nil
	case err != nil:
		return "", false, err
	default:
		return filepath.Join(resolveFrom(gitDir, common), "config"), true, nil
	}
}

// readPointer reads a one-line pointer file and strips prefix from it.
func readPointer(path, prefix string) (string, error) {
	data, err := readRegularFile(path)
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(data), "\n")
	value, ok := strings.CutPrefix(strings.TrimSpace(line), prefix)
	value = strings.TrimSpace(value)
	if !ok || value == "" {
		return "", fmt.Errorf("read %s: %w", filepath.Base(path), ErrGitConfig)
	}
	return value, nil
}

// resolveFrom resolves p against base unless p is absolute.
func resolveFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// LoadExisting reads the company file and each discovered repo's .claude/settings.json
// into rules.Layers. It also returns the discovered repos (empty without ReposDir).
// A repo without a settings file has no layer. Repo-committed rules are inputs only: they
// suppress suggestions and are never exported as learned rules.
func LoadExisting(ctx context.Context, opts Options) (rules.Layers, map[string]string, error) {
	var layers rules.Layers
	if opts.CompanyFile != "" {
		set, err := readSettings(opts.CompanyFile)
		if err != nil {
			return rules.Layers{}, nil, fmt.Errorf("load existing: company file: %w", err)
		}
		layers.Company = set
	}
	repos := map[string]string{}
	if opts.ReposDir != "" {
		var err error
		if repos, err = DiscoverRepos(ctx, opts.ReposDir); err != nil {
			return rules.Layers{}, nil, fmt.Errorf("load existing: %w", err)
		}
	}
	for repo, dir := range repos {
		set, err := readSettings(filepath.Join(dir, ".claude", "settings.json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return rules.Layers{}, nil, fmt.Errorf("load existing: %s: %w", repo, err)
		}
		if layers.Repos == nil {
			layers.Repos = map[string]rules.Set{}
		}
		layers.Repos[repo] = set
	}
	return layers, repos, nil
}

// readSettings parses the permissions of a settings file read with readRegularFile.
func readSettings(path string) (rules.Set, error) {
	data, err := readRegularFile(path)
	if err != nil {
		return rules.Set{}, err
	}
	return rules.FromSettingsJSON(data)
}

// readRegularFile reads a repo- or operator-controlled file of at most maxReadBytes. The
// path must name a regular file: a symlink, FIFO, device or directory is refused before it
// is opened, so it can neither be followed nor block the read. The opened file must still be
// the one Lstat saw. A missing file returns an error matching fs.ErrNotExist. Errors name
// the file's base name, never its content.
func readRegularFile(path string) ([]byte, error) {
	name := filepath.Base(path)
	before, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("read %s: %w", name, errNotRegularFile)
	}
	f, err := os.Open(path) //nolint:gosec // G304: a regular file (checked above) under the operator's --repos dir or --company-file
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	after, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if !os.SameFile(before, after) {
		return nil, fmt.Errorf("read %s: %w", name, errFileChanged)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxReadBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if len(data) > maxReadBytes {
		return nil, fmt.Errorf("read %s: %w", name, errFileTooLarge)
	}
	return data, nil
}
