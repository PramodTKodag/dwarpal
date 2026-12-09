package bashcmd

import (
	"slices"
	"strings"
)

// wrapperEnd returns the index of the first word after any leading wrappers
// (timeout, time, nice, nohup, stdbuf, command, builtin, noglob, bare xargs)
// and their options, matching what Claude Code strips before matching.
//
// words holds the leading literal words of a command; complete reports whether they are all
// of its words. When a non-literal word follows, a wrapper is stripped only if its options and
// the word after it are literal, so a wrapper whose arguments or command head depend on an
// expansion ("timeout $T rm", "nice $N rm") stays in the command text.
func wrapperEnd(words []string, complete bool) int {
	i := 0
	for i < len(words) {
		n := wrapperLen(words[i:])
		if n == 0 || (!complete && i+n >= len(words)) {
			break
		}
		i += n
	}
	return min(i, len(words))
}

// wrapperLen returns how many words the wrapper at w[0] consumes, or 0 if w[0] is not a wrapper.
func wrapperLen(w []string) int {
	switch w[0] {
	case "nohup", "builtin", "noglob":
		return 1
	case "time":
		return skipFlags(w, 1, nil)
	case "command":
		if len(w) > 1 && (w[1] == "-v" || w[1] == "-V") {
			return 0 // a lookup, not a wrapper
		}
		return skipFlags(w, 1, nil)
	case "nice":
		return skipFlags(w, 1, []string{"-n", "--adjustment"})
	case "stdbuf":
		return skipFlags(w, 1, []string{"-i", "-o", "-e", "--input", "--output", "--error"})
	case "timeout":
		j := skipFlags(w, 1, []string{"-s", "-k", "--signal", "--kill-after"})
		return j + 1 // the duration
	case "xargs":
		if len(w) > 1 && strings.HasPrefix(w[1], "-") {
			return 0 // xargs with flags is a runner, not a wrapper
		}
		return 1
	default:
		return 0
	}
}

// skipFlags skips "-x" style words from index j. Flags listed in withValue consume the next word too.
func skipFlags(w []string, j int, withValue []string) int {
	for j < len(w) && strings.HasPrefix(w[j], "-") {
		if slices.Contains(withValue, w[j]) {
			j++
		}
		j++
	}
	return j
}

// runners execute arbitrary other commands, so a prefix rule on them would allow anything.
var runners = [][]string{
	{"npx"}, {"bunx"}, {"pnpx"}, {"uvx"},
	{"pnpm", "dlx"}, {"yarn", "dlx"},
	{"docker", "exec"}, {"docker", "run"}, {"kubectl", "exec"}, {"devbox", "run"},
	{"bash"}, {"sh"}, {"zsh"}, {"dash"}, {"ksh"}, {"fish"},
	{"env"}, {"sudo"}, {"doas"}, {"eval"}, {"exec"}, {"source"}, {"."},
	{"xargs"},
	// interpreters run any script or expression
	{"python"}, {"python2"}, {"python3"}, {"node"}, {"nodejs"}, {"deno"}, {"ruby"}, {"perl"},
	{"php"}, {"lua"}, {"awk"}, {"gawk"}, {"osascript"}, {"pwsh"}, {"powershell"},
	// subcommands that run arbitrary code, containers or API calls
	{"npm", "exec"}, {"pnpm", "exec"}, {"yarn", "exec"}, {"bun", "x"},
	{"go", "run"}, {"cargo", "run"},
	{"docker", "compose", "exec"}, {"docker", "compose", "run"},
	{"kubectl", "run"}, {"kubectl", "debug"},
	{"git", "config"}, {"gh", "api"},
	// aliases and subcommands that execute a package, extension, hook or external tool
	{"npm", "x"}, {"npm", "explore"}, {"npm", "init"}, {"npm", "create"},
	{"yarn", "create"}, {"yarn", "node"}, {"pnpm", "create"}, {"bun", "exec"}, {"bun", "create"},
	{"uv", "tool", "run"}, {"docker", "container", "run"}, {"docker", "container", "exec"},
	{"gh", "extension"}, {"gh", "ext"}, {"gh", "alias"},
	{"yarn", "workspace"}, {"yarn", "workspaces"}, // run any yarn command or script in a workspace
	{"git", "submodule"}, {"git", "bisect"}, {"git", "filter-branch"},
	{"git", "difftool"}, {"git", "mergetool"},
}

