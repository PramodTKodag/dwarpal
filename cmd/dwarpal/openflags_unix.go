//go:build unix

package main

import "syscall"

// nonBlockFlag keeps opening a FIFO or device from blocking. It does not change reads of a
// regular file.
const nonBlockFlag = syscall.O_NONBLOCK

// readOpenFlags close the window between readTokenFile's Lstat and its open: a FIFO or device
// swapped in does not block the open, and a symlink swapped in fails it.
const readOpenFlags = nonBlockFlag | syscall.O_NOFOLLOW
