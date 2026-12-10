//go:build !unix

package main

// readOpenFlags is empty where the platform has no O_NOFOLLOW; readTokenFile's SameFile check
// still refuses a file swapped in after the Lstat.
const readOpenFlags = 0

// nonBlockFlag is empty where the platform has no O_NONBLOCK for opening.
const nonBlockFlag = 0
