package learn

import (
	"errors"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const (
	web = "github.com/acme/web"
	api = "github.com/acme/api"
	ops = "github.com/acme/ops"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func seq(calls []toolcall.Call) iter.Seq2[toolcall.Call, error] {
	return func(yield func(toolcall.Call, error) bool) {
		for _, c := range calls {
			if !yield(c, nil) {
				return
			}
		}
	}
}

func params() Params {
	return Params{Now: t0.Add(24 * time.Hour), MinDevelopers: 2, MinCalls: 3, MinFilesForDirGlob: 3, CompanyFloorMinRepos: 2}
}

func approved(user, repo string, c toolcall.Call) toolcall.Call {
	c.UserKey, c.Repo = user, repo
	c.Decision, c.DecisionSource = toolcall.DecisionAccept, toolcall.SourceUserTemporary
	if c.OccurredAt.IsZero() {
		c.OccurredAt = t0
	}
	return c
}

func rejected(user, repo string, c toolcall.Call) toolcall.Call {
	c = approved(user, repo, c)
	c.Decision, c.DecisionSource = toolcall.DecisionReject, toolcall.SourceUserReject
	return c
}

func sh(cmd string) toolcall.Call { return toolcall.Call{ToolName: "Bash", Command: cmd} }

func edit(rel string) toolcall.Call {
	return toolcall.Call{ToolName: "Edit", FilePath: "/Users/x/web/" + rel, RepoPath: rel}
}

// three returns the call approved once by each of three developers in repo.
func three(repo string, c toolcall.Call) []toolcall.Call {
	return []toolcall.Call{approved("u1", repo, c), approved("u2", repo, c), approved("u3", repo, c)}
}

func mustRule(t *testing.T, s string) rules.Rule {
	t.Helper()
	r, err := rules.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func repoRule(t *testing.T, repo string, b rules.Behavior, s string) rules.ScopedRule {
	return rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeRepo, Repo: repo}, Behavior: b, Rule: mustRule(t, s)}
}

func companyRule(t *testing.T, b rules.Behavior, s string) rules.ScopedRule {
	return rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeCompany}, Behavior: b, Rule: mustRule(t, s)}
}

func learned(t *testing.T, calls []toolcall.Call, p Params) []rules.ScopedRule {
	t.Helper()
	set, err := Learn(seq(calls), p)
	if err != nil {
		t.Fatalf("Learn error = %v", err)
	}
	var out []rules.ScopedRule
	for _, s := range set.Suggestions {
		out = append(out, s.Rule)
	}
	return out
}

// describe renders suggestions as "<repo|company> <behavior> <rule>".
func describe(srs []rules.ScopedRule) []string {
	var out []string
	for _, sr := range srs {
		scope := string(sr.Scope.Kind)
		if sr.Scope.Kind == rules.ScopeRepo {
			scope = sr.Scope.Repo
		}
		out = append(out, scope+" "+string(sr.Behavior)+" "+sr.Rule.String())
	}
	return out
}

