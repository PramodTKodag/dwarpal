package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	st, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return st, dir
}

func TestOpenCreatesPrivateFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	_, dir := openTestStore(t)
	for path, want := range map[string]os.FileMode{
		dir:                            0o700,
		filepath.Join(dir, eventsFile): 0o600,
		filepath.Join(dir, stateFile):  0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", filepath.Base(path), got, want)
		}
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	for i := range 2 {
		st, err := Open(context.Background(), dir)
		if err != nil {
			t.Fatalf("Open #%d: %v", i+1, err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("Close #%d: %v", i+1, err)
		}
	}
}

func TestOpenUsesWAL(t *testing.T) {
	st, _ := openTestStore(t)
	var mode string
	if err := st.events.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
	var timeout int
	if err := st.state.QueryRow(`PRAGMA busy_timeout`).Scan(&timeout); err != nil {
		t.Fatal(err)
	}
	if timeout != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", timeout)
	}
}

func TestOpenRefusesInsecurePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	t.Run("dir", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), dir); !errors.Is(err, ErrInsecurePermissions) {
			t.Fatalf("Open err = %v, want ErrInsecurePermissions", err)
		}
	})
	t.Run("file", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, eventsFile)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), dir); !errors.Is(err, ErrInsecurePermissions) {
			t.Fatalf("Open err = %v, want ErrInsecurePermissions", err)
		}
	})
}

func TestPing(t *testing.T) {
	st, _ := openTestStore(t)
	if err := st.Ping(context.Background()); err != nil {
		t.Fatalf("Ping on open store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.Ping(context.Background()); err == nil {
		t.Fatal("Ping on closed store: want error, got nil")
	}
}

func skipWithoutPOSIXModes(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
}

func TestOpenRefusesAnyGroupOrWorldAccess(t *testing.T) {
	skipWithoutPOSIXModes(t)
	for _, mode := range []os.FileMode{0o750, 0o705, 0o770, 0o707, 0o777} {
		t.Run("dir "+mode.String(), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, mode); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(context.Background(), dir); !errors.Is(err, ErrInsecurePermissions) {
				t.Fatalf("Open err = %v, want ErrInsecurePermissions", err)
			}
		})
	}
	for _, file := range []string{eventsFile, stateFile} {
		for _, mode := range []os.FileMode{0o640, 0o604, 0o660, 0o666} {
			t.Run(file+" "+mode.String(), func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "data")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, file)
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, mode); err != nil {
					t.Fatal(err)
				}
				if _, err := Open(context.Background(), dir); !errors.Is(err, ErrInsecurePermissions) {
					t.Fatalf("Open err = %v, want ErrInsecurePermissions", err)
				}
			})
		}
	}
}

func TestOpenRefusesInsecureSidecars(t *testing.T) {
	skipWithoutPOSIXModes(t)
	for _, sidecar := range []string{eventsFile + "-wal", eventsFile + "-shm", stateFile + "-wal", stateFile + "-shm"} {
		t.Run(sidecar, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, sidecar)
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(context.Background(), dir); !errors.Is(err, ErrInsecurePermissions) {
				t.Fatalf("Open err = %v, want ErrInsecurePermissions", err)
			}
		})
	}
}

func TestOpenKeepsSidecarsPrivate(t *testing.T) {
	skipWithoutPOSIXModes(t)
	_, dir := openTestStore(t)
	for _, name := range []string{eventsFile, stateFile} {
		for _, suffix := range []string{"-wal", "-shm"} {
			info, err := os.Stat(filepath.Join(dir, name+suffix))
			if err != nil {
				t.Fatalf("stat %s%s: %v", name, suffix, err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Errorf("%s%s mode = %04o, want 0600", name, suffix, got)
			}
		}
	}
}

func TestOpenRefusesDataDirThatIsAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), path); err == nil {
		t.Fatal("Open on a file: want error, got nil")
	}
}

func TestOpenSymlinks(t *testing.T) {
	skipWithoutPOSIXModes(t)
	t.Run("data dir link to open dir is refused", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target")
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(target, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), link); !errors.Is(err, ErrInsecurePermissions) {
			t.Fatalf("Open err = %v, want ErrInsecurePermissions", err)
		}
	})
	t.Run("database file link is refused", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "data")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		victim := filepath.Join(root, "victim")
		if err := os.WriteFile(victim, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, filepath.Join(dir, eventsFile)); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), dir); err == nil {
			t.Fatal("Open with symlinked events.db: want error, got nil")
		}
		info, err := os.Stat(victim)
		if err != nil || info.Size() != 0 {
			t.Fatalf("link target was modified: %v, %v", info, err)
		}
	})
	t.Run("dangling database file link is refused", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "data")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		victim := filepath.Join(root, "victim")
		if err := os.Symlink(victim, filepath.Join(dir, stateFile)); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), dir); err == nil {
			t.Fatal("Open with dangling state.db link: want error, got nil")
		}
		if _, err := os.Lstat(victim); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("link target was created: %v", err)
		}
	})
}

func TestOpenKeepsDatabasesInsideDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "q?x#y%41 z")
	st, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{eventsFile, stateFile} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if info.Size() == 0 {
			t.Errorf("%s is empty: migrations ran against another file", name)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("parent dir has %d entries, want only the data dir", len(entries))
	}
}

func TestMapErrMapsLockContentionToErrBusy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	st, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	dsn := "file:" + filepath.ToSlash(filepath.Join(dir, eventsFile)) + "?_pragma=busy_timeout(1)&_txlock=immediate"
	other, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()

	holder, err := st.events.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback() }()

	_, err = other.BeginTx(context.Background(), nil)
	if err == nil {
		t.Fatal("second BEGIN IMMEDIATE: want contention error, got nil")
	}
	if got := mapErr(err); !errors.Is(got, ErrBusy) {
		t.Fatalf("mapErr(%v) = %v, want ErrBusy", err, got)
	}
	if got := mapErr(errors.New("other")); errors.Is(got, ErrBusy) {
		t.Fatal("mapErr turned a non-SQLite error into ErrBusy")
	}
}

func TestOpenReadOnlyReadsAndRefusesWrites(t *testing.T) {
	ctx := context.Background()
	st, dir := openTestStore(t)
	want := [32]byte{1, 2, 3}
	if err := st.CreateIngestTokenHash(ctx, want); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(ctx, dir)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	t.Cleanup(func() { _ = ro.Close() })
	if got, err := ro.IngestTokenHash(ctx); err != nil || got != want {
		t.Fatalf("IngestTokenHash = %x, %v", got, err)
	}
	if _, err := ro.state.ExecContext(ctx, "CREATE TABLE doctor_probe(a)"); err == nil {
		t.Fatal("read-only store accepted a write")
	}
}

func TestOpenReadOnlyNeedsAnExistingStore(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	_, err := OpenReadOnly(ctx, dir)
	if !errors.Is(err, fs.ErrNotExist) || strings.Contains(err.Error(), dir) {
		t.Fatalf("missing dir: err = %v, want fs.ErrNotExist without the path", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("OpenReadOnly created the data dir")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(ctx, dir); !errors.Is(err, fs.ErrNotExist) || strings.Contains(err.Error(), dir) {
		t.Fatalf("missing databases: err = %v, want fs.ErrNotExist without the path", err)
	}
	if _, err := os.Stat(filepath.Join(dir, eventsFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("OpenReadOnly created events.db")
	}
}
