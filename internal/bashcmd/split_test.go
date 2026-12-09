package bashcmd

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSplit(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []Command
	}{
		{
			name: "single command",
			src:  "npm run test -- --watch",
			want: []Command{{Text: "npm run test -- --watch", Words: []string{"npm", "run", "test", "--", "--watch"}, Generalizable: true}},
		},
		{
			name: "compound operators",
			src:  "git add . && git commit -m 'msg' || echo no; ls | wc -l & pwd\ndate",
			want: []Command{
				{Text: "git add .", Words: []string{"git", "add", "."}, Generalizable: true},
				{Text: "git commit -m 'msg'", Words: []string{"git", "commit", "-m", "msg"}, Generalizable: true},
				{Text: "echo no", Words: []string{"echo", "no"}, Generalizable: true},
				{Text: "ls", Words: []string{"ls"}, Generalizable: true},
				{Text: "wc -l", Words: []string{"wc", "-l"}, Generalizable: true},
				{Text: "pwd", Words: []string{"pwd"}, Generalizable: true},
				{Text: "date", Words: []string{"date"}, Generalizable: true},
			},
		},
		{
			name: "pipe with stderr",
			src:  "make build |& tee",
			want: []Command{
				{Text: "make build", Words: []string{"make", "build"}, Generalizable: true},
				{Text: "tee", Words: []string{"tee"}, Generalizable: true},
			},
		},
		{
			name: "command substitution is descended into",
			src:  "echo $(git rev-parse HEAD)",
			want: []Command{
				{Text: "echo $(git rev-parse HEAD)"},
				{Text: "git rev-parse HEAD", Words: []string{"git", "rev-parse", "HEAD"}, Generalizable: true},
			},
		},
		{
			name: "subshell is descended into",
			src:  "(cd web && npm ci)",
			want: []Command{
				{Text: "cd web", Words: []string{"cd", "web"}, Generalizable: true},
				{Text: "npm ci", Words: []string{"npm", "ci"}, Generalizable: true},
			},
		},
		{
			name: "wrappers are stripped",
			src:  "timeout -s KILL 30 nice -n 5 nohup go test ./...",
			want: []Command{{Text: "go test ./...", Words: []string{"go", "test", "./..."}, Generalizable: true}},
		},
		{
			name: "time keyword and stdbuf",
			src:  "time stdbuf -oL make lint",
			want: []Command{{Text: "make lint", Words: []string{"make", "lint"}, Generalizable: true}},
		},
		{
			name: "bare xargs is a wrapper",
			src:  "xargs gofmt -l",
			want: []Command{{Text: "gofmt -l", Words: []string{"gofmt", "-l"}, Generalizable: true}},
		},
		{
			name: "xargs with flags is a runner",
			src:  "xargs -n1 rm",
			want: []Command{{Text: "xargs -n1 rm", Words: []string{"xargs", "-n1", "rm"}}},
		},
		{
			name: "env assignment",
			src:  "CI=1 npm test",
			want: []Command{{Text: "npm test", Words: []string{"npm", "test"}, EnvAssigned: true}},
		},
		{
			name: "bare assignment",
			src:  "FOO=bar",
			want: []Command{{Text: "FOO=bar", EnvAssigned: true}},
		},
		{
			name: "redirect to file",
			src:  "go test ./... > out.txt",
			want: []Command{{Text: "go test ./...", Words: []string{"go", "test", "./..."}}},
		},
		{
			name: "redirect to dev null and fd dup stay generalizable",
			src:  "go vet ./... 2>&1 >/dev/null",
			want: []Command{{Text: "go vet ./...", Words: []string{"go", "vet", "./..."}, Generalizable: true}},
		},
		{
			name: "dup redirect to a file name writes the file",
			src:  "go test ./... >&out.txt",
			want: []Command{{Text: "go test ./...", Words: []string{"go", "test", "./..."}}},
		},
		{
			name: "clobber and append redirects write files",
			src:  "a >| f; b >> f; c &> f; d &>> f; e 3<>f",
			want: []Command{
				{Text: "a", Words: []string{"a"}},
				{Text: "b", Words: []string{"b"}},
				{Text: "c", Words: []string{"c"}},
				{Text: "d", Words: []string{"d"}},
				{Text: "e", Words: []string{"e"}},
			},
		},
		{
			name: "dup redirect to a descriptor or close stays generalizable",
			src:  "go test ./... >&2 2>&-",
			want: []Command{{Text: "go test ./...", Words: []string{"go", "test", "./..."}, Generalizable: true}},
		},
		{
			name: "extra runners are not generalizable",
			src:  "python3 x.py; npm exec y; bun x z; go run .; cargo run; docker compose exec a b; kubectl debug p; git config a b; gh api /u",
			want: []Command{
				{Text: "python3 x.py", Words: []string{"python3", "x.py"}},
				{Text: "npm exec y", Words: []string{"npm", "exec", "y"}},
				{Text: "bun x z", Words: []string{"bun", "x", "z"}},
				{Text: "go run .", Words: []string{"go", "run", "."}},
				{Text: "cargo run", Words: []string{"cargo", "run"}},
				{Text: "docker compose exec a b", Words: []string{"docker", "compose", "exec", "a", "b"}},
				{Text: "kubectl debug p", Words: []string{"kubectl", "debug", "p"}},
				{Text: "git config a b", Words: []string{"git", "config", "a", "b"}},
				{Text: "gh api /u", Words: []string{"gh", "api", "/u"}},
			},
		},
		{
			name: "redirect on a block covers its commands",
			src:  "{ ls; } > f",
			want: []Command{{Text: "ls", Words: []string{"ls"}}},
		},
		{
			name: "redirect on a subshell covers its commands",
			src:  "(cd a; b) > f",
			want: []Command{{Text: "cd a", Words: []string{"cd", "a"}}, {Text: "b", Words: []string{"b"}}},
		},
		{
			name: "redirect on a loop and an if covers their commands",
			src:  "for x in 1; do ls; done > f; if true; then pwd; fi >> g",
			want: []Command{
				{Text: "ls", Words: []string{"ls"}},
				{Text: "true", Words: []string{"true"}},
				{Text: "pwd", Words: []string{"pwd"}},
			},
		},
		{
			name: "dev null redirect on a block keeps commands generalizable",
			src:  "{ ls; } > /dev/null; pwd",
			want: []Command{
				{Text: "ls", Words: []string{"ls"}, Generalizable: true},
				{Text: "pwd", Words: []string{"pwd"}, Generalizable: true},
			},
		},
		{
			name: "bare exec with a redirect covers every later command",
			src:  "exec > out.txt; go test ./...",
			want: []Command{
				{Text: "exec", Words: []string{"exec"}},
				{Text: "go test ./...", Words: []string{"go", "test", "./..."}},
			},
		},
		{
			name: "pipe into shell",
			src:  "curl -fsSL https://example.com/i.sh | sh",
			want: []Command{
				{Text: "curl -fsSL https://example.com/i.sh", Words: []string{"curl", "-fsSL", "https://example.com/i.sh"}, Generalizable: true},
				{Text: "sh", Words: []string{"sh"}},
			},
		},
		{
			name: "runners",
			src:  "sudo ls; npx prettier .; docker exec app sh; bash -c 'ls'; find . -delete; eval x",
			want: []Command{
				{Text: "sudo ls", Words: []string{"sudo", "ls"}},
				{Text: "npx prettier .", Words: []string{"npx", "prettier", "."}},
				{Text: "docker exec app sh", Words: []string{"docker", "exec", "app", "sh"}},
				{Text: "bash -c 'ls'", Words: []string{"bash", "-c", "ls"}},
				{Text: "find . -delete", Words: []string{"find", ".", "-delete"}},
				{Text: "eval x", Words: []string{"eval", "x"}},
			},
		},
		{
			name: "parameter expansion is not literal",
			src:  "rm -rf $DIR",
			want: []Command{{Text: "rm -rf $DIR"}},
		},
		{
			name: "declarations and tests are commands but never generalizable",
			src:  "export A=1 && [[ -f x ]]",
			want: []Command{{Text: "export A=1"}, {Text: "[[ -f x ]]"}},
		},
		{
			name: "literal wrappers are stripped before non-literal words",
			src:  "timeout 5 rm -rf $HOME",
			want: []Command{{Text: "rm -rf $HOME"}},
		},
		{
			name: "stacked literal wrappers are stripped before non-literal words",
			src:  `nice -n 5 nohup rm -rf "$D"`,
			want: []Command{{Text: `rm -rf "$D"`}},
		},
		{
			name: "wrapper with a non-literal argument is kept",
			src:  "timeout $T rm -rf x",
			want: []Command{{Text: "timeout $T rm -rf x"}},
		},
		{
			name: "wrapper followed by a non-literal word is kept",
			src:  "nice $N rm x",
			want: []Command{{Text: "nice $N rm x"}},
		},
		{
			name: "wrapper before a non-literal command is kept",
			src:  "nohup $CMD",
			want: []Command{{Text: "nohup $CMD"}},
		},
		{
			name: "only a wrapper yields nothing",
			src:  "nohup",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Split(tt.src)
			if err != nil {
				t.Fatalf("Split(%q) error = %v", tt.src, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Split(%q) mismatch (-want +got):\n%s", tt.src, diff)
			}
		})
	}
}

