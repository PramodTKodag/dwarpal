package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

var outputTime = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// readTree returns every file under root as slash-separated relative path → content.
func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		tree[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// requireOutEntries fails unless out holds exactly the wanted entry names (no .tmp-* leftovers).
func requireOutEntries(t *testing.T, out string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if diff := cmp.Diff(append([]string{}, want...), got); diff != "" {
		t.Errorf("out entries (-want +got):\n%s", diff)
	}
}

func TestWriteExportCreatesTimestampedDir(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	at := time.Date(2026, 12, 8, 17, 30, 5, 999, time.FixedZone("IST", 5*3600+1800))
	dir, err := writeExport(out, at, map[string][]byte{"a/b.txt": []byte("b\n")})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(out, "export-20261208T120005Z"); dir != want {
		t.Errorf("dir = %s, want %s", dir, want)
	}
	if diff := cmp.Diff(map[string]string{"a/b.txt": "b\n"}, readTree(t, dir)); diff != "" {
		t.Errorf("tree (-want +got):\n%s", diff)
	}
	for path, want := range map[string]os.FileMode{out: 0o700, dir: 0o700, filepath.Join(dir, "a"): 0o700, filepath.Join(dir, "a", "b.txt"): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", path, got, want)
		}
	}
}

func TestWriteExportKeepsEarlierExports(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	first, err := writeExport(out, outputTime, map[string][]byte{"x.txt": []byte("1")})
	if err != nil {
		t.Fatal(err)
	}
	second, err := writeExport(out, outputTime.Add(time.Second), map[string][]byte{"x.txt": []byte("2")})
	if err != nil {
		t.Fatal(err)
	}
	if got := readTree(t, first)["x.txt"]; got != "1" {
		t.Errorf("first export changed: x.txt = %q", got)
	}
	if got := readTree(t, second)["x.txt"]; got != "2" {
		t.Errorf("second export: x.txt = %q", got)
	}
	requireOutEntries(t, out, "export-20261208T120000Z", "export-20261208T120001Z")
}

