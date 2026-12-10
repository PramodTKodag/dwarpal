package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fileToken = "dwp_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestReadTokenFile(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok")
	writeTestFile(t, ok, fileToken+"\n")
	if err := os.Chmod(ok, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readTokenFile(ok); err != nil || got != fileToken {
		t.Fatalf("readTokenFile = %q, %v", got, err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644} {
		p := filepath.Join(dir, mode.String())
		writeTestFile(t, p, fileToken+"\n")
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := readTokenFile(p); !errors.Is(err, errTokenFileExposed) {
			t.Errorf("mode %v: err = %v, want errTokenFileExposed", mode, err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(ok, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readTokenFile(link); err == nil {
		t.Error("followed a symlink")
	}
	bad := filepath.Join(dir, "bad")
	writeTestFile(t, bad, "dwp_has space s3cret\n")
	if err := os.Chmod(bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readTokenFile(bad); !errors.Is(err, errTokenFileInvalid) || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("invalid token: err = %v", err)
	}
}

// A FIFO at the token path must fail fast, never block waiting for a writer.
func TestReadTokenFileRefusesFIFOWithoutBlocking(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no FIFOs")
	}
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := readTokenFile(fifo); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, errNotRegularFile) {
			t.Fatalf("err = %v, want errNotRegularFile", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("readTokenFile blocked on a FIFO")
	}
}

// File errors name a fixed file name, never the path (it can hold a user name).
func TestFileErrorsNameNoPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-user-name")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	err := writeFileAtomic(filepath.Join(dir, "ingest-token"), []byte("x"), 0o600)
	if !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), "private-user-name") {
		t.Fatalf("unwritable dir: err = %v, want ErrPermission without the path", err)
	}
	_, err = readTokenFile(filepath.Join(dir, "missing"))
	if !errors.Is(err, fs.ErrNotExist) || strings.Contains(err.Error(), "private-user-name") {
		t.Fatalf("missing file: err = %v, want ErrNotExist without the path", err)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	for _, body := range []string{"one", "two"} {
		if err := writeFileAtomic(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(p)
		if err != nil || string(got) != body {
			t.Fatalf("content %q, %v", got, err)
		}
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", info.Mode().Perm(), err)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %d entries", len(entries))
	}
}
