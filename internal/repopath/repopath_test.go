package repopath

import (
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	const repo = "github.com/acme/frontend"
	tests := []struct {
		name   string
		repo   string
		path   string
		want   string
		wantOK bool
	}{
		{"mac home", repo, "/Users/riya/src/frontend/src/app.ts", "src/app.ts", true},
		{"linux home", repo, "/home/riya/work/frontend/package.json", "package.json", true},
		{"case insensitive", repo, "/Users/riya/src/Frontend/src/app.ts", "src/app.ts", true},
		{"last segment wins", repo, "/home/riya/frontend/packages/frontend/src/a.ts", "src/a.ts", true},
		{"windows separators", repo, `C:\Users\riya\src\frontend\src\app.ts`, "src/app.ts", true},
		{"double slashes and dot", repo, "/home/riya/frontend//./src/a.ts", "src/a.ts", true},
		{"no match", repo, "/home/riya/work/backend/main.go", "", false},
		{"repo root itself", repo, "/home/riya/frontend", "", false},
		{"repo root with slash", repo, "/home/riya/frontend/", "", false},
		{"escapes root", repo, "/home/riya/frontend/../secrets/a", "", false},
		{"empty repo", "", "/home/riya/frontend/a", "", false},
		{"empty path", repo, "", "", false},
		{"prefix of name is not a match", repo, "/home/riya/frontend-old/src/a.ts", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Resolve(tt.repo, tt.path)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("Resolve(%q, %q) = (%q, %v), want (%q, %v)", tt.repo, tt.path, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// TestResolveHostile covers paths that must never yield a repo-relative path (or must yield a
// safe one) because they escape the root, are not anchored, or carry unsafe bytes.
func TestResolveHostile(t *testing.T) {
	const repo = "github.com/acme/frontend"
	tests := []struct {
		name   string
		repo   string
		path   string
		want   string
		wantOK bool
	}{
		// Repo names that are themselves path operators must not act as the root.
		{"repo name is dotdot", "github.com/acme/..", "/a/../b/c", "", false},
		{"repo name is dot", "github.com/acme/.", "/a/./b/c", "", false},
		{"repo name is dotdot no slash", "..", "/a/../b", "", false},

		// Only absolute paths are anchored; relative and home-relative ones are not.
		{"relative with repo name", repo, "frontend/src/a.ts", "", false},
		{"nested relative with repo name", repo, "packages/frontend/src/a.ts", "", false},
		{"dot relative", repo, "./frontend/src/a.ts", "", false},
		{"parent relative", repo, "../frontend/src/a.ts", "", false},
		{"tilde home", repo, "~/frontend/src/a.ts", "", false},
		{"drive relative", repo, `C:frontend\src\a.ts`, "", false},
		{"url scheme", repo, "file:///home/riya/frontend/a.ts", "", false},
		{"windows drive lowercase", repo, `c:\work\Frontend\src\a.ts`, "src/a.ts", true},
		{"windows drive forward slashes", repo, "C:/work/frontend/src/a.ts", "src/a.ts", true},
		{"unc path", repo, `\\server\share\frontend\src\a.ts`, "src/a.ts", true},

		// Traversal after the root is refused in every spelling.
		{"dotdot to sibling", repo, "/home/riya/frontend/src/../../other/a", "", false},
		{"dotdot stays inside still refused", repo, "/home/riya/frontend/src/../a", "", false},
		{"dotdot backslash", repo, `/home/riya/frontend/src\..\..\x`, "", false},
		{"dotdot at end", repo, "/home/riya/frontend/src/..", "", false},
		{"dotdot to root", repo, "/home/riya/frontend/..", "", false},
		{"dotdot then reenter", repo, "/home/riya/frontend/../frontend/a", "a", true},
		{"dotdot before root only", repo, "/home/../riya/frontend/a", "a", true},
		{"root-named dir inside root only", repo, "/home/riya/frontend/frontend", "", false},

		// Sibling directories sharing a prefix or suffix with the repo name.
		{"sibling suffix", repo, "/home/riya/evil-frontend/a", "", false},
		{"sibling prefix", repo, "/home/riya/frontend-evil/a", "", false},
		{"trailing dot segment", repo, "/home/riya/frontend./a", "", false},
		{"trailing space segment", repo, "/home/riya/frontend /a", "", false},
		{"percent encoded dotdot is literal", repo, "/home/riya/frontend/%2e%2e/a", "%2e%2e/a", true},

		// Case folding must not be wider than ASCII (Kelvin sign folds to k).
		{"kelvin sign is not k", "github.com/acme/keys", "/home/riya/\u212Aeys/a", "", false},
		{"long s is not s", "github.com/acme/src", "/home/riya/\u017Frc/a", "", false},
		{"ascii upper still matches", "github.com/acme/keys", "/home/riya/KEYS/a", "a", true},
		{"non-ascii exact name matches", "github.com/acme/café", "/home/riya/café/a", "a", true},

		// Control characters and invalid UTF-8 are refused.
		{"nul in tail", repo, "/home/riya/frontend/a\x00.ts", "", false},
		{"nul in prefix", repo, "/home/ri\x00ya/frontend/a.ts", "", false},
		{"newline in tail", repo, "/home/riya/frontend/a\n.ts", "", false},
		{"escape char in tail", repo, "/home/riya/frontend/a\x1b[31m", "", false},
		{"del in tail", repo, "/home/riya/frontend/a\x7f", "", false},
		{"invalid utf8 in tail", repo, "/home/riya/frontend/a\xff.ts", "", false},
		{"nul in repo", "github.com/acme/fro\x00ntend", "/home/riya/fro\x00ntend/a", "", false},

		// Odd but valid spellings still resolve.
		{"many slashes", repo, "///home///riya///frontend///src///a.ts", "src/a.ts", true},
		{"trailing slash on file path", repo, "/home/riya/frontend/src/", "src", true},
		{"unicode names pass through", repo, "/home/riya/frontend/src/файл.ts", "src/файл.ts", true},
		{"repo with trailing slash", "github.com/acme/frontend/", "/home/riya/frontend/a", "", false},
		{"repo without owner", "frontend", "/home/riya/frontend/a", "a", true},
		{"root path only", repo, "/", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Resolve(tt.repo, tt.path)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("Resolve(%q, %q) = (%q, %v), want (%q, %v)", tt.repo, tt.path, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestResolveVeryLongPath(t *testing.T) {
	long := strings.Repeat("a/", 500_000)
	got, ok := Resolve("github.com/acme/frontend", "/home/riya/frontend/"+long+"z.ts")
	if !ok || !strings.HasSuffix(got, "/z.ts") {
		t.Fatalf("long path: ok=%v len=%d", ok, len(got))
	}
	if _, ok := Resolve("github.com/acme/frontend", strings.Repeat("/x", 500_000)); ok {
		t.Fatal("long path without root must not resolve")
	}
}
