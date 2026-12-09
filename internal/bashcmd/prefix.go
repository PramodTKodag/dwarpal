package bashcmd

import (
	"regexp"
	"slices"
	"strings"
)

// depthRule says how many leading words of a known CLI form its learnable prefix.
type depthRule struct {
	words []string
	depth int
}

// neverLearned is the depth of a subcommand group that is never learned as a whole, because
// it mixes read-only and destructive subcommands; only its listed subcommands are learned.
const neverLearned = 0

// depthTable lists known CLIs. The longest matching words entry wins; words match without case.
// Commands not listed use their name plus first argument. Commands that print file content
// (cat, grep, ...) are in neverGeneralize instead.
var depthTable = []depthRule{
	// read-only basics: the command name alone
	{[]string{"cd"}, 1}, {[]string{"df"}, 1}, {[]string{"du"}, 1}, {[]string{"echo"}, 1},
	{[]string{"ls"}, 1}, {[]string{"pwd"}, 1}, {[]string{"stat"}, 1}, {[]string{"wc"}, 1},
	{[]string{"which"}, 1}, {[]string{"whoami"}, 1},
	// command + subcommand
	{[]string{"bun"}, 2}, {[]string{"cargo"}, 2}, {[]string{"docker"}, 2}, {[]string{"gh"}, 2},
	{[]string{"git"}, 2}, {[]string{"go"}, 2}, {[]string{"gradle"}, 2}, {[]string{"helm"}, 2},
	{[]string{"just"}, 2}, {[]string{"kubectl"}, 2}, {[]string{"make"}, 2}, {[]string{"mvn"}, 2},
	{[]string{"npm"}, 2}, {[]string{"pip"}, 2}, {[]string{"pnpm"}, 2}, {[]string{"poetry"}, 2},
	{[]string{"terraform"}, 2}, {[]string{"uv"}, 2}, {[]string{"yarn"}, 2},
	// command + subcommand + target
	{[]string{"bun", "run"}, 3}, {[]string{"docker", "compose"}, 3}, {[]string{"gh", "issue"}, 3},
	{[]string{"gh", "pr"}, 3}, {[]string{"gh", "run"}, 3}, {[]string{"go", "mod"}, 3},
	{[]string{"npm", "run"}, 3}, {[]string{"pnpm", "run"}, 3}, {[]string{"poetry", "run"}, 3},
	{[]string{"uv", "run"}, 3}, {[]string{"yarn", "run"}, 3},
	{[]string{"uv", "tool"}, 3}, {[]string{"docker", "container"}, 3},
	// aliases of "npm run" and "pnpm run"
	{[]string{"npm", "run-script"}, 3}, {[]string{"npm", "rum"}, 3}, {[]string{"npm", "urn"}, 3},
	{[]string{"pnpm", "run-script"}, 3},
	// groups with destructive subcommands (prune, rm, delete, clear, set): read-only ones only
	{[]string{"git", "stash"}, neverLearned},
	{[]string{"git", "stash", "list"}, 3}, {[]string{"git", "stash", "show"}, 3},
	{[]string{"docker", "system"}, neverLearned}, {[]string{"docker", "system", "df"}, 3},
	{[]string{"docker", "volume"}, neverLearned},
	{[]string{"docker", "volume", "ls"}, 3}, {[]string{"docker", "volume", "inspect"}, 3},
	{[]string{"docker", "image"}, neverLearned},
	{[]string{"docker", "image", "ls"}, 3}, {[]string{"docker", "image", "inspect"}, 3},
	{[]string{"docker", "network"}, neverLearned},
	{[]string{"docker", "network", "ls"}, 3}, {[]string{"docker", "network", "inspect"}, 3},
	{[]string{"gh", "repo"}, neverLearned}, {[]string{"gh", "repo", "view"}, 3},
	{[]string{"gh", "release"}, neverLearned},
	{[]string{"gh", "release", "list"}, 3}, {[]string{"gh", "release", "view"}, 3},
	{[]string{"gh", "secret"}, neverLearned}, {[]string{"gh", "secret", "list"}, 3},
}

// subcommandWord matches words that can safely be part of a prefix: no flags,
// paths, globs, assignments or URLs.
var subcommandWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:-]*$`)

// Prefix returns the learnable prefix of c, e.g. "npm run test" for
// "npm run test -- --watch". ok=false when c is not generalizable, is on the never-generalize
// list, or its leading words don't form a safe prefix.
func Prefix(c Command) (string, bool) {
	if !c.Generalizable || len(c.Words) == 0 || !safeCommandName(c.Words[0]) {
		return "", false
	}
	depth, known := lookupDepth(c.Words)
	if known && depth == neverLearned {
		return "", false
	}
	if !known {
		depth = 2
	}
	n := prefixLen(c.Words, depth)
	// A prefix must reach exactly its depth: "git" or "uv run" alone would become a rule for
	// every subcommand, and "git -C dir status" must not become "git *".
	if n != depth {
		return "", false
	}
	// An unknown command's first argument must be a subcommand, not another program to run.
	if !known && isProgramName(c.Words[1]) {
		return "", false
	}
	return strings.Join(c.Words[:n], " "), true
}

// safeCommandName rejects names that cannot be matched reliably against the command lists:
// non-subcommand words, never-generalized tools, and any uppercase letter (case-insensitive
// file systems resolve "RM" to rm).
func safeCommandName(name string) bool {
	return subcommandWord.MatchString(name) &&
		name == strings.ToLower(name) &&
		!slices.Contains(neverGeneralize, name)
}

// prefixLen counts the leading words, up to depth, that can be part of a prefix.
func prefixLen(words []string, depth int) int {
	n := 1
	for n < depth && n < len(words) && subcommandWord.MatchString(words[n]) {
		n++
	}
	return n
}

func lookupDepth(words []string) (int, bool) {
	best := -1
	for i, r := range depthTable {
		if hasLeadingWords(words, r.words) {
			if best < 0 || len(r.words) > len(depthTable[best].words) {
				best = i
			}
		}
	}
	if best < 0 {
		return 0, false
	}
	return depthTable[best].depth, true
}
