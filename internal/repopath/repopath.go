// Package repopath turns an absolute file path from telemetry into a repo-relative path (ADR 0015).
package repopath

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Resolve returns absPath relative to the repo root: the prefix ending at the LAST path segment
// equal to the repo name (the last segment of repo, as toolcall.RepoName returns), compared
// case-insensitively (ASCII case only). ok=false if repo is empty, absPath is not absolute, no
// segment matches, or the result would be empty or escape the root. Paths holding control
// characters or invalid UTF-8 never resolve. Accepts "/" and "\" separators and returns
// "/"-separated output. The path is handled lexically: nothing touches the filesystem.
func Resolve(repo, absPath string) (rel string, ok bool) {
	name := repo[strings.LastIndex(repo, "/")+1:]
	if !isUsableName(name) || !isPlainText(absPath) {
		return "", false
	}
	slashed := strings.ReplaceAll(absPath, `\`, "/")
	if !isAbsolute(slashed) {
		return "", false
	}
	segments := strings.Split(slashed, "/")
	root := -1
	for i, seg := range segments {
		if equalASCIIFold(seg, name) {
			root = i
		}
	}
	if root < 0 {
		return "", false
	}
	var kept []string
	for _, seg := range segments[root+1:] {
		switch seg {
		case "", ".":
			continue
		case "..":
			return "", false
		default:
			kept = append(kept, seg)
		}
	}
	if len(kept) == 0 {
		return "", false
	}
	return strings.Join(kept, "/"), true
}

// isUsableName rejects names that cannot identify a directory: empty, the path operators "." and
// "..", and anything with control characters or invalid UTF-8.
func isUsableName(name string) bool {
	return name != "" && name != "." && name != ".." && isPlainText(name)
}

// isPlainText reports whether s is valid UTF-8 without control characters (NUL, newline, escape, DEL).
func isPlainText(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, unicode.IsControl)
}

// isAbsolute reports whether a "/"-separated path is rooted: a leading "/" (POSIX, or UNC after
// separator conversion) or a drive letter followed by "/" ("C:/"). Relative, "~", "C:name" and
// URL forms have no anchor, so they never resolve.
func isAbsolute(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 3 && isASCIILetter(p[0]) && p[1] == ':' && p[2] == '/'
}

func isASCIILetter(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}

// equalASCIIFold compares a and b ignoring ASCII case only. Unicode simple folding would also match
// look-alikes such as the Kelvin sign (U+212A) with "k", which are different directory names.
func equalASCIIFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if lowerASCII(a[i]) != lowerASCII(b[i]) {
			return false
		}
	}
	return true
}

func lowerASCII(b byte) byte {
	if 'A' <= b && b <= 'Z' {
		return b + 'a' - 'A'
	}
	return b
}
