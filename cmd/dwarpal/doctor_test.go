package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// doctorSetup runs init and client setup in a temp HOME against a config whose listen is a
// live test server, and returns the env and dirs.
func doctorSetup(t *testing.T, serverUp bool, calls ...toolcall.Call) (map[string]string, config.UserDirs) {
	t.Helper()
	env, dirs := initedHome(t)
	st, err := store.Open(context.Background(), dirs.Data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if len(calls) > 0 {
		if err := st.UpsertCalls(context.Background(), calls); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(ingest.NewHandler(config.Defaults(), st, nil, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	if !serverUp {
		srv.Close()
	}
	writeTestFile(t, filepath.Join(dirs.Config, config.ConfigFileName),
		"listen: "+addr+"\ndata_dir: "+dirs.Data+"\nlearn:\n  min_developers: 1\n  min_calls: 3\n")
	if r := runCLI(t, env, "client", "setup", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	return env, dirs
}

func approved(id string) toolcall.Call {
	return frontendBash(id, "npm test a", toolcall.DecisionAccept, toolcall.SourceUserTemporary)
}

func TestDoctorAllGood(t *testing.T) {
	env, dirs := doctorSetup(t, true, approved("toolu_1"))
	r := runCLI(t, env, "doctor")
	if r.err != nil {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
	for _, want := range []string{"ok   server", "ok   token", "ok   client", "ok   events: 1 tool calls stored, last at "} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	token, _ := readTokenFile(filepath.Join(dirs.Config, config.TokenFileName))
	out := r.stdout + r.stderr
	for what, secret := range map[string]string{
		"token": token, "HOME": env["HOME"], "config dir": dirs.Config, "data dir": dirs.Data,
		"helper command": "client token",
	} {
		if strings.Contains(out, secret) {
			t.Errorf("doctor printed the %s", what)
		}
	}
}

func TestDoctorWritesNothing(t *testing.T) {
	env, dirs := doctorSetup(t, true, approved("toolu_1"))
	before := snapshotFiles(t, env["HOME"])
	if r := runCLI(t, env, "doctor"); r.err != nil {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
	after := snapshotFiles(t, env["HOME"])
	for path, content := range before {
		if got, ok := after[path]; !ok || got != content {
			t.Errorf("doctor changed %s", strings.TrimPrefix(path, env["HOME"]))
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok && !strings.HasSuffix(path, "-shm") {
			t.Errorf("doctor created %s in %s", strings.TrimPrefix(path, env["HOME"]), filepath.Base(dirs.Data))
		}
	}
}

// snapshotFiles maps every regular file under root to its content, except the SQLite databases,
// whose bytes the live test server may change.
func snapshotFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.Contains(filepath.Base(path), ".db") {
			files[path] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestDoctorWarnsWhenNothingWasApproved(t *testing.T) {
	env, _ := doctorSetup(t, true, frontendBash("toolu_1", "npm test a", toolcall.DecisionAccept, toolcall.SourceConfig))
	r := runCLI(t, env, "doctor")
	if r.err != nil || !strings.Contains(r.stdout, "warn events") || !strings.Contains(r.stdout, "--permission-mode default") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

func TestDoctorWarnsWhenNoEventsYet(t *testing.T) {
	env, _ := doctorSetup(t, true)
	r := runCLI(t, env, "doctor")
	if r.err != nil || !strings.Contains(r.stdout, "warn events: no tool calls stored yet") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

func TestDoctorFailsWhenServerDown(t *testing.T) {
	env, _ := doctorSetup(t, false)
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || code(r.err) != 1 || !strings.Contains(r.stdout, "FAIL server") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

func TestDoctorFailsWithoutClientSettings(t *testing.T) {
	env, _ := doctorSetup(t, true)
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || !strings.Contains(r.stdout, "FAIL client") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

func TestDoctorWarnsOnAStaticHeadersEnvWithoutPrintingIt(t *testing.T) {
	env, _ := doctorSetup(t, true)
	path := settingsPathIn(env)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "Authorization=Bearer static-secret-value"
	edited := strings.Replace(string(raw), `"env": {`, `"env": {"OTEL_EXPORTER_OTLP_HEADERS": "`+secret+`",`, 1)
	if edited == string(raw) {
		t.Fatalf("settings has no env block to edit:\n%s", raw)
	}
	writeTestFile(t, path, edited)
	r := runCLI(t, env, "doctor")
	if !strings.Contains(r.stdout, "warn client: env.OTEL_EXPORTER_OTLP_HEADERS") || strings.Contains(r.stdout+r.stderr, "static-secret-value") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

func TestDoctorWarnsWhenTheHelperIsStale(t *testing.T) {
	env, _ := doctorSetup(t, true)
	path := settingsPathIn(env)
	m := readJSON(t, path)
	m["otelHeadersHelper"] = "/somewhere/else/dwarpal client token"
	edited, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, string(edited))
	r := runCLI(t, env, "doctor")
	if r.err != nil || !strings.Contains(r.stdout, "warn client") || !strings.Contains(r.stdout, "restart Claude Code") ||
		strings.Contains(r.stdout, "somewhere") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

// Doctor is read-only: a missing data_dir is reported, not created.
func TestDoctorDoesNotCreateTheDataDir(t *testing.T) {
	env, dirs := initedHome(t)
	missing := filepath.Join(t.TempDir(), "no-data")
	writeTestFile(t, filepath.Join(dirs.Config, config.ConfigFileName), "listen: 127.0.0.1:1\ndata_dir: "+missing+"\n")
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || !strings.Contains(r.stdout, "FAIL data") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("doctor created data_dir")
	}
}

func TestDoctorFailsOnTokenMismatch(t *testing.T) {
	env, dirs := doctorSetup(t, true)
	if err := writeFileAtomic(filepath.Join(dirs.Config, config.TokenFileName), []byte(fileToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || !strings.Contains(r.stdout, "FAIL token") ||
		!strings.Contains(r.stdout, "restart Claude Code") || strings.Contains(r.stdout, fileToken) {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

func TestDoctorReportsInsecureDataDirWithoutThePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	env, dirs := doctorSetup(t, true)
	if err := os.Chmod(dirs.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || !strings.Contains(r.stdout, "FAIL data") || strings.Contains(r.stdout+r.stderr, dirs.Data) {
		t.Fatalf("doctor: %v\n%s%s", r.err, r.stdout, r.stderr)
	}
}
