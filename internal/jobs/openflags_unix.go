//go:build unix

package jobs

import "syscall"

// nonBlockFlag keeps opening a FIFO or device from blocking. It does not change reads of a
// regular file, and it follows symlinks.
const nonBlockFlag = syscall.O_NONBLOCK

// readOpenFlags close the window between readRegularFile's Lstat and its open: a FIFO or
// device swapped in does not block the open (nonBlockFlag), and a symlink swapped in fails it
// (O_NOFOLLOW).
const readOpenFlags = nonBlockFlag | syscall.O_NOFOLLOW
