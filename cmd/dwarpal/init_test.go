package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
)

// soloHome returns an env with a fresh HOME and the per-user dirs it implies, or skips.
func soloHome(t *testing.T) (map[string]string, config.UserDirs) {
	t.Helper()
	env := map[string]string{"HOME": t.TempDir()}
	dirs, err := config.ResolveUserDirs(runtime.GOOS, func(k string) string { return env[k] })
	if errors.Is(err, config.ErrNoUserDirs) {
		t.Skip("no per-user directories on " + runtime.GOOS)
	}
	return env, dirs
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestInitCreatesSoloSetup(t *testing.T) {
	env, dirs := soloHome(t)
	r := runCLI(t, env, "init")
	if r.err != nil {
		t.Fatalf("init: %v\n%s", r.err, r.stderr)
	}
	cfgPath := filepath.Join(dirs.Config, config.ConfigFileName)
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	for path, want := range map[string]os.FileMode{dirs.Config: 0o700, dirs.Data: 0o700, cfgPath: 0o600, tokenPath: 0o600} {
		if got := mode(t, path); got != want {
			t.Errorf("%s mode %v, want %v", filepath.Base(path), got, want)
		}
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:4318" || cfg.DataDir != dirs.Data || cfg.Learn.MinDevelopers != 1 || cfg.Learn.MinCalls != 3 {
		t.Fatalf("config = %+v", cfg)
	}
	token, err := readTokenFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if storedTokenHash(t, dirs.Data) != ingest.HashToken(token) {
		t.Fatal("stored hash does not match the token file")
	}
	assertTokenNowhere(t, token, dirs.Data, r)
}

func TestInitIsIdempotent(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	cfgBefore, _ := os.ReadFile(filepath.Join(dirs.Config, config.ConfigFileName))
	tokBefore, _ := os.ReadFile(filepath.Join(dirs.Config, config.TokenFileName))
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatalf("second init: %v", r.err)
	}
	cfgAfter, _ := os.ReadFile(filepath.Join(dirs.Config, config.ConfigFileName))
	tokAfter, _ := os.ReadFile(filepath.Join(dirs.Config, config.TokenFileName))
	if !bytes.Equal(cfgBefore, cfgAfter) || !bytes.Equal(tokBefore, tokAfter) {
		t.Fatal("second init changed the config or the token")
	}
}

