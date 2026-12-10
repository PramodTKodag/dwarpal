package main

import (
	"errors"
	"io/fs"
	"os"
)

var (
	errNotRegularFile = errors.New("not a regular file")
	errFileChanged    = errors.New("file changed while opening")
)

// openRegularFile opens a regular file for reading. A symlink, FIFO or device is refused before
// the open; readOpenFlags keep one swapped in after the Lstat from blocking or being followed,
// and the opened descriptor is checked again. Errors name the file as name, never its path.
func openRegularFile(path, name string) (*os.File, fs.FileInfo, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, fileError("read", name, err)
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fileError("read", name, errNotRegularFile)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|readOpenFlags, 0) //nolint:gosec // G304: callers pass a fixed per-user file
	if err != nil {
		return nil, nil, fileError("read", name, err)
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, fileError("read", name, err)
	}
	// SameFile alone is not enough: a FIFO swapped in can reuse the checked file's inode.
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		_ = f.Close()
		return nil, nil, fileError("read", name, errFileChanged)
	}
	return f, opened, nil
}
