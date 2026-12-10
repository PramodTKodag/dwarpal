package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
)

func settingsPathIn(env map[string]string) string {
	return filepath.Join(env["HOME"], ".claude", "settings.json")
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func initedHome(t *testing.T) (map[string]string, config.UserDirs) {
	t.Helper()
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatal(r.err)
	}
	return env, dirs
}

func soloConfigPath(dirs config.UserDirs) string {
	return filepath.Join(dirs.Config, config.ConfigFileName)
}

func notExist(t *testing.T, path, what string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s exists (err %v)", what, err)
	}
}

func TestClientSetupWritesSettingsAndIsIdempotent(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	r := runCLI(t, env, "client", "setup", "--yes")
	if r.err != nil {
		t.Fatalf("setup: %v\n%s", r.err, r.stderr)
	}
	path := settingsPathIn(env)
	got := readJSON(t, path)
	envBlock := got["env"].(map[string]any)
	if envBlock["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://127.0.0.1:4318" {
		t.Fatalf("endpoint = %v", envBlock["OTEL_EXPORTER_OTLP_ENDPOINT"])
	}
	if h, _ := got["otelHeadersHelper"].(string); !strings.Contains(h, " client token --config '") {
		t.Fatalf("helper = %q", h)
	}
	if _, ok := envBlock["OTEL_EXPORTER_OTLP_HEADERS"]; ok {
		t.Fatal("token header written into settings")
	}
	if mode(t, settingsCreatedPath(cfgPath)) != 0o600 {
		t.Fatal("created marker is not 0600")
	}
	notExist(t, settingsBackupPath(cfgPath), "backup of a file that did not exist")
	before, _ := os.ReadFile(path)
	r = runCLI(t, env, "client", "setup", "--yes")
	after, _ := os.ReadFile(path)
	if r.err != nil || string(before) != string(after) || !strings.Contains(r.stdout, "nothing to change") {
		t.Fatalf("second setup: %v, changed %v, stdout %q", r.err, string(before) != string(after), r.stdout)
	}
}

func TestClientSetupNeedsYesWithoutTerminal(t *testing.T) {
	env, _ := initedHome(t)
	r := runCLI(t, env, "client", "setup")
	if !errors.Is(r.err, errConfirmationRequired) {
		t.Fatalf("err = %v, want errConfirmationRequired", r.err)
	}
	if _, err := os.Stat(settingsPathIn(env)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("wrote settings without confirmation")
	}
}

func TestClientSetupDryRunWritesNothing(t *testing.T) {
	env, _ := initedHome(t)
	r := runCLI(t, env, "client", "setup", "--dry-run")
	if r.err != nil || !strings.Contains(r.stdout, "+++ b/.claude/settings.json") {
		t.Fatalf("dry run: %v\n%s", r.err, r.stdout)
	}
	if _, err := os.Stat(filepath.Dir(settingsPathIn(env))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("dry run created files")
	}
}

func TestClientSetupKeepsUnknownKeysAndMasksSecrets(t *testing.T) {
	env, _ := initedHome(t)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, `{"model":"opus","env":{"ANTHROPIC_API_KEY":"sk-ant-s3cret","OTEL_EXPORTER_OTLP_ENDPOINT":"http://old:1"}}`)
	r := runCLI(t, env, "client", "setup", "--yes")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if strings.Contains(r.stdout+r.stderr, "sk-ant-s3cret") {
		t.Fatal("printed an env secret")
	}
	if !strings.Contains(r.stdout, "replace env.OTEL_EXPORTER_OTLP_ENDPOINT") {
		t.Fatalf("conflict not shown:\n%s", r.stdout)
	}
	got := readJSON(t, path)
	if got["model"] != "opus" || got["env"].(map[string]any)["ANTHROPIC_API_KEY"] != "sk-ant-s3cret" {
		t.Fatalf("lost keys: %v", got)
	}
}

func TestClientSetupRefusesInvalidJSON(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const broken = `{"apiKey": "s3cret",}`
	writeTestFile(t, path, broken)
	r := runCLI(t, env, "client", "setup", "--yes")
	if !errors.Is(r.err, export.ErrInvalidSettings) || strings.Contains(r.stderr, "s3cret") {
		t.Fatalf("err = %v, stderr %q", r.err, r.stderr)
	}
	if got, _ := os.ReadFile(path); string(got) != broken {
		t.Fatal("changed an invalid file")
	}
	notExist(t, settingsBackupPath(cfgPath), "backup written while refusing")
	notExist(t, settingsCreatedPath(cfgPath), "created marker written while refusing")
}

func TestClientSetupRefusesSymlinkedSettings(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	real := filepath.Join(t.TempDir(), "dotfiles-settings.json")
	const original = `{"model":"opus"}`
	writeTestFile(t, real, original)
	link := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "client", "setup", "--yes")
	if !errors.Is(r.err, errSettingsSymlink) || strings.Contains(r.err.Error(), real) {
		t.Fatalf("err = %v, want errSettingsSymlink without the path", r.err)
	}
	if got, _ := os.ReadFile(real); string(got) != original {
		t.Fatal("wrote through the symlink")
	}
	notExist(t, settingsCreatedPath(cfgPath), "created marker")
}

