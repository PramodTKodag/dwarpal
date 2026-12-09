package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gofrs/flock"
)

func TestWithLockRunsFn(t *testing.T) {
	dir := t.TempDir()
	ran := false
	if err := WithLock(dir, func() error { ran = true; return nil }); err != nil {
		t.Fatalf("WithLock error = %v", err)
	}
	if !ran {
		t.Fatal("fn did not run")
	}
	info, err := os.Lstat(filepath.Join(dir, "jobs.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("jobs.lock mode = %v, want a regular file", info.Mode())
	}
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Errorf("jobs.lock mode = %v, want 0600", perm)
	}
}

func TestWithLockReturnsFnError(t *testing.T) {
	boom := errors.New("boom")
	if err := WithLock(t.TempDir(), func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("WithLock error = %v, want boom", err)
	}
}

func TestWithLockRefusesWhenHeld(t *testing.T) {
	dir := t.TempDir()
	held := flock.New(filepath.Join(dir, "jobs.lock"))
	if ok, err := held.TryLock(); !ok || err != nil {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	t.Cleanup(func() { _ = held.Unlock() })

	ran := false
	err := WithLock(dir, func() error { ran = true; return nil })
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("WithLock error = %v, want ErrLocked", err)
	}
	if ran {
		t.Error("fn ran while the lock was held")
	}
}

func TestWithLockNested(t *testing.T) {
	dir := t.TempDir()
	var inner error
	innerRan := false
	if err := WithLock(dir, func() error {
		inner = WithLock(dir, func() error { innerRan = true; return nil })
		return nil
	}); err != nil {
		t.Fatalf("outer WithLock error = %v", err)
	}
	if !errors.Is(inner, ErrLocked) {
		t.Errorf("nested WithLock error = %v, want ErrLocked", inner)
	}
	if innerRan {
		t.Error("nested fn ran while the outer lock was held")
	}
}

func TestWithLockReleases(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		if err := WithLock(dir, func() error { return nil }); err != nil {
			t.Fatalf("WithLock error = %v", err)
		}
	}
	if err := WithLock(dir, func() error { return errors.New("boom") }); err == nil {
		t.Fatal("WithLock: want the fn error")
	}
	if err := WithLock(dir, func() error { return nil }); err != nil {
		t.Fatalf("WithLock after an fn error = %v, want the lock released", err)
	}
}

func TestWithLockReleasesOnPanic(t *testing.T) {
	dir := t.TempDir()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("want the fn panic to propagate")
			}
		}()
		_ = WithLock(dir, func() error { panic("boom") })
	}()
	if err := WithLock(dir, func() error { return nil }); err != nil {
		t.Fatalf("WithLock after a panic = %v, want the lock released", err)
	}
}
