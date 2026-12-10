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
	if os.Geteuid() == 0 {
		t.Skip("service install refuses root")
	}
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
	if os.Geteuid() == 0 {
		t.Skip("service install refuses root")
	}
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

func TestServiceInstallRefusesRoot(t *testing.T) {
	env, _ := initedHome(t)
	g := testGlobals(runtime.GOOS, env)
	u, err := g.serviceUnitFor(runtime.GOOS)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.runServiceInstall(runtime.GOOS, 0); !errors.Is(err, errServiceAsRoot) {
		t.Fatalf("install as root = %v, want errServiceAsRoot", err)
	}
	notExist(t, u.Path, "unit file")
	if err := g.runServiceInstall(runtime.GOOS, 501); err != nil {
		t.Fatalf("install as a regular user: %v", err)
	}
}

func TestServiceInstallOnWindowsIsUnsupportedBeforeConfigAndRoot(t *testing.T) {
	missingConfig := map[string]string{configEnv: filepath.Join(t.TempDir(), "missing", "dwarpal.yaml")}
	for name, env := range map[string]map[string]string{"missing config": missingConfig, "no config at all": {}} {
		for _, euid := range []int{0, -1, 501} {
			if err := testGlobals("windows", env).runServiceInstall("windows", euid); !errors.Is(err, service.ErrUnsupportedOS) {
				t.Errorf("%s, euid %d: err = %v, want ErrUnsupportedOS", name, euid, err)
			}
		}
	}
}

func TestServiceInstallRefusesDifferentUnit(t *testing.T) {
	env, _ := initedHome(t)
	g := testGlobals(runtime.GOOS, env)
	u, err := g.serviceUnitFor(runtime.GOOS)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(u.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(u.Path, []byte("someone else's unit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := g.runServiceInstall(runtime.GOOS, 501); !errors.Is(err, service.ErrUnitDiffers) {
		t.Fatalf("install over a different unit = %v, want ErrUnitDiffers", err)
	}
	if got, _ := os.ReadFile(u.Path); string(got) != "someone else's unit\n" {
		t.Fatalf("the existing unit was touched: %q", got)
	}
}