func TestCommitSettingsAbortsWhenFileChanged(t *testing.T) {
	dir := t.TempDir()
	path, cfgPath := filepath.Join(dir, "settings.json"), filepath.Join(dir, "dwarpal.yaml")
	writeTestFile(t, path, `{"a":1}`)
	snap, err := readSettingsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, `{"a":2}`)
	if err := commitSettings(snap, []byte(`{"b":1}`), cfgPath); !errors.Is(err, errSettingsChanged) {
		t.Fatalf("err = %v, want errSettingsChanged", err)
	}
	if got, _ := os.ReadFile(path); string(got) != `{"a":2}` {
		t.Fatal("overwrote a file that changed")
	}
	notExist(t, settingsBackupPath(cfgPath), "backup")
}

func TestClientUndoRestoresBackup(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const original = `{"model":"opus"}`
	writeTestFile(t, path, original)
	runCLI(t, env, "client", "setup", "--yes")
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Fatalf("undo restored %q", got)
	}
	notExist(t, settingsBackupPath(cfgPath), "backup after undo")
	if r := runCLI(t, env, "client", "undo", "--yes"); !errors.Is(r.err, errNoBackup) {
		t.Fatalf("second undo: %v, want errNoBackup", r.err)
	}
}

// A second setup (after the user edited the file) must not replace the original backup.
func TestClientSetupKeepsFirstBackup(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const original = `{"model":"opus"}`
	writeTestFile(t, path, original)
	runCLI(t, env, "client", "setup", "--yes")
	writeTestFile(t, path, `{"model":"sonnet"}`)
	if r := runCLI(t, env, "client", "setup", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, _ := os.ReadFile(settingsBackupPath(cfgPath)); string(got) != original {
		t.Fatalf("backup = %q, want the first original", got)
	}
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Fatalf("undo restored %q", got)
	}
}

// An existing empty file is backed up as empty and restored as an empty file, not removed.
func TestClientUndoRestoresEmptyFile(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "")
	runCLI(t, env, "client", "setup", "--yes")
	notExist(t, settingsCreatedPath(cfgPath), "created marker for an existing file")
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, err := os.ReadFile(path); err != nil || len(got) != 0 {
		t.Fatalf("undo: %q, %v; want the empty file back", got, err)
	}
}

func TestClientUndoRemovesFileSetupCreated(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	runCLI(t, env, "client", "setup", "--yes")
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	notExist(t, settingsPathIn(env), "settings file that did not exist before setup")
	notExist(t, settingsCreatedPath(cfgPath), "created marker after undo")
}

func TestClientFileErrorsNameNoPath(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, `{}`)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "client", "setup", "--yes")
	if r.err == nil || strings.Contains(r.err.Error(), env["HOME"]) {
		t.Fatalf("setup on an unreadable file: %v", r.err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	runCLI(t, env, "client", "setup", "--yes")
	if err := os.Chmod(settingsBackupPath(cfgPath), 0o000); err != nil {
		t.Fatal(err)
	}
	r = runCLI(t, env, "client", "undo", "--yes")
	if r.err == nil || strings.Contains(r.err.Error(), env["HOME"]) {
		t.Fatalf("undo with an unreadable backup: %v", r.err)
	}
}

func TestClientTokenPrintsHeaders(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	tokenPath := tokenFilePath(cfgPath)
	token, err := readTokenFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "client", "token")
	if r.err != nil || r.stdout != `{"Authorization":"Bearer `+token+`"}`+"\n" {
		t.Fatalf("client token: %v, %q", r.err, r.stdout)
	}
	if err := os.Chmod(tokenPath, 0o644); err != nil {
		t.Fatal(err)
	}
	r = runCLI(t, env, "client", "token")
	if !errors.Is(r.err, errTokenFileExposed) || strings.Contains(r.stdout+r.stderr, token) {
		t.Fatalf("exposed file: %v; output leaks token %v", r.err, strings.Contains(r.stdout+r.stderr, token))
	}
}

// The original otelHeadersHelper is a command that may embed a credential: undo restores it but
// never prints it, as setup never prints the helper it replaces.
func TestClientUndoMasksRestoredHelper(t *testing.T) {
	env, _ := initedHome(t)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const original = `{"otelHeadersHelper":"mytool --token s3cret-helper"}`
	writeTestFile(t, path, original)
	if r := runCLI(t, env, "client", "setup", "--yes"); r.err != nil || strings.Contains(r.stdout+r.stderr, "s3cret-helper") {
		t.Fatalf("setup: %v; leaked the replaced helper: %v", r.err, strings.Contains(r.stdout+r.stderr, "s3cret-helper"))
	}
	r := runCLI(t, env, "client", "undo", "--yes")
	if r.err != nil || strings.Contains(r.stdout+r.stderr, "s3cret-helper") {
		t.Fatalf("undo: %v; leaked the restored helper: %v\n%s", r.err, strings.Contains(r.stdout+r.stderr, "s3cret-helper"), r.stdout)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Fatalf("undo restored %q", got)
	}
}

