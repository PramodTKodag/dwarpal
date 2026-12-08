//go:build !unix

package jobs

// readOpenFlags is empty where the platform has no O_NOFOLLOW; readChecked's SameFile
// check still refuses a file swapped in after the Lstat.
const readOpenFlags = 0
