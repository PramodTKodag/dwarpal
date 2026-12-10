package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/service"
)

func TestServiceInstallWritesUnitAndPrintsCommand(t *testing.T) {
	env, dirs := initedHome(t)
	r := runCLI(t, env, "service", "install")
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.stderr)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want, err := service.New(service.Spec{
		GOOS: runtime.GOOS, Home: env["HOME"], UID: os.Getuid(),
		Executable: exe, ConfigPath: filepath.Join(dirs.Config, config.ConfigFileName),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(want.Path); err != nil || string(got) != string(want.Content) {
		t.Fatalf("unit file: %v", err)
	}
	if !strings.Contains(r.stdout, want.EnableCommand) || !strings.Contains(r.stdout, want.DisableCommand) {
		t.Fatalf("stdout lacks the enable or the stop command:\n%s", r.stdout)
	}
	if r := runCLI(t, env, "service", "install"); r.err != nil || !strings.Contains(r.stdout, "unchanged") {
		t.Fatalf("second install: %v\n%s", r.err, r.stdout)
	}
}

func TestServiceUninstallRemovesUnitAndPrintsStopCommand(t *testing.T) {
	env, _ := initedHome(t)
	if r := runCLI(t, env, "service", "install"); r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.stderr)
	}
	u, err := testGlobals(runtime.GOOS, env).serviceUnitFor(runtime.GOOS)
	if err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "service", "uninstall")
	if r.err != nil {
		t.Fatalf("uninstall: %v\n%s", r.err, r.stderr)
	}
	notExist(t, u.Path, "unit file")
	if !strings.Contains(r.stdout, u.DisableCommand) {
		t.Fatalf("stdout lacks the stop command:\n%s", r.stdout)
	}
	r = runCLI(t, env, "service", "uninstall")
	if !errors.Is(r.err, service.ErrNotInstalled) || !strings.Contains(r.err.Error(), u.DisableCommand) {
		t.Fatalf("second uninstall = %v, want ErrNotInstalled naming the stop command", r.err)
	}
}

func TestServiceUnitForUnsupportedOS(t *testing.T) {
	env := map[string]string{configEnv: filepath.Join(t.TempDir(), "dwarpal.yaml")}
	if _, err := testGlobals("windows", env).serviceUnitFor("windows"); !errors.Is(err, service.ErrUnsupportedOS) {
		t.Fatalf("err = %v, want ErrUnsupportedOS", err)
	}
}
