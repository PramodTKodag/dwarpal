package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// maxReadBytes caps every settings, git config and pointer file read. Real files are a few
// KiB; the cap stops a repo-committed file from exhausting memory.
const maxReadBytes = 1 << 20

var (
	errNotRegularFile = errors.New("not a regular file")
	errNotDirectory   = errors.New("not a directory")
	errFileChanged    = errors.New("file changed while opening")
	errFileTooLarge   = errors.New("file larger than 1 MiB")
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
// regular file or is over 1 MiB, a malformed pointer or a config the reader does not
// understand (ErrGitConfig), a pointer to a missing git dir, two children with the same
// normalized origin, and a cancelled ctx.
//
// The final path component of every file read is never a symlink. Intermediate components
// are followed (a gitdir or commondir pointer may name any directory); only a file named
// config is read there, and only its normalized origin is used, never echoed in an error.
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
// A repo without a settings file has no layer. Repos are read in sorted order, so the first
// error is deterministic. A repo settings file is read with readCheckoutSettings, so neither
// it nor the .claude directory holding it may be a symlink. The company file must not be a
// symlink either. Repo-committed rules are inputs only: they suppress suggestions, are never
// exported as learned rules, and their rule text is never echoed in an error.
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
	for _, repo := range slices.Sorted(maps.Keys(repos)) { // sorted: the first error is deterministic
		data, err := readCheckoutSettings(repos[repo])
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return rules.Layers{}, nil, fmt.Errorf("load existing: %s: %w", repo, err)
		}
		set, err := rules.FromSettingsJSON(data)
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

// readCheckoutSettings reads <checkout>/.claude/settings.json. The .claude directory is
// committed by contributors, so it is Lstat-checked first: a symlink (to the operator's
// ~/.claude or to another checkout), a file or anything else that is not a real directory is
// refused before anything behind it is read. The settings file itself is read with
// readRegularFile. A missing .claude or settings file returns an error matching
// fs.ErrNotExist. Errors name base names only.
func readCheckoutSettings(checkout string) ([]byte, error) {
	claudeDir := filepath.Join(checkout, ".claude")
	info, err := os.Lstat(claudeDir)
	if err != nil {
		return nil, readError(".claude", err)
	}
	if !info.IsDir() {
		return nil, readError(".claude", errNotDirectory)
	}
	return readRegularFile(filepath.Join(claudeDir, "settings.json"))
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
// final path component must be a regular file: a symlink, FIFO, device or directory is
// refused before it is opened, so it can neither be followed nor block the read. A missing
// file returns an error matching fs.ErrNotExist. Errors name the file's base name only,
// never its full path (pointer files put repo text into paths) or its content.
func readRegularFile(path string) ([]byte, error) {
	name := filepath.Base(path)
	before, err := os.Lstat(path)
	if err != nil {
		return nil, readError(name, err)
	}
	if !before.Mode().IsRegular() {
		return nil, readError(name, errNotRegularFile)
	}
	return readChecked(path, before)
}

// readFollowingSymlinks reads an operator-owned config file of at most maxReadBytes. Unlike
// readRegularFile it follows symlinks (a Kubernetes ConfigMap mount is one), but the file it
// reaches must still be regular. The file is opened first (nonBlockFlag keeps a FIFO from
// blocking the open) and the opened descriptor is checked, so nothing can be swapped in
// between the check and the read. A missing file returns an error matching fs.ErrNotExist;
// an oversize file is an error, never a truncated read. Errors name the base name only.
func readFollowingSymlinks(path string) ([]byte, error) {
	name := filepath.Base(path)
	f, err := os.OpenFile(path, os.O_RDONLY|nonBlockFlag, 0) //nolint:gosec // G304: the operator chooses the path in their own config
	if err != nil {
		return nil, readError(name, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, readError(name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, readError(name, errNotRegularFile)
	}
	return readCapped(f, name)
}

// readChecked opens path and reads it only if it is still the file Lstat saw as before.
// readOpenFlags keep a FIFO swapped in after the Lstat from blocking the open and a symlink
// swapped in from being followed.
func readChecked(path string, before fs.FileInfo) ([]byte, error) {
	name := filepath.Base(path)
	f, err := os.OpenFile(path, os.O_RDONLY|readOpenFlags, 0) //nolint:gosec // G304: a regular file (Lstat-checked) under the operator's --repos dir or --company-file
	if err != nil {
		return nil, readError(name, err)
	}
	defer func() { _ = f.Close() }()
	after, err := f.Stat()
	if err != nil {
		return nil, readError(name, err)
	}
	// SameFile alone is not enough: a FIFO swapped in can reuse the checked file's inode.
	if !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return nil, readError(name, errFileChanged)
	}
	return readCapped(f, name)
}

// readCapped reads f to its end. A file over maxReadBytes is an error, not a truncated read.
func readCapped(f *os.File, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(f, maxReadBytes+1))
	if err != nil {
		return nil, readError(name, err)
	}
	if len(data) > maxReadBytes {
		return nil, readError(name, errFileTooLarge)
	}
	return data, nil
}

// readError wraps err under the file's base name. It drops the path of an *fs.PathError,
// keeping the underlying error, so a missing file still matches fs.ErrNotExist.
func readError(name string, err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathErr.Err
	}
	return fmt.Errorf("read %s: %w", name, err)
}
