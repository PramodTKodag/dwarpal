package service

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var update = flag.Bool("update", false, "update golden files")

func spec(goos, home string) Spec {
	return Spec{GOOS: goos, Home: home, UID: 501, Executable: "/opt/my apps/dwarpal",
		ConfigPath: home + "/Library/Application Support/dwarpal/dwarpal.yaml"}
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Fatalf("%s (-want +got):\n%s", name, diff)
	}
}

func TestNewLaunchAgent(t *testing.T) {
	u, err := New(spec("darwin", "/Users/a"))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "launchagent.plist", u.Content)
	if u.Path != "/Users/a/Library/LaunchAgents/io.github.pramodtkodag.dwarpal.plist" {
		t.Errorf("path = %s", u.Path)
	}
	if u.EnableCommand != "launchctl bootstrap gui/501 '/Users/a/Library/LaunchAgents/io.github.pramodtkodag.dwarpal.plist'" {
		t.Errorf("enable = %s", u.EnableCommand)
	}
	if u.DisableCommand != "launchctl bootout gui/501/io.github.pramodtkodag.dwarpal" {
		t.Errorf("disable = %s", u.DisableCommand)
	}
}

func TestNewSystemdUnit(t *testing.T) {
	s := spec("linux", "/home/a")
	s.ConfigPath = "/home/a/.config/dwarpal/dwarpal 100%.yaml"
	u, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "dwarpal.service", u.Content)
	if u.Path != "/home/a/.config/systemd/user/dwarpal.service" {
		t.Errorf("path = %s", u.Path)
	}
	if u.EnableCommand != "systemctl --user enable --now dwarpal.service" || u.DisableCommand != "systemctl --user disable --now dwarpal.service" {
		t.Errorf("commands = %q, %q", u.EnableCommand, u.DisableCommand)
	}
	s.XDGConfigHome = "/xdg"
	if u, _ := New(s); u.Path != "/xdg/systemd/user/dwarpal.service" {
		t.Errorf("XDG path = %s", u.Path)
	}
}

func TestSystemdQuoteEscapes(t *testing.T) {
	got := systemdQuote("/home/a/x\ny\"z w%$v\\")
	if want := `"/home/a/x\x0ay\"z w%%$$v\\"`; got != want {
		t.Fatalf("systemdQuote = %s, want %s", got, want)
	}
	s := spec("linux", "/home/a")
	s.ConfigPath = "/home/a/x\nExecStartPre=/bin/sh -c evil"
	u, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(u.Content)) {
		if strings.HasPrefix(line, "ExecStartPre") {
			t.Fatalf("a newline in the path started a unit line:\n%s", u.Content)
		}
	}
}

func TestFileErrorsNameNoPath(t *testing.T) {
	home := t.TempDir()
	u, err := New(spec("linux", home))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0o700) })
	if _, err := Install(u); err == nil || strings.Contains(err.Error(), home) {
		t.Fatalf("Install into a read-only home: %v", err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(u.Path, "x"), 0o700); err != nil { // a non-empty dir cannot be removed
		t.Fatal(err)
	}
	if err := Uninstall(u); err == nil || strings.Contains(err.Error(), home) {
		t.Fatalf("Uninstall of a directory: %v", err)
	}
}

func TestNewRefusesOtherSystems(t *testing.T) {
	if _, err := New(spec("windows", "/home/a")); !errors.Is(err, ErrUnsupportedOS) {
		t.Fatalf("err = %v, want ErrUnsupportedOS", err)
	}
}

func TestUnitsHoldNoSecrets(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		u, _ := New(spec(goos, "/home/a"))
		for _, secret := range []string{"dwp_", "ingest-token", "Authorization", "Bearer"} {
			if strings.Contains(string(u.Content), secret) {
				t.Errorf("%s unit contains %q", goos, secret)
			}
		}
	}
}

func TestInstallAndUninstall(t *testing.T) {
	home := t.TempDir()
	u, err := New(spec("linux", home))
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := Install(u); err != nil || !changed {
		t.Fatalf("Install = %v, %v", changed, err)
	}
	if info, err := os.Stat(u.Path); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("unit file: %v", err)
	}
	if changed, err := Install(u); err != nil || changed {
		t.Fatalf("second Install = %v, %v; want unchanged", changed, err)
	}
	link := filepath.Join(filepath.Dir(u.Path), "default.target.wants", "dwarpal.service")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(u.Path, link); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(u); !errors.Is(err, ErrStillEnabled) {
		t.Fatalf("Uninstall while enabled: %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(u); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(u); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("second Uninstall: %v", err)
	}
}

