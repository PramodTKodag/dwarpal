package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
)

var errHashStore = errors.New("store refused the hash")

func TestTokenRotateUpdatesTokenFile(t *testing.T) {
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatalf("init: %v", r.err)
	}
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	old, err := readTokenFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "--log-level", "debug", "token", "rotate")
	if r.err != nil {
		t.Fatalf("token rotate: %v\n%s", r.err, r.stderr)
	}
	printed := strings.TrimSpace(r.stdout)
	got, err := readTokenFile(tokenPath)
	if err != nil || got != printed || got == old {
		t.Fatalf("token file not updated to the printed token (err %v)", err)
	}
	if m := mode(t, tokenPath); m != 0o600 {
		t.Fatalf("token file mode %v, want 0600", m)
	}
	if storedTokenHash(t, dirs.Data) != ingest.HashToken(got) {
		t.Fatal("stored hash does not match the token file")
	}
	if strings.Count(r.stdout, got) != 1 {
		t.Fatal("rotate must print the token exactly once")
	}
	if !strings.Contains(r.stderr, "restart") {
		t.Errorf("rotate does not tell the user that running sessions keep the old token:\n%s", r.stderr)
	}
	r.stdout = "" // stdout is the one place rotate prints it, by design
	assertTokenNowhere(t, got, dirs.Data, r)
}

func TestTokenRotateWithoutTokenFileCreatesNone(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	if r := runCLI(t, nil, "--config", cfgPath, "token", "create"); r.err != nil {
		t.Fatal(r.err)
	}
	if r := runCLI(t, nil, "--config", cfgPath, "token", "rotate"); r.err != nil {
		t.Fatal(r.err)
	}
	if _, err := os.Lstat(tokenFilePath(cfgPath)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rotate created a token file (stat err %v)", err)
	}
}

// Branch 1: the new file cannot be staged. Nothing changes and no token is printed.
func TestTokenRotateStageFailureChangesNothing(t *testing.T) {
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatalf("init: %v", r.err)
	}
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	before, _ := os.ReadFile(tokenPath)
	hashBefore := storedTokenHash(t, dirs.Data)
	if err := os.Chmod(dirs.Config, 0o500); err != nil { // the temp file cannot be created
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dirs.Config, 0o700) })
	r := runCLI(t, env, "token", "rotate")
	if r.err == nil {
		t.Fatal("rotate succeeded although the token file could not be written")
	}
	if r.stdout != "" || strings.Contains(r.err.Error(), "dwp_") || strings.Contains(r.stderr, "dwp_") {
		t.Fatalf("a failed rotate leaked a token: stdout %q, err %v", r.stdout, r.err)
	}
	if after, _ := os.ReadFile(tokenPath); string(after) != string(before) || storedTokenHash(t, dirs.Data) != hashBefore {
		t.Fatal("a failed rotate changed the token file or the stored hash")
	}
}

// Branch 2: storing the hash fails. The staged file is removed and the token file is unchanged.
func TestReplaceTokenFileHashFailureChangesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.TokenFileName)
	writeTestFile(t, path, fileToken+"\n")
	_, err := replaceTokenFile(path, "dwp_new", func() error { return errHashStore })
	if !errors.Is(err, errHashStore) {
		t.Fatalf("err = %v, want the store error", err)
	}
	if got, _ := os.ReadFile(path); string(got) != fileToken+"\n" {
		t.Fatal("token file changed although the hash was not stored")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("staged file left behind: %d entries", len(entries))
	}
}

// Branch 3: the rename fails after the hash was stored. The caller learns the file is stale.
func TestReplaceTokenFileRenameFailureAfterHash(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.TokenFileName)
	writeTestFile(t, path, fileToken+"\n")
	hashStored := false
	updated, err := replaceTokenFile(path, "dwp_new", func() error {
		hashStored = true
		return os.Chmod(dir, 0o500) // the rename that follows is refused
	})
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if !hashStored || updated || !errors.Is(err, errTokenFileNotUpdated) || strings.Contains(err.Error(), dir) {
		t.Fatalf("hashStored %v, updated %v, err %v; want errTokenFileNotUpdated without the path", hashStored, updated, err)
	}
	if got, _ := os.ReadFile(path); string(got) != fileToken+"\n" {
		t.Fatal("token file changed although the rename failed")
	}
}

// After branch 3 the server accepts only the new token, so it is printed once, with recovery steps.
func TestFinishRotatePrintsTokenWhenFileIsStale(t *testing.T) {
	var stdout, stderr bytes.Buffer
	g := &globals{stdout: &stdout, stderr: &stderr}
	err := g.finishRotate("dwp_new", false, fmt.Errorf("token file: %w", errTokenFileNotUpdated))
	if !errors.Is(err, errTokenFileNotUpdated) || strings.Contains(err.Error(), "dwp_new") {
		t.Fatalf("err = %v, want errTokenFileNotUpdated without the token", err)
	}
	if strings.Count(stdout.String(), "dwp_new") != 1 || strings.Contains(stderr.String(), "dwp_new") {
		t.Fatalf("token must be on stdout exactly once: stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}

// init --replace-token installs a token file where none exists, in the same safe order: when the
// hash is refused, no token file is left behind.
func TestInstallTokenFileHashFailureLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.TokenFileName)
	if err := installTokenFile(path, "dwp_new", func() error { return errHashStore }); !errors.Is(err, errHashStore) {
		t.Fatalf("err = %v, want the store error", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a failed install left %d entries", len(entries))
	}
	if err := installTokenFile(path, "dwp_new", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "dwp_new\n" || mode(t, path) != 0o600 {
		t.Fatalf("installed file = %q", got)
	}
}
