package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// fileError wraps err for the file called name (a fixed name such as ingest-token, never a
// path). It drops the path of an *fs.PathError or *os.LinkError, which can hold a user name,
// and keeps the cause, so errors.Is(err, fs.ErrNotExist) still works. jobs.exportError and
// jobs.readError do the same for their files.
func fileError(op, name string, err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = fmt.Errorf("%s: %w", pathErr.Op, pathErr.Err)
	}
	if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
		err = fmt.Errorf("%s: %w", linkErr.Op, linkErr.Err)
	}
	return fmt.Errorf("%s %s: %w", op, name, err)
}