func TestLaunchAgentEscapesXML(t *testing.T) {
	s := spec("darwin", "/Users/a")
	s.Executable = "/opt/a&b/<dwarpal>"
	u, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(u.Content), "<string>/opt/a&amp;b/&lt;dwarpal&gt;</string>") {
		t.Fatalf("executable not XML-escaped:\n%s", u.Content)
	}
}

func TestNewNeedsAbsoluteHome(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		if _, err := New(spec(goos, "")); !errors.Is(err, ErrNoHome) {
			t.Errorf("%s with no home: err = %v, want ErrNoHome", goos, err)
		}
	}
}

func TestInstallRefusesSymlinkAtDestination(t *testing.T) {
	home := t.TempDir()
	u, err := New(spec("linux", home))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(u.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, u.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(u); !errors.Is(err, ErrUnitSymlink) {
		t.Fatalf("Install over a symlink: %v, want ErrUnitSymlink", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Fatalf("the symlink target was written: %q", got)
	}
}

func TestInstallRefusesDifferentUnit(t *testing.T) {
	home := t.TempDir()
	u, err := New(spec("linux", home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Install(u); err != nil {
		t.Fatal(err)
	}
	installed := string(u.Content)
	u.Content = append(u.Content, "# changed\n"...)
	changed, err := Install(u)
	if !errors.Is(err, ErrUnitDiffers) || changed {
		t.Fatalf("Install over a different unit = %v, %v; want ErrUnitDiffers", changed, err)
	}
	if strings.Contains(err.Error(), home) {
		t.Fatalf("error names a path: %v", err)
	}
	if got, _ := os.ReadFile(u.Path); string(got) != installed {
		t.Fatalf("the existing unit was touched:\n%s", got)
	}
	assertOnlyUnitIn(t, u)
}

func TestInstallLeavesNoTempFile(t *testing.T) {
	u, err := New(spec("linux", t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Install(u); err != nil {
		t.Fatal(err)
	}
	assertOnlyUnitIn(t, u)
	if info, err := os.Stat(u.Path); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("unit file mode: %v", err)
	}
}

// Install over a directory at the unit path fails and leaves the directory as it was.
func TestInstallOverDirectoryFailsAndLeavesIt(t *testing.T) {
	u, err := New(spec("linux", t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(u.Path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(u); err == nil {
		t.Fatal("Install over a directory succeeded")
	}
	if info, err := os.Stat(filepath.Join(u.Path, "x")); err != nil || !info.IsDir() {
		t.Fatalf("the directory at the unit path was touched: %v", err)
	}
	assertOnlyUnitIn(t, u)
}

// writeUnitAtomic creates its temp file first and fails at the rename when the target is a
// non-empty directory, so this is the path that must remove the temp file.
func TestWriteUnitAtomicRemovesTempFileWhenRenameFails(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dwarpal.service")
	if err := os.MkdirAll(filepath.Join(target, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := writeUnitAtomic(target, []byte("unit\n"))
	if err == nil {
		t.Fatal("writeUnitAtomic over a non-empty directory succeeded")
	}
	if wrapped := unitFileError("service install", err); strings.Contains(wrapped.Error(), dir) {
		t.Fatalf("error names a path: %v", wrapped)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "dwarpal.service" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("folder holds %v after a failed write, want only the directory at the target", names)
	}
}

// assertOnlyUnitIn fails when the unit's directory holds anything but the unit file, such as a
// leftover temp file.
func assertOnlyUnitIn(t *testing.T, u Unit) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(u.Path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(u.Path) {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("unit directory holds %v, want only the unit", names)
	}
}

func TestSupported(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		if err := Supported(goos); err != nil {
			t.Errorf("Supported(%s) = %v", goos, err)
		}
	}
	if err := Supported("windows"); !errors.Is(err, ErrUnsupportedOS) {
		t.Errorf("Supported(windows) = %v, want ErrUnsupportedOS", err)
	}
}
