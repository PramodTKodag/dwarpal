package jobs

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const (
	frontendRepo = "github.com/acme/frontend"
	backendRepo  = "github.com/acme/backend"
)

// jobNow is the fixed "now" for replay and export tests.
var jobNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// jobFixture opens a store in a fresh data dir and returns a config pointing at it.
func jobFixture(t *testing.T) (*store.Store, config.Config) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := store.Open(t.Context(), dataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	cfg := config.Config{
		PublicURL: "https://dwarpal.example.test",
		DataDir:   dataDir,
		Learn:     config.Learn{WindowDays: 30, MinDevelopers: 2, MinCalls: 4, MinFilesForDirGlob: 5, CompanyFloorMinRepos: 3},
	}
	return st, cfg
}

func repoAllow(repo, spec string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: repo},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: spec},
	}
}

func companyAllow(spec string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeCompany},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: spec},
	}
}

func suggestion(id string, r rules.ScopedRule) learn.Suggestion {
	return learn.Suggestion{ID: id, Rule: r, Evidence: learn.Evidence{Calls: 12, Developers: 3, Repos: 1, PopupsRemoved: 12}}
}

// saveSet stores a suggestion set created at jobNow and returns its ID.
func saveSet(t *testing.T, st *store.Store, suggestions ...learn.Suggestion) int64 {
	t.Helper()
	id, err := st.SaveSuggestionSet(t.Context(), learn.SuggestionSet{CreatedAt: jobNow, Suggestions: suggestions})
	if err != nil {
		t.Fatalf("SaveSuggestionSet: %v", err)
	}
	return id
}

func bashCallAt(id, user, repo, command string, d toolcall.Decision, src toolcall.DecisionSource) toolcall.Call {
	return toolcall.Call{
		ToolUseID:      id,
		OccurredAt:     jobNow.Add(-time.Hour),
		UserKey:        user,
		SessionID:      "s-" + user,
		Repo:           repo,
		ToolName:       "Bash",
		Command:        command,
		Decision:       d,
		DecisionSource: src,
	}
}

func approvedBash(id, user, repo, command string) toolcall.Call {
	return bashCallAt(id, user, repo, command, toolcall.DecisionAccept, toolcall.SourceUserTemporary)
}

func rejectedBash(id, user, repo, command string) toolcall.Call {
	return bashCallAt(id, user, repo, command, toolcall.DecisionReject, toolcall.SourceUserReject)
}

func upsert(t *testing.T, st *store.Store, calls ...toolcall.Call) {
	t.Helper()
	if err := st.UpsertCalls(t.Context(), calls); err != nil {
		t.Fatalf("UpsertCalls: %v", err)
	}
}