func TestWriteExportRefusesExistingTimestamp(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	dir, err := writeExport(out, outputTime, map[string][]byte{"x.txt": []byte("1")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = writeExport(out, outputTime, map[string][]byte{"x.txt": []byte("2")})
	if !errors.Is(err, ErrExportExists) {
		t.Fatalf("err = %v, want ErrExportExists", err)
	}
	if strings.Contains(err.Error(), out) {
		t.Errorf("error leaks the output path: %v", err)
	}
	if got := readTree(t, dir)["x.txt"]; got != "1" {
		t.Errorf("existing export overwritten: x.txt = %q", got)
	}
	requireOutEntries(t, out, "export-20261208T120000Z")
}

// A symlink, a file or an empty directory at the destination must be refused, never replaced
// or followed (an empty directory would otherwise be silently replaced by the rename).
func TestWriteExportRefusesAnyExistingDestination(t *testing.T) {
	const name = "export-20261208T120000Z"
	outside := t.TempDir()
	cases := map[string]func(t *testing.T, dest string){
		"dangling symlink": func(t *testing.T, dest string) {
			if err := os.Symlink(filepath.Join(outside, "missing"), dest); err != nil {
				t.Fatal(err)
			}
		},
		"symlink to directory": func(t *testing.T, dest string) {
			if err := os.Symlink(outside, dest); err != nil {
				t.Fatal(err)
			}
		},
		"regular file": func(t *testing.T, dest string) {
			if err := os.WriteFile(dest, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"empty directory": func(t *testing.T, dest string) {
			if err := os.Mkdir(dest, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	}
	for label, plant := range cases {
		t.Run(label, func(t *testing.T) {
			out := t.TempDir()
			dest := filepath.Join(out, name)
			plant(t, dest)
			before, err := os.Lstat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := writeExport(out, outputTime, map[string][]byte{"x.txt": []byte("new")}); !errors.Is(err, ErrExportExists) {
				t.Fatalf("err = %v, want ErrExportExists", err)
			}
			after, err := os.Lstat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Errorf("destination was replaced")
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Errorf("write followed the symlink: entries=%v err=%v", entries, err)
			}
			requireOutEntries(t, out, name)
		})
	}
}

func TestWriteExportKeepsExistingOutDirMode(t *testing.T) {
	out := t.TempDir()
	if err := os.Chmod(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := writeExport(out, outputTime, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Errorf("existing --out mode changed to %o", got)
	}
}

func TestWriteExportRejectsUnsafePaths(t *testing.T) {
	for _, rel := range []string{"../escape", "/abs", "", ".", "a/../../escape", "a/../b", "a//b", "./a", "a/"} {
		out := filepath.Join(t.TempDir(), "o")
		_, err := writeExport(out, outputTime, map[string][]byte{"ok.txt": []byte("fine"), rel: nil})
		if err == nil {
			t.Errorf("writeExport accepted %q", rel)
			continue
		}
		if strings.Contains(err.Error(), out) {
			t.Errorf("error for %q leaks the output path: %v", rel, err)
		}
		if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("writeExport(%q) created the output dir before validating paths: %v", rel, err)
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(out), "escape")); err == nil {
			t.Errorf("writeExport(%q) wrote outside the output dir", rel)
		}
	}
}

// A failure after some files are written must leave neither a partial export-* folder nor a
// leaked .tmp-* directory. A file blocking a directory name makes the second write fail.
func TestWriteExportMidwayFailureLeavesNothingBehind(t *testing.T) {
	out := filepath.Join(t.TempDir(), "o")
	_, err := writeExport(out, outputTime, map[string][]byte{
		"a":     []byte("file"),
		"a/b":   []byte("blocked by file a"),
		"z.txt": []byte("later"),
	})
	if err == nil {
		t.Fatal("writeExport succeeded despite a path conflict")
	}
	if strings.Contains(err.Error(), out) {
		t.Errorf("error leaks the output path: %v", err)
	}
	requireOutEntries(t, out)
}

// Two names that differ only in case are one file on a case-insensitive filesystem (APFS,
// NTFS). The second write must fail, not silently replace the first file's content.
func TestWriteExportRefusesNamesThatCollideOnThisFilesystem(t *testing.T) {
	probe := t.TempDir()
	if err := os.WriteFile(filepath.Join(probe, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(probe, "X")); errors.Is(err, os.ErrNotExist) {
		t.Skip("the temp filesystem is case-sensitive")
	}
	out := filepath.Join(probe, "o")
	_, err := writeExport(out, outputTime, map[string][]byte{
		"repos/github.com/acme/Web/.claude/settings.json": []byte("upper"),
		"repos/github.com/acme/web/.claude/settings.json": []byte("lower"),
	})
	if err == nil {
		t.Fatal("writeExport merged two files whose names collide on this filesystem")
	}
	if strings.Contains(err.Error(), out) || strings.Contains(err.Error(), "acme") {
		t.Errorf("error leaks a path: %v", err)
	}
	requireOutEntries(t, out)
}

// writeNewFile is what makes the collision above fail; this runs on any filesystem.
func TestWriteNewFileRefusesAnExistingFile(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "settings.json")
	if err := writeNewFile(dest, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := writeNewFile(dest, []byte("second")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("err = %v, want os.ErrExist", err)
	}
	if got := readTree(t, filepath.Dir(dest))["settings.json"]; got != "first" {
		t.Errorf("existing file overwritten: %q", got)
	}
}

func TestWriteExportDoesNotLeakContentInErrors(t *testing.T) {
	out := filepath.Join(t.TempDir(), "o")
	_, err := writeExport(out, outputTime, map[string][]byte{"a": []byte("SECRET-TOKEN"), "a/b": []byte("SECRET-TOKEN")})
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Errorf("error leaks file content: %v", err)
	}
}

func TestContentSHAIsOrderIndependentAndPathSensitive(t *testing.T) {
	files := map[string][]byte{"x": []byte("1"), "y": []byte("2"), "z/w": []byte("3"), "m": []byte("4")}
	want := contentSHA(files)
	if len(want) != 64 {
		t.Fatalf("contentSHA length = %d, want 64", len(want))
	}
	for range 20 {
		if got := contentSHA(files); got != want {
			t.Fatalf("contentSHA not deterministic: %s vs %s", got, want)
		}
	}
	changes := map[string]map[string][]byte{
		"byte changed":      {"x": []byte("1"), "y": []byte("3"), "z/w": []byte("3"), "m": []byte("4")},
		"name changed":      {"x": []byte("1"), "y2": []byte("2"), "z/w": []byte("3"), "m": []byte("4")},
		"file removed":      {"x": []byte("1"), "y": []byte("2"), "z/w": []byte("3")},
		"content moved":     {"x": []byte("12"), "z/w": []byte("3"), "m": []byte("4")},
		"empty file added":  {"x": []byte("1"), "y": []byte("2"), "z/w": []byte("3"), "m": []byte("4"), "e": nil},
		"content to a name": {"x": []byte("1"), "y": []byte("2"), "z/w": []byte("3"), "m4": nil},
	}
	for label, changed := range changes {
		if contentSHA(changed) == want {
			t.Errorf("contentSHA unchanged after %s", label)
		}
	}
}