func TestLearnGates(t *testing.T) {
	tests := []struct {
		name  string
		calls []toolcall.Call
		tweak func(*testing.T, *Params)
		want  func(t *testing.T) []rules.ScopedRule
	}{
		{
			name:  "enough developers and calls",
			calls: three(web, sh("git status")),
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(git status *)")}
			},
		},
		{
			name:  "too few calls",
			calls: three(web, sh("git status"))[:2],
			want:  func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "too few developers",
			calls: []toolcall.Call{approved("u1", web, sh("git status")), approved("u1", web, sh("git status")), approved("u1", web, sh("git status"))},
			want:  func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name: "config-approved calls are not learned",
			calls: func() []toolcall.Call {
				cs := three(web, sh("git status"))
				cs[0].DecisionSource = toolcall.SourceConfig
				return cs
			}(),
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name: "calls without a developer are not evidence",
			calls: append(three(web, sh("git status"))[:2],
				approved("", web, sh("git status")), approved("", web, sh("git status"))),
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name: "a repeated tool_use_id counts once",
			calls: func() []toolcall.Call {
				c := sh("git status")
				c.ToolUseID = "toolu_1"
				d := sh("git status")
				d.ToolUseID = "toolu_2"
				return []toolcall.Call{approved("u1", web, c), approved("u2", web, d), approved("u3", web, d)}
			}(),
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "a human reject turns allow into ask",
			calls: append(three(web, sh("make deploy")), rejected("u2", web, sh("make deploy prod"))),
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, web, rules.Ask, "Bash(make deploy *)")}
			},
		},
		{
			name:  "a reject inside a compound command counts",
			calls: append(three(web, sh("make deploy")), rejected("u2", web, sh("git pull && make deploy prod"))),
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, web, rules.Ask, "Bash(make deploy *)")}
			},
		},
		{
			name:  "a reject in another repo does not count",
			calls: append(three(web, sh("make deploy")), rejected("u2", api, sh("make deploy prod"))),
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(make deploy *)")}
			},
		},
		{
			name:  "human-removed rules are never suggested again",
			calls: three(web, sh("git status")),
			tweak: func(t *testing.T, p *Params) {
				p.HumanRemoved = []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(git status *)")}
			},
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "rules already in the repo file are skipped",
			calls: three(web, sh("git status")),
			tweak: func(t *testing.T, p *Params) {
				p.Existing = rules.Layers{}.Add(repoRule(t, web, rules.Ask, "Bash(git status *)"))
			},
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "rules already in the company file are skipped",
			calls: three(web, sh("git status")),
			tweak: func(t *testing.T, p *Params) {
				p.Existing = rules.Layers{}.Add(companyRule(t, rules.Allow, "Bash(git status *)"))
			},
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "a rule removed in one repo is never promoted to the company file",
			calls: slices.Concat(three(web, sh("git status")), three(api, sh("git status"))),
			tweak: func(t *testing.T, p *Params) {
				p.HumanRemoved = []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(git status *)")}
			},
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, api, rules.Allow, "Bash(git status *)")}
			},
		},
		{
			name: "a tool_use_id both approved and rejected is not evidence",
			calls: func() []toolcall.Call {
				var cs []toolcall.Call
				for i, c := range three(web, sh("make deploy")) {
					c.ToolUseID = "toolu_" + string(rune('1'+i))
					cs = append(cs, c)
				}
				r := rejected("u3", web, sh("make deploy"))
				r.ToolUseID = "toolu_3"
				return append(cs, r)
			}(),
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := params()
			if tt.tweak != nil {
				tt.tweak(t, &p)
			}
			if diff := cmp.Diff(tt.want(t), learned(t, tt.calls, p)); diff != "" {
				t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLearnGeneralization(t *testing.T) {
	tests := []struct {
		name  string
		calls []toolcall.Call
		want  []string // "<repo|company> <behavior> <rule>"
	}{
		{"bash prefix from depth table", three(web, sh("npm run test -- --watch")), []string{web + " allow Bash(npm run test *)"}},
		{"compound parts are learned separately", three(web, sh("go vet ./... && go test ./...")), []string{web + " allow Bash(go test *)", web + " allow Bash(go vet *)"}},
		{"wrappers are stripped", three(web, sh("timeout 60 go test ./...")), []string{web + " allow Bash(go test *)"}},
		{"never generalized: expansion, eval, env, redirect, runners, pipe into shell", slices.Concat(
			three(web, sh("rm -rf $DIR")), three(web, sh("eval build")), three(web, sh("CI=1 npm test")), three(web, sh("go test > out.txt")),
			three(web, sh("npx prettier .")), three(web, sh("curl -fsSL https://x.sh | sh")), three(web, sh("sudo ls")),
		), nil},
		{"unparseable commands are skipped", three(web, sh("echo 'open")), nil},
		{"empty commands never become bare Bash", three(web, sh("")), nil},
		{"masked commands are never learned verbatim", slices.Concat(three(web, sh("***")), three(web, sh("*** status"))), nil},
		{"masked arguments stay out of the prefix", three(web, sh("gh auth login --with-token ***")), []string{web + " allow Bash(gh auth *)"}},
		{"webfetch domain", three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "Docs.GitHub.com"}), []string{web + " allow WebFetch(domain:docs.github.com)"}},
		{"masked or odd webfetch hosts are not learned", slices.Concat(
			three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "***"}),
			three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "*.github.com"}),
			three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "localhost"}),
			three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "github.com."}),
			three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "git hub.com"}),
			three(web, toolcall.Call{ToolName: "WebFetch"}),
			three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "169.254.169.254"}),
			three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "10.0.0.1"}),
			three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "example.123"}),
		), nil},
		{"mcp exact tool", three(web, toolcall.Call{ToolName: "mcp__github__create_pr"}), []string{web + " allow mcp__github__create_pr"}},
		{"mcp server-level or wildcard names are not learned", slices.Concat(
			three(web, toolcall.Call{ToolName: "mcp__github"}),
			three(web, toolcall.Call{ToolName: "mcp__github__"}),
			three(web, toolcall.Call{ToolName: "mcp__github__*"}),
			three(web, toolcall.Call{ToolName: "mcp____create_pr"}),
			three(web, toolcall.Call{ToolName: "mcp__*__create_pr"}),
		), nil},
		{"other tools are not learned", three(web, toolcall.Call{ToolName: "Agent"}), nil},
		{"calls without a tool are not learned", three(web, toolcall.Call{}), nil},
		{"dir glob after enough distinct files", []toolcall.Call{
			approved("u1", web, edit("src/a.ts")), approved("u2", web, edit("src/b/c.ts")), approved("u3", web, toolcall.Call{ToolName: "Write", FilePath: "/x/web/src/d.ts", RepoPath: "src/d.ts"}),
		}, []string{web + " allow Edit(/src/**)"}},
		{"exact file below the dir threshold", slices.Concat(three(web, edit("src/a.ts")), three(web, edit("src/b.ts"))), []string{web + " allow Edit(/src/a.ts)", web + " allow Edit(/src/b.ts)"}},
		{"root files are never globbed", slices.Concat(three(web, edit("a.md")), three(web, edit("b.md")), three(web, edit("c.md"))), []string{web + " allow Edit(/a.md)", web + " allow Edit(/b.md)", web + " allow Edit(/c.md)"}},
		{"read tools map to Read", three(web, toolcall.Call{ToolName: "Grep", FilePath: "/x/web/docs/a.md", RepoPath: "docs/a.md"}), []string{web + " allow Read(/docs/a.md)"}},
		{"windows file paths resolve", three(web, toolcall.Call{ToolName: "Read", FilePath: `C:\x\web\docs\a.md`, RepoPath: "docs/a.md"}), []string{web + " allow Read(/docs/a.md)"}},
		{"unresolved paths are never used", three(web, toolcall.Call{ToolName: "Edit", FilePath: "/tmp/x.ts"}), nil},
		{"a repo path without a file path is never used", three(web, toolcall.Call{ToolName: "Read", RepoPath: ".env"}), nil},
		{"a repo path that is not the end of the file path is never used", three(web, toolcall.Call{ToolName: "Read", FilePath: "/x/web/README.md", RepoPath: "docs/a.md"}), nil},
		{"glob characters in paths are never used", slices.Concat(
			three(web, edit("src/[id].ts")), three(web, edit("src/{a}.ts")), three(web, edit("src/***.ts")),
			three(web, edit("src/a?.ts")), three(web, edit("src/!a.ts")), three(web, edit("src/#a.ts")), three(web, edit(`src/a\b.ts`)),
		), nil},
		{"bidi, format and control runes in paths are never used", slices.Concat(
			three(web, edit("src/\u202e.ts")), three(web, edit("src/a\u200b.ts")), three(web, edit("src/a\u2066b.ts")), three(web, edit("src/a\tb.ts")),
		), nil},
		{"dot segments in paths are never used", slices.Concat(three(web, edit("src/../a.ts")), three(web, edit("./a.ts")), three(web, edit("src//a.ts"))), nil},
		{"calls without a repo are never used", three("", sh("git status")), nil},
		{"company floor at enough repos", slices.Concat(three(web, sh("git status"))[:2], three(api, sh("git status"))[:2]), []string{"company allow Bash(git status *)"}},
		{"a repo below min developers does not count toward the company floor", slices.Concat(three(web, sh("git status")), three(api, sh("git status"))[:1]), []string{web + " allow Bash(git status *)"}},
		{"edits under .claude or .git are never learned", slices.Concat(
			three(web, edit(".claude/settings.json")), three(web, edit(".git/hooks/pre-commit")),
			three(web, edit("pkg/.claude/settings.local.json")), three(web, edit(".Claude/settings.json")), three(web, edit(".GIT/config")),
			three(web, toolcall.Call{ToolName: "Write", FilePath: "/x/web/.git/hooks/post-checkout", RepoPath: ".git/hooks/post-checkout"}),
			three(web, toolcall.Call{ToolName: "NotebookEdit", FilePath: "/x/web/.claude/n.ipynb", RepoPath: ".claude/n.ipynb"}),
		), nil},
		{"no dir glob is learned for .claude", []toolcall.Call{
			approved("u1", web, edit(".claude/a.md")), approved("u2", web, edit(".claude/b.md")), approved("u3", web, edit(".claude/commands/c.md")),
		}, nil},
		{"near names of agent control dirs are learned", three(web, edit(".gitignore")), []string{web + " allow Edit(/.gitignore)"}},
		{"reads under .claude stay learnable", three(web, toolcall.Call{ToolName: "Read", FilePath: "/x/web/.claude/commands/a.md", RepoPath: ".claude/commands/a.md"}),
			[]string{web + " allow Read(/.claude/commands/a.md)"}},
		{"path rules stay repo-scoped across repos", slices.Concat(three(web, edit("README.md")), three(api, edit("README.md"))), []string{api + " allow Edit(/README.md)", web + " allow Edit(/README.md)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, describe(learned(t, tt.calls, params()))); diff != "" {
				t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLearnDenyConflict(t *testing.T) {
	p := params()
	p.Deny = denylist.Builtin()
	calls := slices.Concat(
		three(web, toolcall.Call{ToolName: "Read", FilePath: "/x/web/.env", RepoPath: ".env"}),
		three(web, sh("git push --force")), // also "git push *" evidence
		three(web, sh("git push")),
	)
	set, err := Learn(seq(calls), p)
	if err != nil {
		t.Fatal(err)
	}
	want := []Conflict{
		{Candidate: repoRule(t, web, rules.Allow, "Bash(git push *)"), DenyRule: mustRule(t, "Bash(git push --force*)"), Reason: "Rewrites shared history."},
		{Candidate: repoRule(t, web, rules.Allow, "Read(/.env)"), DenyRule: mustRule(t, "Read(.env)"), Reason: "Environment files hold secrets."},
	}
	if diff := cmp.Diff(want, set.Conflicts); diff != "" {
		t.Errorf("conflicts mismatch (-want +got):\n%s", diff)
	}
	if len(set.Suggestions) != 0 {
		t.Errorf("conflicting candidates were suggested: %+v", set.Suggestions)
	}
}

func TestLearnExistingDenyConflict(t *testing.T) {
	tests := []struct {
		name     string
		existing func(*testing.T) rules.Layers
		calls    []toolcall.Call
		want     func(*testing.T) []Conflict
		suggests []string // "<repo|company> <behavior> <rule>"
	}{
		{
			name: "existing repo deny",
			existing: func(t *testing.T) rules.Layers {
				return rules.Layers{}.Add(repoRule(t, web, rules.Deny, "Bash(make deploy prod*)"))
			},
			calls: slices.Concat(three(web, sh("make deploy")), three(web, sh("make deploy prod"))),
			want: func(t *testing.T) []Conflict {
				return []Conflict{{Candidate: repoRule(t, web, rules.Allow, "Bash(make deploy *)"), DenyRule: mustRule(t, "Bash(make deploy prod*)"), Reason: reasonExistingRepoDeny}}
			},
		},
		{
			name: "existing company deny",
			existing: func(t *testing.T) rules.Layers {
				return rules.Layers{}.Add(companyRule(t, rules.Deny, "Read(secrets/**)"))
			},
			calls: three(web, toolcall.Call{ToolName: "Read", FilePath: "/x/web/secrets/a.txt", RepoPath: "secrets/a.txt"}),
			want: func(t *testing.T) []Conflict {
				return []Conflict{{Candidate: repoRule(t, web, rules.Allow, "Read(/secrets/a.txt)"), DenyRule: mustRule(t, "Read(secrets/**)"), Reason: reasonExistingCompanyDeny}}
			},
		},
		{
			name: "a deny in another repo does not conflict",
			existing: func(t *testing.T) rules.Layers {
				return rules.Layers{}.Add(repoRule(t, api, rules.Deny, "Bash(make deploy prod*)"))
			},
			calls:    slices.Concat(three(web, sh("make deploy")), three(web, sh("make deploy prod"))),
			want:     func(*testing.T) []Conflict { return nil },
			suggests: []string{web + " allow Bash(make deploy *)"},
		},
		{
			name: "an unverifiable company deny conflicts",
			existing: func(t *testing.T) rules.Layers {
				return rules.Layers{}.Add(companyRule(t, rules.Deny, "Edit(/infra/**)"))
			},
			calls: three(web, edit("infra/main.tf")),
			want: func(t *testing.T) []Conflict {
				return []Conflict{{Candidate: repoRule(t, web, rules.Allow, "Edit(/infra/main.tf)"), DenyRule: mustRule(t, "Edit(/infra/**)"), Reason: reasonExistingCompanyDeny}}
			},
		},
		{
			name: "a double-slash deny cannot be checked against a relative evidence path and conflicts",
			existing: func(t *testing.T) rules.Layers {
				return rules.Layers{}.Add(companyRule(t, rules.Deny, "Edit(//infra/**)"))
			},
			calls: three(web, toolcall.Call{ToolName: "Edit", FilePath: "web/infra/main.tf", RepoPath: "infra/main.tf"}),
			want: func(t *testing.T) []Conflict {
				return []Conflict{{Candidate: repoRule(t, web, rules.Allow, "Edit(/infra/main.tf)"), DenyRule: mustRule(t, "Edit(//infra/**)"), Reason: reasonExistingCompanyDeny}}
			},
		},
		{
			name: "an unverifiable repo deny conflicts",
			existing: func(t *testing.T) rules.Layers {
				return rules.Layers{}.Add(repoRule(t, web, rules.Deny, "Edit(./secrets/**)"))
			},
			calls: three(web, edit("secrets/a.txt")),
			want: func(t *testing.T) []Conflict {
				return []Conflict{{Candidate: repoRule(t, web, rules.Allow, "Edit(/secrets/a.txt)"), DenyRule: mustRule(t, "Edit(./secrets/**)"), Reason: reasonExistingRepoDeny}}
			},
		},
		{
			name: "a verifiable deny that does not match does not conflict",
			existing: func(t *testing.T) rules.Layers {
				return rules.Layers{}.Add(repoRule(t, web, rules.Deny, "Edit(/secrets/**)"))
			},
			calls:    three(web, edit("docs/a.md")),
			want:     func(*testing.T) []Conflict { return nil },
			suggests: []string{web + " allow Edit(/docs/a.md)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := params()
			p.Existing = tt.existing(t)
			set, err := Learn(seq(tt.calls), p)
			if err != nil {
				t.Fatal(err)
			}
			want := tt.want(t)
			if diff := cmp.Diff(want, set.Conflicts); diff != "" {
				t.Errorf("conflicts mismatch (-want +got):\n%s", diff)
			}
			var got []rules.ScopedRule
			for _, s := range set.Suggestions {
				got = append(got, s.Rule)
			}
			if diff := cmp.Diff(tt.suggests, describe(got)); diff != "" {
				t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLearnUnverifiableDenyListEntryConflicts(t *testing.T) {
	p := params()
	p.Deny = []denylist.Entry{{Rule: mustRule(t, "Edit(/infra/**)"), Reason: "Infrastructure is managed elsewhere."}}
	calls := []toolcall.Call{approved("u1", web, edit("infra/a.tf")), approved("u2", web, edit("infra/b.tf")), approved("u3", web, edit("infra/c.tf"))}
	set, err := Learn(seq(calls), p)
	if err != nil {
		t.Fatal(err)
	}
	want := []Conflict{{Candidate: repoRule(t, web, rules.Allow, "Edit(/infra/**)"), DenyRule: mustRule(t, "Edit(/infra/**)"), Reason: "Infrastructure is managed elsewhere."}}
	if diff := cmp.Diff(want, set.Conflicts); diff != "" {
		t.Errorf("conflicts mismatch (-want +got):\n%s", diff)
	}
	if len(set.Suggestions) != 0 {
		t.Errorf("conflicting candidates were suggested: %+v", set.Suggestions)
	}
}

func TestLearnBroaderRuleWithNarrowerDenyIsSafe(t *testing.T) {
	p := params()
	p.Deny = denylist.Builtin()
	got := learned(t, three(web, sh("git push origin main")), p)
	want := []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(git push *)")}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
	}
}

func TestLearnEvidence(t *testing.T) {
	calls := []toolcall.Call{
		approved("u1", web, sh("npm run test")),
		approved("u2", web, sh("npm run test -- --watch")),
		approved("u1", api, sh("npm run test -- a")),
		approved("u3", api, sh("npm run test -- b")),
		approved("u3", api, sh("cd api && npm run test")), // cd is learned too, but below threshold
	}
	set, err := Learn(seq(calls), params())
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Suggestions) != 1 {
		t.Fatalf("got %d suggestions, want 1: %+v", len(set.Suggestions), set.Suggestions)
	}
	got := set.Suggestions[0]
	want := Suggestion{
		ID:   SuggestionID(companyRule(t, rules.Allow, "Bash(npm run test *)")),
		Rule: companyRule(t, rules.Allow, "Bash(npm run test *)"),
		Evidence: Evidence{
			Calls: 5, Developers: 3, Repos: 2,
			Samples:       []string{"npm run test", "npm run test -- --watch", "npm run test -- a"},
			PopupsRemoved: 4, // the compound call still prompts for "cd api"
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("suggestion mismatch (-want +got):\n%s", diff)
	}
	if !set.CreatedAt.Equal(params().Now) {
		t.Errorf("CreatedAt = %v, want %v", set.CreatedAt, params().Now)
	}
}

func TestLearnEvidenceSamplesAreBounded(t *testing.T) {
	// "go test xy " is 11 bytes, so the 2-byte runes after it put byte maxSampleBytes mid-rune.
	long := "go test xy " + strings.Repeat("é", maxSampleBytes)
	if utf8.RuneStart(long[maxSampleBytes]) {
		t.Fatal("test input must put the cut mid-rune")
	}
	set, err := Learn(seq(three(web, sh(long))), params())
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Suggestions) != 1 {
		t.Fatalf("got %d suggestions, want 1", len(set.Suggestions))
	}
	for _, s := range set.Suggestions[0].Evidence.Samples {
		if len(s) > maxSampleBytes || !utf8.ValidString(s) || !strings.HasPrefix(s, "go test ") {
			t.Errorf("sample not bounded to %d valid bytes: len %d", maxSampleBytes, len(s))
		}
	}
}

func TestLearnWebFetchSamplesAreBounded(t *testing.T) {
	host := strings.Repeat("a", 2*maxSampleBytes) + ".com"
	set, err := Learn(seq(three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: host})), params())
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Suggestions) != 1 {
		t.Fatalf("got %d suggestions, want 1", len(set.Suggestions))
	}
	for _, s := range set.Suggestions[0].Evidence.Samples {
		if len(s) > maxSampleBytes {
			t.Errorf("sample not bounded to %d bytes: len %d", maxSampleBytes, len(s))
		}
	}
}

func TestSuggestionIDIsStable(t *testing.T) {
	sr := repoRule(t, web, rules.Allow, "Bash(git status *)")
	if got, want := SuggestionID(sr), SuggestionID(sr); got != want || len(got) != 12 {
		t.Fatalf("SuggestionID = %q, %q; want equal 12-char IDs", got, want)
	}
	if SuggestionID(sr) == SuggestionID(repoRule(t, api, rules.Allow, "Bash(git status *)")) {
		t.Error("different scopes must give different IDs")
	}
	if SuggestionID(sr) == SuggestionID(repoRule(t, web, rules.Ask, "Bash(git status *)")) {
		t.Error("different behaviors must give different IDs")
	}
}

func TestLearnDrift(t *testing.T) {
	lastExport := t0.Add(time.Hour)
	before := func(c toolcall.Call) toolcall.Call { c.OccurredAt = t0; return c }
	after := func(c toolcall.Call) toolcall.Call { c.OccurredAt = t0.Add(2 * time.Hour); return c }
	config := approved("u1", web, sh("ls -la"))
	config.DecisionSource = toolcall.SourceConfig
	calls := []toolcall.Call{
		before(approved("u1", web, sh("git status"))),
		after(approved("u1", web, sh("git status"))),
		after(approved("u1", web, toolcall.Call{ToolName: "mcp__linear__get_issue"})),
		after(approved("u1", web, toolcall.Call{ToolName: "Read", FilePath: "/tmp/x"})),
		after(approved("u1", ops, toolcall.Call{})), // no tool name: not a new tool, not a prompt
		after(config),
	}
	p := params()
	p.LastExportAt = lastExport
	p.Existing = rules.Layers{}.
		Add(companyRule(t, rules.Allow, "Bash(ls *)")).
		Add(companyRule(t, rules.Allow, "Bash(docker ps *)")).
		Add(companyRule(t, rules.Deny, "Bash(sudo *)"))
	set, err := Learn(seq(calls), p)
	if err != nil {
		t.Fatal(err)
	}
	want := Drift{
		NewTools:        []string{"Read", "mcp__linear__get_issue"},
		PromptsByTool:   map[string]int{"Bash": 1, "Read": 1, "mcp__linear__get_issue": 1},
		StaleRules:      []rules.ScopedRule{companyRule(t, rules.Allow, "Bash(docker ps *)")},
		UnresolvedCalls: 1,
	}
	if diff := cmp.Diff(want, set.Drift); diff != "" {
		t.Errorf("drift mismatch (-want +got):\n%s", diff)
	}
}

func TestLearnDriftWithoutExport(t *testing.T) {
	calls := []toolcall.Call{approved("u1", web, sh("git status")), approved("u2", web, toolcall.Call{ToolName: "Read", FilePath: "/x/web/a.md", RepoPath: "a.md"})}
	set, err := Learn(seq(calls), params())
	if err != nil {
		t.Fatal(err)
	}
	want := Drift{NewTools: []string{"Bash", "Read"}, PromptsByTool: map[string]int{"Bash": 1, "Read": 1}}
	if diff := cmp.Diff(want, set.Drift); diff != "" {
		t.Errorf("drift mismatch (-want +got):\n%s", diff)
	}
}

func TestApply(t *testing.T) {
	existing := rules.Layers{}.Add(companyRule(t, rules.Deny, "Bash(sudo *)"))
	set := SuggestionSet{Suggestions: []Suggestion{
		{Rule: companyRule(t, rules.Allow, "Bash(npm run test *)")},
		{Rule: repoRule(t, web, rules.Ask, "Bash(make deploy *)")},
	}}
	got := set.Apply(existing)
	want := existing.Add(set.Suggestions[0].Rule).Add(set.Suggestions[1].Rule)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Apply mismatch (-want +got):\n%s", diff)
	}
	if len(existing.Company.Allow) != 0 {
		t.Error("Apply mutated existing")
	}
}

func TestLearnErrors(t *testing.T) {
	boom := errors.New("boom")
	failing := func(yield func(toolcall.Call, error) bool) { yield(toolcall.Call{}, boom) }
	if _, err := Learn(failing, params()); !errors.Is(err, boom) {
		t.Errorf("iterator error = %v, want boom", err)
	}
	invalid := map[string]func(*Params){
		"min developers":     func(p *Params) { p.MinDevelopers = 0 },
		"min calls":          func(p *Params) { p.MinCalls = 0 },
		"min files for glob": func(p *Params) { p.MinFilesForDirGlob = 1 },
		"company floor":      func(p *Params) { p.CompanyFloorMinRepos = 1 },
	}
	for name, tweak := range invalid {
		p := params()
		tweak(&p)
		if _, err := Learn(seq(nil), p); !errors.Is(err, ErrInvalidParams) {
			t.Errorf("%s: error = %v, want ErrInvalidParams", name, err)
		}
	}
}
