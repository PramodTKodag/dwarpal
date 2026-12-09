package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

func TestReplayRecordsPassAgainstLatestSet(t *testing.T) {
	ctx := t.Context()
	st, cfg := jobFixture(t)
	setID := saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	upsert(t, st,
		approvedBash("toolu_1", "u1", frontendRepo, "npm test --ci"),
		approvedBash("toolu_2", "u2", frontendRepo, "npm test --ci"),
	)

	rep, err := Replay(ctx, st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if rep.TotalCalls != 2 || rep.PopupsRemoved != 2 || !rep.Passed() {
		t.Errorf("report = %+v, want 2 calls, 2 pop-ups removed, passed", rep)
	}
	passed, err := st.LatestReplay(ctx, setID)
	if err != nil || !passed {
		t.Errorf("LatestReplay = %v, %v; want true, nil", passed, err)
	}
}

func TestReplayRecordsFailure(t *testing.T) {
	ctx := t.Context()
	st, cfg := jobFixture(t)
	setID := saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	upsert(t, st, rejectedBash("toolu_1", "u1", frontendRepo, "npm test --watch"))

	rep, err := Replay(ctx, st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if rep.Passed() || len(rep.OverBroad) != 1 {
		t.Errorf("report = %+v, want one over-broad item", rep)
	}
	passed, err := st.LatestReplay(ctx, setID)
	if err != nil || passed {
		t.Errorf("LatestReplay = %v, %v; want false, nil", passed, err)
	}
}

func TestReplayUsesLatestSet(t *testing.T) {
	ctx := t.Context()
	st, cfg := jobFixture(t)
	oldID := saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	newID := saveSet(t, st, suggestion("c1", companyAllow("make build")))
	upsert(t, st,
		rejectedBash("toolu_1", "u1", frontendRepo, "npm test --watch"),
		approvedBash("toolu_2", "u2", backendRepo, "make build"),
	)

	rep, err := Replay(ctx, st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if rep.PopupsRemoved != 1 || !rep.Passed() {
		t.Errorf("report = %+v, want the newest set only: 1 pop-up removed, passed", rep)
	}
	if passed, err := st.LatestReplay(ctx, newID); err != nil || !passed {
		t.Errorf("LatestReplay(new) = %v, %v; want true, nil", passed, err)
	}
	if _, err := st.LatestReplay(ctx, oldID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("LatestReplay(old) err = %v, want ErrNotFound", err)
	}
}

func TestReplayIgnoresCallsOutsideWindow(t *testing.T) {
	st, cfg := jobFixture(t)
	saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	old := rejectedBash("toolu_old", "u1", frontendRepo, "npm test --watch")
	old.OccurredAt = jobNow.AddDate(0, 0, -31)
	upsert(t, st, old)

	rep, err := Replay(t.Context(), st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatal(err)
	}
	if rep.TotalCalls != 0 || !rep.Passed() {
		t.Errorf("report = %+v, want the 31-day-old call outside a 30-day window", rep)
	}
}

func TestReplayComparesAgainstExistingRepoRules(t *testing.T) {
	st, cfg := jobFixture(t)
	reposDir := t.TempDir()
	dir := checkout(t, reposDir, "frontend", "https://github.com/acme/frontend.git")
	writeFile(t, filepath.Join(dir, ".claude", "settings.json"), `{"permissions":{"allow":["Bash(npm test *)"]}}`)
	saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	upsert(t, st, approvedBash("toolu_1", "u1", frontendRepo, "npm test --ci"))

	rep, err := Replay(t.Context(), st, cfg, Options{Now: jobNow, ReposDir: reposDir})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if rep.PopupsRemoved != 0 || len(rep.Stale) != 0 {
		t.Errorf("report = %+v, want no pop-up removed: the repo rule already allows the call", rep)
	}
}

// The proposed layers carry the effective deny list (built-in and configured), because
// export ships it in the company file.
func TestReplayCountsEffectiveDenyEntriesAsNewlyBlocked(t *testing.T) {
	st, cfg := jobFixture(t)
	extra := filepath.Join(t.TempDir(), "deny-extra.yaml")
	if err := os.WriteFile(extra, []byte("- rule: \"Bash(make deploy *)\"\n  reason: Fixture extra entry.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.DenyList = config.DenyList{ExtraFile: extra}
	saveSet(t, st)
	upsert(t, st,
		approvedBash("toolu_1", "u1", frontendRepo, "sudo ls"),
		approvedBash("toolu_2", "u2", frontendRepo, "make deploy prod"),
		approvedBash("toolu_3", "u2", frontendRepo, "npm test --ci"),
	)

	rep, err := Replay(t.Context(), st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if got := blockedCommands(rep); len(got) != 2 || got[0] != "sudo ls" || got[1] != "make deploy prod" {
		t.Errorf("newly blocked = %q, want the built-in and the extra deny entry", got)
	}
	if !rep.Passed() {
		t.Errorf("report = %+v, want passed: deny entries never make a replay over-broad", rep)
	}
}

func TestReplayDoesNotCountDisabledBuiltinDeny(t *testing.T) {
	st, cfg := jobFixture(t)
	cfg.DenyList = config.DenyList{Disable: []config.DisabledBuiltin{{Rule: "Bash(sudo *)", Reason: "Fixture: sudo is allowed."}}}
	saveSet(t, st)
	upsert(t, st, approvedBash("toolu_1", "u1", frontendRepo, "sudo ls"))

	rep, err := Replay(t.Context(), st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if got := blockedCommands(rep); len(got) != 0 {
		t.Errorf("newly blocked = %q, want none for a disabled built-in entry", got)
	}
}

func TestReplayDenyListErrorRecordsNothing(t *testing.T) {
	ctx := t.Context()
	st, cfg := jobFixture(t)
	cfg.DenyList = config.DenyList{ExtraFile: filepath.Join(t.TempDir(), "absent.yaml")}
	setID := saveSet(t, st)

	if _, err := Replay(ctx, st, cfg, Options{Now: jobNow}); err == nil {
		t.Fatal("Replay accepted a missing deny list extra file")
	}
	if _, err := st.LatestReplay(ctx, setID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a failed run recorded a replay: err = %v", err)
	}
}

func TestReplayWithoutSuggestionSet(t *testing.T) {
	st, cfg := jobFixture(t)
	if _, err := Replay(t.Context(), st, cfg, Options{Now: jobNow}); !errors.Is(err, ErrNoSuggestionSet) {
		t.Fatalf("err = %v, want ErrNoSuggestionSet", err)
	}
}

func TestReplayRequiresNow(t *testing.T) {
	st, cfg := jobFixture(t)
	saveSet(t, st)
	if _, err := Replay(t.Context(), st, cfg, Options{}); err == nil {
		t.Fatal("Replay accepted a zero Now")
	}
}

func TestReplayHoldsJobLock(t *testing.T) {
	st, cfg := jobFixture(t)
	saveSet(t, st)
	held := flock.New(filepath.Join(cfg.DataDir, "jobs.lock"))
	if ok, err := held.TryLock(); !ok || err != nil {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	defer func() { _ = held.Unlock() }()
	if _, err := Replay(t.Context(), st, cfg, Options{Now: jobNow}); !errors.Is(err, ErrLocked) {
		t.Fatalf("Replay while locked: err = %v, want ErrLocked", err)
	}
}

func blockedCommands(rep replay.Report) []string {
	var out []string
	for _, it := range rep.NewlyBlocked {
		out = append(out, it.Call.Command)
	}
	return out
}