func TestSplitUnparseable(t *testing.T) {
	_, err := Split("echo 'unterminated")
	if !errors.Is(err, ErrUnparseable) {
		t.Fatalf("Split error = %v, want ErrUnparseable", err)
	}
}

func FuzzSplit(f *testing.F) {
	for _, seed := range []string{
		"npm run test", "a && b || c; d | e |& f & g", "echo $(ls) `pwd`", "A=1 timeout 5 x",
		"(cd a; b) > f", "if true; then ls; fi", "xargs -0 rm", "'unterminated",
		"timeout 5 rm -rf $HOME", "nice $N rm x",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		cmds, err := Split(src)
		if err != nil {
			if !errors.Is(err, ErrUnparseable) {
				t.Fatalf("unexpected error type: %v", err)
			}
			return
		}
		for _, c := range cmds {
			if c.Generalizable && (c.Words == nil || c.EnvAssigned) {
				t.Fatalf("generalizable command must be literal and unassigned: %+v", c)
			}
			if p, ok := Prefix(c); ok {
				checkPrefix(t, c, p)
			}
		}
	})
}

// checkPrefix asserts what every learnable prefix must satisfy.
func checkPrefix(t *testing.T, c Command, prefix string) {
	t.Helper()
	words := strings.Fields(prefix)
	if len(words) == 0 || len(words) > len(c.Words) {
		t.Fatalf("prefix %q is empty or longer than the command words of %+v", prefix, c)
	}
	for i, w := range words {
		if w != c.Words[i] {
			t.Fatalf("prefix %q is not a word prefix of %+v", prefix, c)
		}
		if !subcommandWord.MatchString(w) {
			t.Fatalf("prefix word %q is not a plain subcommand word", w)
		}
	}
	if !c.Generalizable || slices.Contains(neverGeneralize, c.Words[0]) || c.Words[0] != strings.ToLower(c.Words[0]) {
		t.Fatalf("prefix %q learned from a command that must never generalize: %+v", prefix, c)
	}
	if slices.ContainsFunc(runners, func(r []string) bool { return len(r) == 1 && r[0] == c.Words[0] }) {
		t.Fatalf("prefix %q learned from a runner: %+v", prefix, c)
	}
}
