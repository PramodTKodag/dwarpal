package rules

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// The conformance suite pins Claude Code's documented rule semantics.
// Change a row here first, with a link to the Claude Code doc change, then the matcher.
// Where the docs are silent, a row says so and pins the safer choice: deny and ask may match
// more, allow never matches more.

const (
	webRepo = "github.com/acme/web"
	apiRepo = "github.com/acme/api"
)

// layersOf builds Layers from "<scope> <behavior> <rule>" lines, where scope is
// "company" or "repo" (meaning webRepo).
func layersOf(t *testing.T, lines ...string) Layers {
	t.Helper()
	var l Layers
	for _, line := range lines {
		scope, rest, _ := strings.Cut(line, " ")
		behavior, text, _ := strings.Cut(rest, " ")
		sr := ScopedRule{Scope: Scope{Kind: ScopeCompany}, Behavior: Behavior(behavior), Rule: mustRule(t, text)}
		if scope == "repo" {
			sr.Scope = Scope{Kind: ScopeRepo, Repo: webRepo}
		}
		l = l.Add(sr)
	}
	return l
}

func bash(cmd string) toolcall.Call {
	return toolcall.Call{ToolName: "Bash", Command: cmd, Repo: webRepo}
}

func file(tool, abs, repoPath string) toolcall.Call {
	return toolcall.Call{ToolName: tool, FilePath: abs, RepoPath: repoPath, Repo: webRepo}
}

func webFetch(host string) toolcall.Call {
	return toolcall.Call{ToolName: "WebFetch", URLDomain: host}
}

type conformanceRow struct {
	name  string
	rules []string
	call  toolcall.Call
	want  Outcome
}

func runConformance(t *testing.T, rows []conformanceRow) {
	t.Helper()
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			got := Evaluate(layersOf(t, tt.rules...), tt.call)
			if got.Outcome != tt.want {
				t.Errorf("Evaluate outcome = %q, want %q (matched %v)", got.Outcome, tt.want, got.Matched)
			}
		})
	}
}

