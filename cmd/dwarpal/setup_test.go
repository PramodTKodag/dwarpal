package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSetupCreatesEverythingAndPrintsNextSteps(t *testing.T) {
	env, dirs := soloHome(t)
	r := runCLI(t, env, "setup", "--yes")
	if r.err != nil {
		t.Fatalf("setup: %v\n%s", r.err, r.stderr)
	}
	cfgPath := soloConfigPath(dirs)
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("dwarpal.yaml not written: %v", err)
	}
	tokenPath := tokenFilePath(cfgPath)
	if mode(t, tokenPath) != 0o600 {
		t.Fatal("ingest-token is not 0600")
	}
	got := readJSON(t, settingsPathIn(env))
	envBlock, _ := got["env"].(map[string]any)
	if envBlock["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://127.0.0.1:4318" {
		t.Fatalf("endpoint = %v", envBlock["OTEL_EXPORTER_OTLP_ENDPOINT"])
	}
	if h, _ := got["otelHeadersHelper"].(string); !strings.Contains(h, " client token --config '") {
		t.Fatalf("helper = %q", h)
	}
	for _, want := range []string{"dwarpal serve", "claude --permission-mode default", "dwarpal doctor", "dwarpal report --repos"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("next steps lack %q:\n%s", want, r.stdout)
		}
	}
	token, err := readTokenFile(tokenPath)
	if err != nil || token == "" {
		t.Fatalf("read token file: %v", err)
	}
	if strings.Contains(r.stdout+r.stderr, token) {
		t.Fatal("setup printed the ingest token")
	}
}

func TestSetupRerunChangesNothing(t *testing.T) {
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "setup", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	tokenPath := tokenFilePath(soloConfigPath(dirs))
	settingsBefore, err := os.ReadFile(settingsPathIn(env))
	if err != nil {
		t.Fatal(err)
	}
	tokenBefore, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "setup", "--yes")
	if r.err != nil {
		t.Fatalf("second setup: %v\n%s", r.err, r.stderr)
	}
	settingsAfter, _ := os.ReadFile(settingsPathIn(env))
	tokenAfter, _ := os.ReadFile(tokenPath)
	if string(settingsBefore) != string(settingsAfter) || string(tokenBefore) != string(tokenAfter) {
		t.Fatal("second setup changed the settings or the token file")
	}
	if !strings.Contains(r.stdout, "nothing to change") {
		t.Fatalf("second setup did not say nothing to change:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "dwarpal serve") {
		t.Fatalf("second setup printed no next steps:\n%s", r.stdout)
	}
}

func TestSetupDeclinedLeavesSettingsAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /dev/null as a character device")
	}
	env, dirs := soloHome(t)
	// A character device is the one non-pty stdin that confirm treats as a terminal; at EOF it
	// reads an empty answer, which is a decline.
	tty, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tty.Close() }()
	var stdout, stderr syncBuffer
	err = run(context.Background(), []string{"setup"}, func(k string) string { return env[k] }, tty, &stdout, &stderr)
	if !errors.Is(err, errNotConfirmed) {
		t.Fatalf("err = %v, want errNotConfirmed", err)
	}
	notExist(t, settingsPathIn(env), "settings file after a declined prompt")
	cfgPath := soloConfigPath(dirs)
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("init's config was not kept: %v", err)
	}
	if _, err := os.Stat(tokenFilePath(cfgPath)); err != nil {
		t.Fatalf("init's token was not kept: %v", err)
	}
	if strings.Contains(stdout.String(), "claude --permission-mode default") {
		t.Fatal("printed next steps after a declined prompt")
	}
}

func TestSetupNeedsYesWithoutTerminal(t *testing.T) {
	env, dirs := soloHome(t)
	r := runCLI(t, env, "setup")
	if !errors.Is(r.err, errConfirmationRequired) {
		t.Fatalf("err = %v, want errConfirmationRequired", r.err)
	}
	notExist(t, settingsPathIn(env), "settings file without confirmation")
	if _, err := os.Stat(tokenFilePath(soloConfigPath(dirs))); err != nil {
		t.Fatalf("init's token was not kept: %v", err)
	}
}

func TestSetupStopsWhenInitFails(t *testing.T) {
	env, dirs := soloHome(t)
	// A token file inside data_dir makes init refuse before anything is written.
	dataDir := dirs.Config
	r := runCLI(t, env, "setup", "--yes", "--data-dir", dataDir)
	if !errors.Is(r.err, errTokenInsideDataDir) {
		t.Fatalf("err = %v, want errTokenInsideDataDir", r.err)
	}
	notExist(t, settingsPathIn(env), "settings file after a failed init")
}

func TestSetupHonoursDataDirAndConfigFlags(t *testing.T) {
	env, _ := soloHome(t)
	base := t.TempDir()
	cfgPath := filepath.Join(base, "cfg", "dwarpal.yaml")
	dataDir := filepath.Join(base, "data")
	r := runCLI(t, env, "setup", "--yes", "--config", cfgPath, "--data-dir", dataDir)
	if r.err != nil {
		t.Fatalf("setup: %v\n%s", r.err, r.stderr)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(raw), dataDir) {
		t.Fatalf("config does not name the --data-dir (err %v)", err)
	}
	if _, err := os.Stat(tokenFilePath(cfgPath)); err != nil {
		t.Fatalf("token not next to the --config file: %v", err)
	}
	if _, err := os.Stat(settingsPathIn(env)); errors.Is(err, fs.ErrNotExist) {
		t.Fatal("settings not written")
	}
}

func TestRootListsSetup(t *testing.T) {
	root := newRootCmd(func(string) string { return "" }, strings.NewReader(""), &syncBuffer{}, &syncBuffer{})
	cmd, _, err := root.Find([]string{"setup"})
	if err != nil || cmd.Name() != "setup" {
		t.Fatalf("root has no setup command (err %v)", err)
	}
	if cmd.Flags().Lookup("yes") == nil || cmd.Flags().Lookup("data-dir") == nil {
		t.Fatal("setup lacks --yes or --data-dir")
	}
	for _, banned := range []string{"replace-config", "replace-token", "dry-run"} {
		if cmd.Flags().Lookup(banned) != nil {
			t.Errorf("setup has --%s", banned)
		}
	}
}
