// Package jobs drives the analysis commands: it takes the job lock, reads
// settings files and repo checkouts, and calls the pure core packages.
package jobs

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// lockFileName is the job lock inside the data dir. flock creates it with mode 0600.
const lockFileName = "jobs.lock"

// Options are the inputs shared by suggest, replay and export.
type Options struct {
	ReposDir    string // --repos; optional for suggest/replay, required for export
	CompanyFile string // --company-file; optional
	Now         time.Time
}

// ErrLocked is returned when another analysis job holds the lock.
var ErrLocked = errors.New("another dwarpal job is running")

// WithLock takes an exclusive lock on <dataDir>/jobs.lock (gofrs/flock) for the duration of fn.
// It never waits: a held lock returns an error wrapping ErrLocked at once, without running fn.
// The lock is released when fn returns, fails or panics.
func WithLock(dataDir string, fn func() error) (err error) {
	lock := flock.New(filepath.Join(dataDir, lockFileName))
	locked, err := lock.TryLock()
	if err != nil {
		return fmt.Errorf("lock jobs: %w", err)
	}
	if !locked {
		return fmt.Errorf("lock jobs: %w", ErrLocked)
	}
	defer func() {
		if unlockErr := lock.Unlock(); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("unlock jobs: %w", unlockErr))
		}
	}()
	return fn()
}