func TestConformance(t *testing.T) {
	runConformance(t, []conformanceRow{
		// Evaluation order
		{"no rules is no match", nil, bash("ls"), OutcomeNoMatch},
		{"deny beats allow", []string{"company allow Bash(git *)", "repo deny Bash(git push *)"}, bash("git push origin main"), OutcomeDeny},
		{"ask beats allow", []string{"company allow Bash(git *)", "company ask Bash(git push *)"}, bash("git push"), OutcomeAsk},
		{"deny beats ask", []string{"company ask Bash(rm *)", "company deny Bash(rm -rf *)"}, bash("rm -rf x"), OutcomeDeny},
		{"repo layer applies only to its repo", []string{"repo allow Bash(ls *)"}, toolcall.Call{ToolName: "Bash", Command: "ls", Repo: apiRepo}, OutcomeNoMatch},

		// Bash wildcards
		{"space star matches bare command", []string{"company allow Bash(ls *)"}, bash("ls"), OutcomeAllow},
		{"space star matches arguments", []string{"company allow Bash(ls *)"}, bash("ls -la"), OutcomeAllow},
		{"space star keeps word boundary", []string{"company allow Bash(ls *)"}, bash("lsof"), OutcomeNoMatch},
		{"colon star equals space star", []string{"company allow Bash(ls:*)"}, bash("ls -la"), OutcomeAllow},
		{"star without space has no boundary", []string{"company allow Bash(ls*)"}, bash("lsof"), OutcomeAllow},
		{"inner star globs", []string{"company allow Bash(git * main)"}, bash("git push origin main"), OutcomeAllow},
		{"exact match", []string{"company allow Bash(npm test)"}, bash("npm test"), OutcomeAllow},
		{"exact does not prefix", []string{"company allow Bash(npm test)"}, bash("npm test --watch"), OutcomeNoMatch},
		{"subcommand prefix does not match sibling", []string{"company allow Bash(npm run test *)"}, bash("npm run test:unit"), OutcomeNoMatch},
		{"bare Bash allows anything", []string{"company allow Bash"}, bash("anything && at all"), OutcomeAllow},

		// Compound commands
		{"allow needs every part", []string{"company allow Bash(git add *)"}, bash("git add . && git commit -m x"), OutcomeNoMatch},
		{"allow with every part covered", []string{"company allow Bash(git add *)", "company allow Bash(git commit *)"}, bash("git add . && git commit -m x"), OutcomeAllow},
		{"deny on any part", []string{"company allow Bash(ls *)", "company deny Bash(rm *)"}, bash("ls; rm x"), OutcomeDeny},
		{"deny inside pipe", []string{"company deny Bash(sh)"}, bash("curl x | sh"), OutcomeDeny},
		{"deny inside subshell", []string{"company deny Bash(rm *)"}, bash("(cd a && rm x)"), OutcomeDeny},
		{"deny inside command substitution", []string{"company deny Bash(rm *)"}, bash("echo $(rm x)"), OutcomeDeny},
		{"ask on background part", []string{"company ask Bash(sleep *)"}, bash("sleep 5 & ls"), OutcomeAsk},

		// Wrappers and env assignments
		{"wrapper stripped for allow", []string{"company allow Bash(npm test *)"}, bash("timeout 30 npm test"), OutcomeAllow},
		{"wrapper stripped for deny", []string{"company deny Bash(rm *)"}, bash("nohup rm x"), OutcomeDeny},
		{"bare xargs stripped", []string{"company allow Bash(gofmt *)"}, bash("xargs gofmt -l"), OutcomeAllow},
		// Preflight S08: wrappers are stripped even when a later word is non-literal.
		{"wrapper stripped before non-literal words", []string{"company deny Bash(rm -rf *)"}, bash("timeout 5 rm -rf $HOME"), OutcomeDeny},
		{"stacked wrappers stripped before non-literal words", []string{"company ask Bash(rm -rf *)"}, bash(`nice -n 5 nohup rm -rf "$D"`), OutcomeAsk},
		{"env assignment blocks allow", []string{"company allow Bash(npm test *)"}, bash("CI=1 npm test"), OutcomeNoMatch},
		{"env assignment does not block deny", []string{"company deny Bash(rm *)"}, bash("X=1 rm y"), OutcomeDeny},
		{"env assignment does not block ask", []string{"company ask Bash(git push *)"}, bash("GIT_SSH=x git push"), OutcomeAsk},
		{"unparseable never allowed", []string{"company allow Bash(echo *)"}, bash("echo 'open"), OutcomeNoMatch},
		{"unparseable still denied by raw text", []string{"company deny Bash(echo *)"}, bash("echo 'open"), OutcomeDeny},

		// Quoting. The docs are silent on quotes; the safer choice: deny and ask also match the
		// unquoted words, allow matches only the command text as written.
		{"quoted words still denied", []string{"company deny Bash(rm -rf *)"}, bash(`"rm" -rf build`), OutcomeDeny},
		{"escaped words still denied", []string{"company deny Bash(rm -rf *)"}, bash(`\rm -rf build`), OutcomeDeny},
		{"quoted words still asked", []string{"company ask Bash(git push *)"}, bash("git 'push' origin"), OutcomeAsk},
		{"quoted words do not widen allow", []string{"company allow Bash(git push origin)"}, bash(`git push "origin"`), OutcomeNoMatch},

		// Path anchors
		{"slash is repo root", []string{"repo allow Edit(/src/**)"}, file("Edit", "/Users/a/web/src/x.ts", "src/x.ts"), OutcomeAllow},
		{"slash is not any depth", []string{"repo allow Edit(/src/**)"}, file("Edit", "/Users/a/web/lib/src/x.ts", "lib/src/x.ts"), OutcomeNoMatch},
		{"double slash is absolute", []string{"company deny Read(//etc/**)"}, file("Read", "/etc/passwd", ""), OutcomeDeny},
		{"tilde is home on macOS", []string{"company deny Read(~/.ssh/**)"}, file("Read", "/Users/a/.ssh/id_ed25519", ""), OutcomeDeny},
		{"tilde is home on Linux", []string{"company deny Read(~/.ssh/**)"}, file("Read", "/home/a/.ssh/id_ed25519", ""), OutcomeDeny},
		{"tilde is home on Windows", []string{"company deny Read(~/.ssh/**)"}, file("Read", `C:\Users\a\.ssh\id_rsa`, ""), OutcomeDeny},
		{"tilde slash alone is the whole home", []string{"company deny Read(~/)"}, file("Read", "/Users/a/.aws/credentials", ""), OutcomeDeny},
		{"bare filename at any depth", []string{"company deny Read(.env)"}, file("Read", "/Users/a/web/config/.env", "config/.env"), OutcomeDeny},
		// A bare name is relative to the cwd. Allow matches it only below the repo root (repo rules,
		// path resolved); deny and ask match it anywhere in the absolute path.
		{"bare name allow stays inside the repo", []string{"repo allow Edit(config)"}, file("Edit", "/Users/a/.ssh/config", "x"), OutcomeNoMatch},
		{"bare name allow matches in the repo", []string{"repo allow Edit(config)"}, file("Edit", "/Users/a/web/config", "config"), OutcomeAllow},
		{"bare glob allow matches at depth in the repo", []string{"repo allow Edit(*.json)"}, file("Edit", "/Users/a/web/app/p.json", "app/p.json"), OutcomeAllow},
		{"bare name deny matches outside the repo", []string{"repo deny Edit(config)"}, file("Edit", "/Users/a/.ssh/config", "x"), OutcomeDeny},
		{"bare glob at any depth", []string{"company deny Read(*.pem)"}, file("Read", "/Users/a/web/certs/site.pem", "certs/site.pem"), OutcomeDeny},
		{"relative deny at any depth", []string{"company deny Edit(secrets/**)"}, file("Edit", "/Users/a/web/app/secrets/k.txt", "app/secrets/k.txt"), OutcomeDeny},
		{"single star stays in one segment", []string{"repo allow Edit(/src/*)"}, file("Edit", "/Users/a/web/src/a/b.ts", "src/a/b.ts"), OutcomeNoMatch},
		{"double star crosses segments", []string{"repo allow Edit(/src/**/*.ts)"}, file("Edit", "/Users/a/web/src/a/b.ts", "src/a/b.ts"), OutcomeAllow},
		{"directory pattern covers contents", []string{"repo allow Edit(/docs/)"}, file("Edit", "/Users/a/web/docs/a.md", "docs/a.md"), OutcomeAllow},
		// Preflight S09: ".." is resolved before matching.
		{"dot-dot resolved before deny", []string{"company deny Read(~/.ssh/**)"}, file("Read", "/x/../home/u/.ssh/id", ""), OutcomeDeny},
		{"dot-dot resolved before deny on Windows", []string{"company deny Read(~/.ssh/**)"}, file("Read", `C:\tmp\..\Users\a\.ssh\id_rsa`, ""), OutcomeDeny},
		{"dot-dot cannot escape an absolute allow", []string{"company allow Read(//tmp/**)"}, file("Read", "/tmp/../Users/a/.ssh/id", ""), OutcomeNoMatch},
		{"dot-dot cannot escape a repo allow", []string{"repo allow Edit(/src/**)"}, file("Edit", "/Users/a/web/.git/config", "src/../.git/config"), OutcomeNoMatch},

		// Tool coverage
		{"Edit covers Write", []string{"repo allow Edit(/src/**)"}, file("Write", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeAllow},
		{"Edit covers NotebookEdit", []string{"repo allow Edit(/src/**)"}, file("NotebookEdit", "/Users/a/web/src/n.ipynb", "src/n.ipynb"), OutcomeAllow},
		{"Edit covers MultiEdit", []string{"repo allow Edit(/src/**)"}, file("MultiEdit", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeAllow},
		{"Read covers Grep", []string{"repo allow Read(/src/**)"}, file("Grep", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeAllow},
		{"Read allow does not allow Edit", []string{"repo allow Read(/src/**)"}, file("Edit", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeNoMatch},
		{"Read deny blocks Edit", []string{"company deny Read(.env)", "repo allow Edit(/**)"}, file("Edit", "/Users/a/web/.env", ".env"), OutcomeDeny},
		{"Write path rules never match", []string{"repo allow Write(/src/**)"}, file("Write", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeNoMatch},
		{"Grep path rules never match", []string{"repo allow Grep(/src/**)"}, file("Grep", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeNoMatch},
		{"bare Edit covers all edits", []string{"company allow Edit"}, file("Write", "/x/y", ""), OutcomeAllow},
		{"path rule ignores call without path", []string{"company deny Read(.env)"}, file("Read", "", ""), OutcomeNoMatch},

		// WebFetch
		{"domain exact", []string{"company allow WebFetch(domain:docs.github.com)"}, webFetch("docs.github.com"), OutcomeAllow},
		{"domain is case-insensitive", []string{"company allow WebFetch(domain:Docs.GitHub.com)"}, webFetch("docs.github.com"), OutcomeAllow},
		{"domain excludes subdomains", []string{"company allow WebFetch(domain:github.com)"}, webFetch("docs.github.com"), OutcomeNoMatch},
		{"wildcard covers deep subdomains", []string{"company allow WebFetch(domain:*.github.com)"}, webFetch("a.b.github.com"), OutcomeAllow},
		{"wildcard excludes apex", []string{"company allow WebFetch(domain:*.github.com)"}, webFetch("github.com"), OutcomeNoMatch},
		// The docs are silent on a fully qualified host; "evil.com." is the same host as "evil.com".
		{"trailing dot is the same host", []string{"company deny WebFetch(domain:evil.com)"}, webFetch("evil.com."), OutcomeDeny},
		// The docs define only "*.x.com". A bare "*" denies or asks for every host (the safe
		// direction) and allows nothing.
		{"deny star domain covers every host", []string{"company deny WebFetch(domain:*)"}, webFetch("docs.github.com"), OutcomeDeny},
		{"ask star domain covers every host", []string{"company ask WebFetch(domain:*)"}, webFetch("example.org"), OutcomeAsk},
		{"allow star domain allows nothing", []string{"company allow WebFetch(domain:*)"}, webFetch("docs.github.com"), OutcomeNoMatch},

		// MCP
		{"mcp server rule", []string{"company allow mcp__github"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeAllow},
		{"mcp server wildcard", []string{"company allow mcp__github__*"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeAllow},
		{"mcp exact tool", []string{"company allow mcp__github__create_pr"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeAllow},
		{"mcp other tool", []string{"company allow mcp__github__create_pr"}, toolcall.Call{ToolName: "mcp__github__merge_pr"}, OutcomeNoMatch},
		{"mcp server prefix needs separator", []string{"company allow mcp__git"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeNoMatch},
		// The accepted forms name a server; "mcp__*" is not one of them (design: no wildcards).
		{"mcp wildcard without server never allows", []string{"company allow mcp__*"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeNoMatch},
	})
}

// TestConformanceKnownLimits pins behavior where the matcher cannot follow Claude Code exactly,
// or where the docs are silent. Each row is the current outcome, not a desired one: a change
// here is a semantics change and needs the same review as any other row.
func TestConformanceKnownLimits(t *testing.T) {
	runConformance(t, []conformanceRow{
		// Preflight S10: only /Users/<x>, /home/<x> and /c/Users/<x> are home; /root is not.
		{"known limit: /root is not home", []string{"company deny Read(~/.ssh/**)"}, file("Read", "/root/.ssh/id_ed25519", ""), OutcomeNoMatch},
		// Preflight S10: Command.Text drops redirects, so a Bash allow cannot see a file write.
		{"known limit: redirects are invisible to allow", []string{"company allow Bash(echo *)"}, bash("echo x > ~/.bashrc"), OutcomeAllow},
		// Preflight S10: matching is case-sensitive, but macOS and Windows file systems are not.
		{"known limit: path case is significant", []string{"company deny Read(~/.ssh/**)"}, file("Read", "/Users/a/.SSH/id_ed25519", ""), OutcomeNoMatch},
		// The docs do not say whether "\(" and "\)" are unescaped in a specifier; it is kept verbatim.
		{"known limit: escaped parentheses are verbatim", []string{`company deny Bash(echo \(x\))`}, bash(`echo \(x\)`), OutcomeDeny},
		// Only the documented wrappers are stripped; runners such as sudo and env are not.
		{"known limit: sudo is not stripped", []string{"company deny Bash(rm *)"}, bash("sudo rm x"), OutcomeNoMatch},
		{"known limit: env is not stripped", []string{"company deny Bash(rm *)"}, bash("env A=b rm x"), OutcomeNoMatch},
		// A wrapper whose argument is an expansion may hide the real command head, so it stays.
		{"known limit: wrapper with non-literal argument", []string{"company deny Bash(rm -rf *)"}, bash("timeout $T rm -rf x"), OutcomeNoMatch},
		// Unquoting needs every word to be literal; fixing this needs a bashcmd contract change
		// (owner decision).
		{"known limit: quoted head with non-literal word", []string{"company deny Bash(rm -rf *)"}, bash(`"rm" -rf $HOME`), OutcomeNoMatch},
		{"known limit: escaped head with non-literal word", []string{"company deny Bash(rm -rf *)"}, bash(`\rm -rf $HOME`), OutcomeNoMatch},
		// Windows spellings that name the same file are not normalized.
		{"known limit: Windows long-path prefix", []string{"company deny Read(~/.ssh/**)"}, file("Read", `\\?\C:\Users\a\.ssh\id_rsa`, ""), OutcomeNoMatch},
		{"known limit: Windows trailing dot", []string{"company deny Read(~/.ssh/**)"}, file("Read", `C:\Users\a\.ssh.\id_rsa`, ""), OutcomeNoMatch},
		{"known limit: Windows trailing space", []string{"company deny Read(~/.ssh/**)"}, file("Read", `C:\Users\a\.ssh \id_rsa`, ""), OutcomeNoMatch},
		{"known limit: Windows lowercase users folder", []string{"company deny Read(~/.ssh/**)"}, file("Read", `c:\users\a\.ssh\id_rsa`, ""), OutcomeNoMatch},
		// "/p" rules use RepoPath, which repopath cuts at the LAST segment equal to the repo name,
		// so /Users/a/web/src/web/x.ts resolves to "x.ts".
		{"known limit: repo path cut at the last repo-name segment", []string{"repo deny Edit(/src/**)"}, file("Edit", "/Users/a/web/src/web/x.ts", "x.ts"), OutcomeNoMatch},
		// "mcp__*" names no server, so it matches nothing for any behavior, including deny and ask.
		{"known limit: mcp wildcard without server never denies", []string{"company deny mcp__*"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeNoMatch},
		// A search of the denied directory itself: "**" needs at least one segment below it.
		{"known limit: Grep of a denied directory", []string{"company deny Read(~/.ssh/**)"}, file("Grep", "/Users/a/.ssh", ""), OutcomeNoMatch},
		// An unparseable command matches deny and ask only as one raw string.
		{"known limit: unparseable compound", []string{"company deny Bash(rm *)"}, bash("ls\nrm x\necho 'open"), OutcomeNoMatch},
		// Symlinks are not resolved (/etc is /private/etc on macOS).
		{"known limit: symlinks are not resolved", []string{"company deny Read(//etc/**)"}, file("Read", "/private/etc/passwd", ""), OutcomeNoMatch},
		// Specifiers on tools other than Bash, Read, Edit and WebFetch never match.
		{"known limit: other tool specifiers never match", []string{"company deny Agent(Explore)"}, toolcall.Call{ToolName: "Agent"}, OutcomeNoMatch},
	})
}

func TestEvaluateUnverifiable(t *testing.T) {
	tests := []struct {
		name         string
		rules        []string
		call         toolcall.Call
		want         Outcome
		unverifiable []string // the subset of rules that must be reported
	}{
		{"dot slash is cwd", []string{"company allow Edit(./src/**)"}, file("Edit", "/Users/a/web/src/x.ts", "src/x.ts"), OutcomeNoMatch, []string{"company allow Edit(./src/**)"}},
		{"relative allow is cwd", []string{"company allow Edit(src/**)"}, file("Edit", "/Users/a/web/src/x.ts", "src/x.ts"), OutcomeNoMatch, []string{"company allow Edit(src/**)"}},
		{"repo-root rule on unresolved path", []string{"repo deny Edit(/src/**)"}, file("Edit", "/tmp/x.ts", ""), OutcomeNoMatch, []string{"repo deny Edit(/src/**)"}},
		// The docs anchor "/p" to the settings source; for the managed file that is not a repo.
		{"company slash rule is not repo root", []string{"company allow Edit(/src/**)"}, file("Edit", "/Users/a/web/src/x.ts", "src/x.ts"), OutcomeNoMatch, []string{"company allow Edit(/src/**)"}},
		{"company slash deny is not repo root", []string{"company deny Read(/secrets/**)"}, file("Read", "/Users/a/web/secrets/k", "secrets/k"), OutcomeNoMatch, []string{"company deny Read(/secrets/**)"}},
		{"absolute rule on relative path", []string{"company deny Read(//etc/**)"}, file("Read", "etc/passwd", ""), OutcomeNoMatch, []string{"company deny Read(//etc/**)"}},
		{"home rule on relative path", []string{"company allow Read(~/notes/**)"}, file("Read", "Users/a/notes/x", ""), OutcomeNoMatch, []string{"company allow Read(~/notes/**)"}},
		{"repo path outside the root", []string{"repo allow Edit(/**)"}, file("Edit", "/Users/a/x", "../x"), OutcomeNoMatch, []string{"repo allow Edit(/**)"}},
		// A bare-name allow is cwd-anchored: verifiable only as a repo rule with a resolved path.
		{"company bare name allow", []string{"company allow Edit(*.json)"}, file("Edit", "/Users/a/web/p.json", "p.json"), OutcomeNoMatch, []string{"company allow Edit(*.json)"}},
		{"bare name allow on unresolved path", []string{"repo allow Edit(config)"}, file("Edit", "/tmp/config", ""), OutcomeNoMatch, []string{"repo allow Edit(config)"}},
		{"only the unverifiable rule is reported", []string{"company allow Edit(src/**)", "repo allow Edit(/lib/**)"}, file("Edit", "/Users/a/web/src/x.ts", "src/x.ts"), OutcomeNoMatch, []string{"company allow Edit(src/**)"}},
		// An unverifiable deny does not block an allow; replay must surface it.
		{"unverifiable deny does not block allow", []string{"company deny Edit(/src/**)", "repo allow Edit(/src/**)"}, file("Edit", "/Users/a/web/src/x.ts", "src/x.ts"), OutcomeAllow, []string{"company deny Edit(/src/**)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Evaluate(layersOf(t, tt.rules...), tt.call)
			want := layersOf(t, tt.unverifiable...).Rules()
			if got.Outcome != tt.want {
				t.Errorf("Evaluate outcome = %q, want %q", got.Outcome, tt.want)
			}
			if diff := cmp.Diff(want, got.Unverifiable); diff != "" {
				t.Errorf("Unverifiable mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestEvaluatePathologicalGlob guards against a hostile settings file (repo settings are
// committed by anyone with push access) stalling evaluation with many "**" segments.
func TestEvaluatePathologicalGlob(t *testing.T) {
	rule := "company deny Read(" + strings.Repeat("**/*/", 16) + "x)"
	call := file("Read", "/"+strings.Repeat("a/", 48)+"y", "")
	if got := Evaluate(layersOf(t, rule), call); got.Outcome != OutcomeNoMatch {
		t.Errorf("Evaluate outcome = %q, want %q", got.Outcome, OutcomeNoMatch)
	}
}

func TestEvaluateMatchedRules(t *testing.T) {
	l := layersOf(t, "company allow Bash(git add *)", "repo allow Bash(git commit *)", "company allow Bash(ls *)")
	got := Evaluate(l, bash("git add . && git commit -m x"))
	var names []string
	for _, sr := range got.Matched {
		names = append(names, sr.Rule.String())
	}
	if strings.Join(names, ",") != "Bash(git add *),Bash(git commit *)" {
		t.Errorf("Matched = %v, want the two rules that covered the parts", names)
	}
}