// setupThenCorrupt runs client setup over original, then replaces the settings file with invalid
// JSON that holds a secret, as a hand edit that broke the file would.
func setupThenCorrupt(t *testing.T, original, corrupt string) (env map[string]string, path string) {
	t.Helper()
	env, _ = initedHome(t)
	path = settingsPathIn(env)
	if original != "" {
		writeTestFile(t, path, original)
	}
	if r := runCLI(t, env, "client", "setup", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	writeTestFile(t, path, corrupt)
	return env, path
}

const (
	corruptSettings  = `{"apiKeyHelper": "get-key s3cret-corrupt",}`
	unreadableNotice = "not one dwarpal can read"
	replaceNotice    = "restoring the original will replace it"
	removeNotice     = "undo will remove it"
)

func TestClientUndoRestoresOverInvalidCurrentSettings(t *testing.T) {
	const original = `{"model":"opus","apiKeyHelper":"get-key s3cret-original"}`
	env, path := setupThenCorrupt(t, original, corruptSettings)
	r := runCLI(t, env, "client", "undo", "--yes")
	if r.err != nil {
		t.Fatalf("undo: %v\n%s", r.err, r.stderr)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Fatalf("undo restored %q, want the original", got)
	}
	if strings.Count(r.stdout, unreadableNotice) != 1 || !strings.Contains(r.stdout, replaceNotice) {
		t.Fatalf("want one notice that the current file is unreadable and will be replaced:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, `+{"model":"opus","apiKeyHelper":"***"}`) {
		t.Fatalf("diff does not show the restored file as additions, masked:\n%s", r.stdout)
	}
	for _, leaked := range []string{"s3cret-corrupt", "s3cret-original"} {
		if strings.Contains(r.stdout+r.stderr, leaked) {
			t.Fatalf("output leaks %q:\n%s%s", leaked, r.stdout, r.stderr)
		}
	}
}

func TestClientUndoDryRunOverInvalidCurrentSettingsWritesNothing(t *testing.T) {
	env, path := setupThenCorrupt(t, `{"model":"opus"}`, corruptSettings)
	r := runCLI(t, env, "client", "undo", "--dry-run")
	if r.err != nil || !strings.Contains(r.stdout, unreadableNotice) || strings.Contains(r.stdout, "s3cret-corrupt") {
		t.Fatalf("dry-run: %v\n%s", r.err, r.stdout)
	}
	if got, _ := os.ReadFile(path); string(got) != corruptSettings {
		t.Fatalf("dry-run changed the file: %q", got)
	}
}

func TestClientUndoOverInvalidCurrentSettingsStillAsksFirst(t *testing.T) {
	env, path := setupThenCorrupt(t, `{"model":"opus"}`, corruptSettings)
	r := runCLI(t, env, "client", "undo") // stdin is not a terminal and there is no --yes
	if !errors.Is(r.err, errConfirmationRequired) {
		t.Fatalf("undo without --yes = %v, want errConfirmationRequired", r.err)
	}
	if got, _ := os.ReadFile(path); string(got) != corruptSettings {
		t.Fatalf("undo wrote before confirmation: %q", got)
	}
}

func TestClientUndoRemovesCreatedFileEvenWhenInvalid(t *testing.T) {
	env, path := setupThenCorrupt(t, "", corruptSettings)
	r := runCLI(t, env, "client", "undo", "--yes")
	if r.err != nil || !strings.Contains(r.stdout, unreadableNotice) || !strings.Contains(r.stdout, removeNotice) ||
		strings.Contains(r.stdout, replaceNotice) || strings.Contains(r.stdout, "s3cret-corrupt") {
		t.Fatalf("undo: %v\n%s", r.err, r.stdout)
	}
	notExist(t, path, "settings file that did not exist before setup")
}

func TestClientUndoWithValidCurrentSettingsPrintsNoNotice(t *testing.T) {
	env, _ := setupThenCorrupt(t, `{"model":"opus"}`, `{"model":"sonnet"}`)
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil || strings.Contains(r.stdout, unreadableNotice) {
		t.Fatalf("undo: %v\n%s", r.err, r.stdout)
	}
}

// Valid JSON that Dwarpal cannot read as settings (a duplicate key) gets the same notice.
func TestClientUndoNoticeCoversValidJSONThatIsNotReadableSettings(t *testing.T) {
	env, path := setupThenCorrupt(t, `{"model":"opus"}`, `{"model":"s3cret-dup","model":"s3cret-dup2"}`)
	r := runCLI(t, env, "client", "undo", "--yes")
	if r.err != nil || !strings.Contains(r.stdout, unreadableNotice) || strings.Contains(r.stdout, "s3cret-dup") {
		t.Fatalf("undo: %v\n%s", r.err, r.stdout)
	}
	if got, _ := os.ReadFile(path); string(got) != `{"model":"opus"}` {
		t.Fatalf("undo restored %q", got)
	}
}