func TestInitNeverReplacesConfigWithoutFlag(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	cfgPath := filepath.Join(dirs.Config, config.ConfigFileName)
	edited := "listen: 127.0.0.1:4318\ndata_dir: " + dirs.Data + "\nlearn:\n  min_calls: 5\n"
	writeTestFile(t, cfgPath, edited)
	runCLI(t, env, "init")
	if got, _ := os.ReadFile(cfgPath); string(got) != edited {
		t.Fatal("init replaced an existing config without --replace-config")
	}
	if r := runCLI(t, env, "init", "--replace-config"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, _ := os.ReadFile(cfgPath); string(got) == edited {
		t.Fatal("--replace-config kept the old config")
	}
}

func TestInitReplaceToken(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	old, _ := readTokenFile(tokenPath)
	if r := runCLI(t, env, "init", "--replace-token"); r.err != nil {
		t.Fatal(r.err)
	}
	fresh, err := readTokenFile(tokenPath)
	if err != nil || fresh == old || storedTokenHash(t, dirs.Data) != ingest.HashToken(fresh) {
		t.Fatalf("token not replaced (err %v)", err)
	}
}

func TestInitRefusesMismatchedTokenFile(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	if err := writeFileAtomic(tokenPath, []byte(fileToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "init")
	if !errors.Is(r.err, errTokenMismatch) || strings.Contains(r.stderr, fileToken) {
		t.Fatalf("err = %v; stderr %q", r.err, r.stderr)
	}
}

func TestInitRefusesTokenInsideDataDir(t *testing.T) {
	env, dirs := soloHome(t)
	r := runCLI(t, env, "init", "--data-dir", dirs.Config)
	if !errors.Is(r.err, errTokenInsideDataDir) {
		t.Fatalf("err = %v, want errTokenInsideDataDir", r.err)
	}
	if _, err := os.Stat(filepath.Join(dirs.Config, config.TokenFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("wrote a token file despite refusing")
	}
}

func TestInitStoredHashWithoutTokenFile(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	if err := os.Remove(filepath.Join(dirs.Config, config.TokenFileName)); err != nil {
		t.Fatal(err)
	}
	if r := runCLI(t, env, "init"); !errors.Is(r.err, errTokenFileMissing) {
		t.Fatalf("err = %v, want errTokenFileMissing", r.err)
	}
	// --replace-token is the recovery path for a lost token file.
	if r := runCLI(t, env, "init", "--replace-token"); r.err != nil {
		t.Fatalf("init --replace-token: %v", r.err)
	}
	token, err := readTokenFile(filepath.Join(dirs.Config, config.TokenFileName))
	if err != nil || storedTokenHash(t, dirs.Data) != ingest.HashToken(token) {
		t.Fatalf("recovered token file does not match the stored hash (err %v)", err)
	}
}

func TestInitOnWindowsNeedsExplicitPaths(t *testing.T) {
	if _, err := config.ResolveUserDirs("windows", func(string) string { return "/home/a" }); !errors.Is(err, config.ErrNoUserDirs) {
		t.Fatalf("ResolveUserDirs(windows) = %v, want ErrNoUserDirs", err)
	}
	home := t.TempDir()
	err := testGlobals("windows", map[string]string{"HOME": home}).runInit(context.Background(), initOptions{})
	if !errors.Is(err, config.ErrNoUserDirs) || !strings.Contains(err.Error(), "pass --config") {
		t.Fatalf("init on windows = %v, want ErrNoUserDirs telling the user to pass --config", err)
	}
	g := testGlobals("windows", map[string]string{configEnv: filepath.Join(home, "dwarpal.yaml")})
	if err := g.runInit(context.Background(), initOptions{}); !errors.Is(err, config.ErrNoUserDirs) || !strings.Contains(err.Error(), "pass --data-dir") || strings.Contains(err.Error(), "--config") {
		t.Fatalf("init on windows without --data-dir = %v, want ErrNoUserDirs asking only for --data-dir", err)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("init on windows created %d entries before refusing", len(entries))
	}
}

// assertTokenNowhere fails if the token appears in the data dir, stdout, stderr or the error.
func assertTokenNowhere(t *testing.T, token, dataDir string, r result) {
	t.Helper()
	if strings.Contains(r.stdout, token) || strings.Contains(r.stderr, token) || (r.err != nil && strings.Contains(r.err.Error(), token)) {
		t.Error("token printed")
	}
	_ = filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if body, _ := os.ReadFile(path); bytes.Contains(body, []byte(token)) {
			t.Errorf("%s holds the plaintext token", filepath.Base(path))
		}
		return nil
	})
}

// A kept config may name a relative data_dir. It resolves against the working directory, as
// store.Open does, and the token file must still stay out of it.
func TestInitRefusesTokenInsideRelativeDataDir(t *testing.T) {
	env, _ := soloHome(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, config.ConfigFileName), "listen: 127.0.0.1:4318\ndata_dir: .\n")
	t.Chdir(dir)
	r := runCLI(t, env, "--config", config.ConfigFileName, "init")
	if !errors.Is(r.err, errTokenInsideDataDir) {
		t.Fatalf("err = %v, want errTokenInsideDataDir", r.err)
	}
	if _, err := os.Stat(filepath.Join(dir, config.TokenFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("wrote a token file inside a relative data_dir")
	}
}

// within fails closed: a path it cannot relate to dir counts as inside.
func TestWithinFailsClosedWhenPathsCannotBeRelated(t *testing.T) {
	if !within("relative/dir", filepath.Join(t.TempDir(), "ingest-token")) {
		t.Fatal("within reported a token path as outside a data dir it could not compare")
	}
	if within(filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")) {
		t.Fatal("within reported unrelated absolute paths as inside")
	}
}

// setup has no --replace-config flag, so the hint names the command that has it; without the
// same --data-dir, init --replace-config would rewrite the config to the default directory.
func TestInitAnotherDataDirHintNamesInitReplaceConfig(t *testing.T) {
	env, _ := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatal(r.err)
	}
	r := runCLI(t, env, "init", "--data-dir", filepath.Join(t.TempDir(), "elsewhere"))
	if !errors.Is(r.err, errConfigDataDirExists) {
		t.Fatalf("err = %v, want errConfigDataDirExists", r.err)
	}
	if want := "run dwarpal init --replace-config with the same --data-dir to rewrite it"; !strings.Contains(r.err.Error(), want) {
		t.Fatalf("err = %q, want it to say %q", r.err, want)
	}
}
