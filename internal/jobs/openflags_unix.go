//go:build unix

package jobs

import "syscall"

// readOpenFlags close the window between readRegularFile's Lstat and its open: a FIFO or
// device swapped in does not block the open (O_NONBLOCK), and a symlink swapped in fails it
// (O_NOFOLLOW). O_NONBLOCK does not change reads of a regular file.
const readOpenFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW
