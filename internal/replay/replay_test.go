package replay

import (
	"errors"
	"iter"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const frontend = "github.com/acme/frontend"

func repoRule(b rules.Behavior, tool, spec string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: frontend},
		Behavior: b,
		Rule:     rules.Rule{Tool: tool, Specifier: spec},
	}
}

func companyRule(b rules.Behavior, tool, spec string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeCompany},
		Behavior: b,
		Rule:     rules.Rule{Tool: tool, Specifier: spec},
	}
}

func layersOf(rs ...rules.ScopedRule) rules.Layers {
	var l rules.Layers
	for _, r := range rs {
		l = l.Add(r)
	}
	return l
}

func callsOf(calls ...toolcall.Call) iter.Seq2[toolcall.Call, error] {
	return func(yield func(toolcall.Call, error) bool) {
		for _, c := range calls {
			if !yield(c, nil) {
				return
			}
		}
	}
}

func bashCall(id, command string, d toolcall.Decision, src toolcall.DecisionSource) toolcall.Call {
	return toolcall.Call{
		ToolUseID:      id,
		OccurredAt:     time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		UserKey:        "u1",
		Repo:           frontend,
		ToolName:       "Bash",
		Command:        command,
		Decision:       d,
		DecisionSource: src,
	}
}

func TestRun(t *testing.T) {
	current := layersOf(
		companyRule(rules.Deny, "Bash", "curl *"),
		repoRule(rules.Allow, "Bash", "make build *"),
		repoRule(rules.Allow, "Bash", "make lint *"),
		repoRule(rules.Allow, "Read", "./docs/**"),
	)
	proposed := current.
		Add(repoRule(rules.Allow, "Bash", "npm test *")).
		Add(repoRule(rules.Deny, "Bash", "git push *"))

	popup := bashCall("toolu_01", "npm test --ci", toolcall.DecisionAccept, toolcall.SourceUserTemporary)
	rejected := bashCall("toolu_02", "npm test --watch", toolcall.DecisionReject, toolcall.SourceUserReject)
	pushed := bashCall("toolu_03", "git push origin main", toolcall.DecisionAccept, toolcall.SourceUserPermanent)
	built := bashCall("toolu_04", "make build -j4", toolcall.DecisionAccept, toolcall.SourceConfig)
	listed := bashCall("toolu_05", "ls -la", toolcall.DecisionAccept, toolcall.SourceUserTemporary)
	read := toolcall.Call{
		ToolUseID:      "toolu_06",
		OccurredAt:     time.Date(2026, 12, 1, 9, 5, 0, 0, time.UTC),
		UserKey:        "u1",
		Repo:           frontend,
		ToolName:       "Read",
		FilePath:       "/Users/dev/src/frontend/docs/guide.md",
		RepoPath:       "docs/guide.md",
		Decision:       toolcall.DecisionAccept,
		DecisionSource: toolcall.SourceUserTemporary,
	}

	got, err := Run(callsOf(popup, rejected, pushed, built, listed, read), current, proposed)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := Report{
		TotalCalls:    6,
		PopupsRemoved: 1,
		OverBroad: []Item{{
			Call:  rejected,
			Rules: []rules.ScopedRule{repoRule(rules.Allow, "Bash", "npm test *")},
		}},
		NewlyBlocked: []Item{{
			Call:  pushed,
			Rules: []rules.ScopedRule{repoRule(rules.Deny, "Bash", "git push *")},
		}},
		Stale:        []rules.ScopedRule{repoRule(rules.Allow, "Bash", "make lint *")},
		Unverifiable: []rules.ScopedRule{repoRule(rules.Allow, "Read", "./docs/**")},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("Run report (-want +got):\n%s", diff)
	}
	if got.Passed() {
		t.Error("Passed() = true with an over-broad rule")
	}
}

// Over-broad means a proposed rule newly allows a call a human rejected. A rule already in
// the current layers is not new risk from the proposal, so it is neither counted nor attached.
func TestRunOverBroadCountsOnlyNewRules(t *testing.T) {
	human := repoRule(rules.Allow, "Bash", "npm *")
	added := repoRule(rules.Allow, "Bash", "npm test *")
	rejected := bashCall("toolu_09", "npm test --watch", toolcall.DecisionReject, toolcall.SourceUserReject)

	tests := []struct {
		name         string
		current      rules.Layers
		proposed     rules.Layers
		wantOver []Item
	}{
		{
			name:     "allowed only by an existing human rule",
			current:  layersOf(human),
			proposed: layersOf(human),
		},
		{
			name:         "allowed by a human rule and a new rule",
			current:      layersOf(human),
			proposed:     layersOf(human, added),
			wantOver: []Item{{Call: rejected, Rules: []rules.ScopedRule{added}}},
		},
		{
			name:         "allowed only by a new rule",
			current:      layersOf(),
			proposed:     layersOf(added),
			wantOver: []Item{{Call: rejected, Rules: []rules.ScopedRule{added}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Run(callsOf(rejected), tt.current, tt.proposed)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if diff := cmp.Diff(tt.wantOver, got.OverBroad, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("OverBroad (-want +got):\n%s", diff)
			}
			if wantPassed := len(tt.wantOver) == 0; got.Passed() != wantPassed {
				t.Errorf("Passed() = %v, want %v", got.Passed(), wantPassed)
			}
		})
	}
}

// A proposed allow rule the matcher cannot evaluate may still allow the call on a laptop, so a
// human-rejected call it could cover fails the gate instead of passing silently.
func TestRunUnverifiableAllowOnRejectedCallIsOverBroad(t *testing.T) {
	current := layersOf(repoRule(rules.Allow, "Bash", "make build *"))
	unresolved := companyRule(rules.Allow, "Read", "/src/**")
	proposed := current.Add(unresolved)

	rejected := toolcall.Call{
		ToolUseID:      "toolu_07",
		OccurredAt:     time.Date(2026, 12, 1, 9, 10, 0, 0, time.UTC),
		UserKey:        "u1",
		Repo:           frontend,
		ToolName:       "Read",
		FilePath:       "/Users/dev/src/frontend/src/secrets.ts",
		RepoPath:       "src/secrets.ts",
		Decision:       toolcall.DecisionReject,
		DecisionSource: toolcall.SourceUserReject,
	}

	got, err := Run(callsOf(rejected), current, proposed)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := Report{
		TotalCalls:   1,
		OverBroad:    []Item{{Call: rejected, Rules: []rules.ScopedRule{unresolved}}},
		Stale:        []rules.ScopedRule{repoRule(rules.Allow, "Bash", "make build *")},
		Unverifiable: []rules.ScopedRule{unresolved},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("Run report (-want +got):\n%s", diff)
	}
	if got.Passed() {
		t.Error("Passed() = true with an unverifiable allow covering a rejected call")
	}
}

// An unverifiable allow rule that already exists is not new risk from the proposal: it is
// reported as unverifiable, not over-broad.
func TestRunUnverifiableExistingAllowIsNotOverBroad(t *testing.T) {
	existing := companyRule(rules.Allow, "Read", "/src/**")
	current := layersOf(existing)

	rejected := toolcall.Call{
		ToolUseID:      "toolu_08",
		Repo:           frontend,
		ToolName:       "Read",
		FilePath:       "/Users/dev/src/frontend/src/secrets.ts",
		RepoPath:       "src/secrets.ts",
		Decision:       toolcall.DecisionReject,
		DecisionSource: toolcall.SourceUserReject,
	}

	got, err := Run(callsOf(rejected), current, current)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := Report{TotalCalls: 1, Unverifiable: []rules.ScopedRule{existing}}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("Run report (-want +got):\n%s", diff)
	}
}

func TestRunNoCalls(t *testing.T) {
	current := layersOf(repoRule(rules.Allow, "Bash", "make build *"))
	got, err := Run(callsOf(), current, current)
	if err != nil {
		t.Fatal(err)
	}
	want := Report{Stale: []rules.ScopedRule{repoRule(rules.Allow, "Bash", "make build *")}}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
	if !got.Passed() {
		t.Error("Passed() = false with no over-broad rules")
	}
}

func TestRunStopsOnIteratorError(t *testing.T) {
	boom := errors.New("disk on fire")
	calls := func(yield func(toolcall.Call, error) bool) {
		if !yield(bashCall("toolu_01", "ls", toolcall.DecisionAccept, toolcall.SourceConfig), nil) {
			return
		}
		yield(toolcall.Call{}, boom)
	}
	if _, err := Run(calls, rules.Layers{}, rules.Layers{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapped %v", err, boom)
	}
}

func TestPassed(t *testing.T) {
	tests := []struct {
		name string
		r    Report
		want bool
	}{
		{"empty", Report{}, true},
		{"newly blocked only", Report{NewlyBlocked: []Item{{}}}, true},
		{"over-broad", Report{OverBroad: []Item{{}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.Passed(); got != tt.want {
				t.Errorf("Passed() = %v, want %v", got, tt.want)
			}
		})
	}
}
