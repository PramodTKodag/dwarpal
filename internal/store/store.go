// Package store persists tool calls (events.db) and server state (state.db) in SQLite.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
)

// Sentinel errors.
var (
	ErrBusy                = errors.New("store busy")
	ErrNotFound            = errors.New("not found")
	ErrExists              = errors.New("already exists")
	ErrInsecurePermissions = errors.New("insecure file permissions")
)

//go:embed migrations/events/*.sql migrations/state/*.sql
var migrations embed.FS

const (
	eventsFile = "events.db"
	stateFile  = "state.db"
	dirMode    = 0o700
	fileMode   = 0o600
)

// SQLite primary result codes for lock contention.
const (
	sqliteBusy   = 5
	sqliteLocked = 6
)

// Store holds the two SQLite databases.
type Store struct {
	events *sql.DB
	state  *sql.DB
}

// Open creates dataDir (0700) and events.db/state.db (0600) if missing, refuses
// group/world-accessible files or dir, sets WAL, busy_timeout=5000 and foreign_keys,
// and runs the embedded goose migrations.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("open store: resolve data dir: %w", err)
	}
	if err := ensureDir(dataDir); err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	events, err := openDB(ctx, filepath.Join(dataDir, eventsFile), "migrations/events")
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	state, err := openDB(ctx, filepath.Join(dataDir, stateFile), "migrations/state")
	if err != nil {
		_ = events.Close()
		return nil, fmt.Errorf("open store: %w", err)
	}
	return &Store{events: events, state: state}, nil
}

// Close closes both databases.
func (s *Store) Close() error {
	return errors.Join(s.events.Close(), s.state.Close())
}

// Ping checks that both databases answer. Health checks use it; it never writes.
func (s *Store) Ping(ctx context.Context) error {
	if err := errors.Join(s.events.PingContext(ctx), s.state.PingContext(ctx)); err != nil {
		return fmt.Errorf("ping store: %w", mapErr(err))
	}
	return nil
}

func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	return checkPrivateDir(dir)
}

// ensureFile creates path exclusively with mode 0600, so a symlink planted at path is
// never followed, or checks that an existing path is a private regular file.
func ensureFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, fileMode) //nolint:gosec // G304: path is data_dir plus a fixed file name
	switch {
	case err == nil:
		if err := f.Close(); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Base(path), err)
		}
	case !errors.Is(err, fs.ErrExist):
		return fmt.Errorf("create %s: %w", filepath.Base(path), err)
	}
	return checkPrivateFile(path)
}

// checkSidecars checks the WAL and shared-memory files SQLite keeps next to a database.
// They hold recent writes, so they need the same protection as the database file.
func checkSidecars(path string) error {
	for _, suffix := range []string{"-wal", "-shm"} {
		err := checkPrivateFile(path + suffix)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// checkPrivateDir refuses a data dir that is not a directory or is accessible by group or
// others. A symlink is followed: the mode that counts is the one of the directory it reaches.
func checkPrivateDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("check data dir: %w", err)
	}
	if !info.IsDir() {
		return errors.New("data dir is not a directory")
	}
	return checkMode(path, info, "700")
}

// checkPrivateFile refuses anything but a regular file (a symlink is never followed) that is
// accessible by group or others. A missing file returns an error matching fs.ErrNotExist.
func checkPrivateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("check %s: %w", filepath.Base(path), err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	return checkMode(path, info, "600")
}

// checkMode refuses modes readable or writable by group or others.
// Windows has no POSIX mode bits; there the ACLs of the data dir apply.
func checkMode(path string, info fs.FileInfo, wantMode string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %q has mode %04o; run chmod %s %q", ErrInsecurePermissions,
			path, info.Mode().Perm(), wantMode, path)
	}
	return nil
}

func openDB(ctx context.Context, path, migrationDir string) (*sql.DB, error) {
	if err := ensureFile(path); err != nil {
		return nil, err
	}
	if err := checkSidecars(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	if err := migrate(ctx, db, migrationDir); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate %s: %w", filepath.Base(path), err)
	}
	if err := checkSidecars(path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// OpenReadOnly opens an existing store for reading only. Unlike Open it creates no directory or
// database and runs no migrations; the same private-mode checks apply. Writes fail (mode=ro,
// query_only). A missing data dir or database returns an error matching fs.ErrNotExist. Errors
// from the open steps name the file, never the path. The shared permission check is the
// exception: its ErrInsecurePermissions error names the directory or file path, so callers must
// not print it raw (doctor never does).
func OpenReadOnly(ctx context.Context, dataDir string) (*Store, error) {
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("open store read-only: resolve data dir: %w", dropPath(err))
	}
	if err := checkPrivateDir(dataDir); err != nil {
		return nil, fmt.Errorf("open store read-only: data dir: %w", dropPath(err))
	}
	events, err := openReadOnlyDB(ctx, filepath.Join(dataDir, eventsFile))
	if err != nil {
		return nil, fmt.Errorf("open store read-only: %w", err)
	}
	state, err := openReadOnlyDB(ctx, filepath.Join(dataDir, stateFile))
	if err != nil {
		_ = events.Close()
		return nil, fmt.Errorf("open store read-only: %w", err)
	}
	return &Store{events: events, state: state}, nil
}

func openReadOnlyDB(ctx context.Context, path string) (*sql.DB, error) {
	name := filepath.Base(path)
	if err := checkPrivateFile(path); err != nil {
		return nil, fmt.Errorf("%s: %w", name, dropPath(err))
	}
	if err := checkSidecars(path); err != nil {
		return nil, fmt.Errorf("%s: %w", name, dropPath(err))
	}
	db, err := sql.Open("sqlite", readOnlyDSN(path))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", name, mapErr(err))
	}
	return db, nil
}

// dropPath replaces an *fs.PathError in err with its operation and cause, which removes the path
// and keeps errors.Is(err, fs.ErrNotExist) working.
func dropPath(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("%s: %w", pathErr.Op, pathErr.Err)
	}
	return err
}

// dsn builds the read-write SQLite URI for an absolute path.
func dsn(path string) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Set("_txlock", "immediate")
	return fileURI(path, q)
}

// readOnlyDSN builds a URI that SQLite opens read-only; query_only also refuses writes on the
// connection. It sets no journal mode, since that is a write.
func readOnlyDSN(path string) string {
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	return fileURI(path, q)
}

// fileURI escapes the path so that '?', '#' and '%' in the data dir cannot change which file
// SQLite opens.
func fileURI(path string, q url.Values) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // Windows drive path: file:///C:/...
	}
	return (&url.URL{Scheme: "file", Path: slashed, RawQuery: q.Encode()}).String()
}

func migrate(ctx context.Context, db *sql.DB, dir string) error {
	sub, err := fs.Sub(migrations, dir)
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return mapErr(err)
}

// mapErr turns SQLite lock contention into ErrBusy and leaves other errors unchanged.
func mapErr(err error) error {
	var sqlErr *sqlite.Error
	if errors.As(err, &sqlErr) {
		switch sqlErr.Code() & 0xff {
		case sqliteBusy, sqliteLocked:
			return fmt.Errorf("%w: %w", ErrBusy, err)
		}
	}
	return err
}