// scriptRunners are commands whose third word is the program they run ("uv run python x.py").
var scriptRunners = [][]string{{"uv", "run"}, {"poetry", "run"}}

// execVerbs are subcommand words that run another program.
var execVerbs = []string{"run", "exec", "x", "dlx", "shell", "eval", "foreach"}

// neverGeneralize lists commands whose options can write files, run programs or change the
// system, so no prefix rule is learned for them (find -exec, sort -o, rg --pre, date -s, ...),
// whose operands are not subcommands (rm build -rf ~), or that print any file's content.
var neverGeneralize = []string{
	"find", "sort", "rg", "uniq", "tree", "date",
	"rm", "rmdir", "mv", "cp", "ln", "dd", "shred", "truncate", "tee", "chmod", "chown",
	"ssh", "scp", "sftp", "rsync", "curl", "wget", "nc",
	// options that run commands (sed -e 1e, tar --to-command, zip -T, psql -c) or signal many processes
	"sed", "tar", "zip", "unzip", "psql", "mysql", "sqlite3", "kill", "pkill", "killall",
	// run another program as an argument
	"su", "pkexec", "setsid", "flock", "watch", "strace", "chroot", "nsenter", "unshare",
	"parallel", "systemd-run", "bundle", "pipx", "nix", "mise", "dotnet", "swift",
	// print the content of any file, secrets included (cat .env, grep -r token ~)
	"cat", "head", "tail", "grep", "egrep", "fgrep", "zgrep", "diff", "file", "ag", "less", "more",
	"xxd", "hexdump", "strings", "od", "tac", "nl", "cut", "zcat", "bat",
	"bzcat", "xzcat", "lzcat", "zless", "zmore", "bzgrep", "xzgrep", "zdiff", "ack", "ugrep",
	"sdiff", "diff3", "cmp", "paste", "rev", "fold", "fmt", "pr", "expand", "unexpand", "column",
	"comm", "join", "jq", "iconv",
}

var findActions = []string{"-exec", "-execdir", "-ok", "-okdir", "-delete"}

// isRunner reports whether words run another program. The runner words match without case:
// a case-insensitive file system (the macOS default) resolves "PYTHON" to python.
func isRunner(words []string) bool {
	if len(words) == 0 {
		return false
	}
	if slices.ContainsFunc(runners, func(r []string) bool { return hasLeadingWords(words, r) }) {
		return true
	}
	if runsProgramArgument(words) {
		return true
	}
	if words[0] == "find" {
		for _, w := range words[1:] {
			if slices.Contains(findActions, w) {
				return true
			}
		}
	}
	return false
}

// runsProgramArgument reports whether words is "uv run <program>" or "poetry run <program>"
// where the program is a shell, interpreter, runner or never-generalized tool, or has an
// uppercase letter, which a case-insensitive file system may resolve to any of those.
func runsProgramArgument(words []string) bool {
	for _, r := range scriptRunners {
		if len(words) > len(r) && hasLeadingWords(words, r) {
			rest := words[len(r):]
			program := strings.ToLower(rest[0])
			return program != rest[0] || isRunner(rest) || slices.Contains(neverGeneralize, program)
		}
	}
	return false
}

// hasLeadingWords reports whether words starts with lead, ignoring case.
func hasLeadingWords(words, lead []string) bool {
	if len(words) < len(lead) {
		return false
	}
	for i, w := range lead {
		if !strings.EqualFold(words[i], w) {
			return false
		}
	}
	return true
}

// isProgramName reports whether w names a program the package already treats specially.
// It matches without case, like isRunner.
func isProgramName(w string) bool {
	w = strings.ToLower(w)
	if slices.Contains(neverGeneralize, w) || slices.Contains(execVerbs, w) {
		return true
	}
	if slices.ContainsFunc(runners, func(r []string) bool { return r[0] == w }) {
		return true
	}
	return slices.ContainsFunc(depthTable, func(r depthRule) bool { return r.words[0] == w })
}
