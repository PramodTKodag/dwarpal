package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func collect(t *testing.T, st *Store, since time.Time) []toolcall.Call {
	t.Helper()
	var got []toolcall.Call
	for c, err := range st.CallsSince(context.Background(), since) {
		if err != nil {
			t.Fatalf("CallsSince: %v", err)
		}
		got = append(got, c)
	}
	return got
}

func TestUpsertCallsMergesHalves(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	decision := toolcall.Call{
		ToolUseID:      "toolu_1",
		OccurredAt:     t0,
		UserKey:        "ab12",
		SessionID:      "s1",
		Repo:           "github.com/acme/frontend",
		ToolName:       "Bash",
		Command:        "npm test",
		Decision:       toolcall.DecisionAccept,
		DecisionSource: toolcall.SourceUserTemporary,
		PermissionMode: "default",
	}
	result := toolcall.Call{
		ToolUseID:      "toolu_1",
		OccurredAt:     t0.Add(2 * time.Second),
		ToolName:       "Bash",
		Command:        "npm test",
		Decision:       toolcall.DecisionAccept,
		DecisionSource: toolcall.SourceUserTemporary,
	}
	if err := st.UpsertCalls(ctx, []toolcall.Call{decision}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertCalls(ctx, []toolcall.Call{result}); err != nil {
		t.Fatal(err)
	}
	got := collect(t, st, time.Time{})
	if diff := cmp.Diff([]toolcall.Call{decision}, got); diff != "" {
		t.Fatalf("merged call mismatch (-want +got):\n%s", diff)
	}
}

func TestUpsertCallsResultFirstThenDecision(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	result := toolcall.Call{ToolUseID: "toolu_2", OccurredAt: t0.Add(time.Second), ToolName: "Read",
		FilePath: "/home/riya/src/frontend/src/app.ts", RepoPath: "src/app.ts"}
	decision := toolcall.Call{ToolUseID: "toolu_2", OccurredAt: t0, ToolName: "Read",
		Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceConfig}
	if err := st.UpsertCalls(ctx, []toolcall.Call{result}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertCalls(ctx, []toolcall.Call{decision}); err != nil {
		t.Fatal(err)
	}
	// The result half arrived first, so its time stands (first known time wins).
	want := []toolcall.Call{{ToolUseID: "toolu_2", OccurredAt: t0.Add(time.Second), ToolName: "Read",
		FilePath: "/home/riya/src/frontend/src/app.ts", RepoPath: "src/app.ts",
		Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceConfig}}
	if diff := cmp.Diff(want, collect(t, st, time.Time{})); diff != "" {
		t.Fatalf("merged call mismatch (-want +got):\n%s", diff)
	}
}

func TestCallsSinceOrdersAndFilters(t *testing.T) {
	st, _ := openTestStore(t)
	calls := []toolcall.Call{
		{ToolUseID: "c", OccurredAt: t0.Add(time.Hour), ToolName: "Bash"},
		{ToolUseID: "b", OccurredAt: t0, ToolName: "Bash"},
		{ToolUseID: "a", OccurredAt: t0, ToolName: "Bash"},
		{ToolUseID: "old", OccurredAt: t0.Add(-time.Hour), ToolName: "Bash"},
	}
	if err := st.UpsertCalls(context.Background(), calls); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range collect(t, st, t0) {
		ids = append(ids, c.ToolUseID)
	}
	if diff := cmp.Diff([]string{"a", "b", "c"}, ids); diff != "" {
		t.Fatalf("order mismatch (-want +got):\n%s", diff)
	}
}

func TestCallsSinceStopsEarly(t *testing.T) {
	st, _ := openTestStore(t)
	var calls []toolcall.Call
	for i := range 5 {
		calls = append(calls, toolcall.Call{ToolUseID: fmt.Sprintf("t%d", i), OccurredAt: t0})
	}
	if err := st.UpsertCalls(context.Background(), calls); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, err := range st.CallsSince(context.Background(), t0) {
		if err != nil {
			t.Fatal(err)
		}
		n++
		if n == 2 {
			break
		}
	}
	if n != 2 {
		t.Fatalf("iterated %d, want 2", n)
	}
}

func TestDeleteCallsBefore(t *testing.T) {
	st, _ := openTestStore(t)
	calls := []toolcall.Call{
		{ToolUseID: "old1", OccurredAt: t0.Add(-48 * time.Hour)},
		{ToolUseID: "old2", OccurredAt: t0.Add(-time.Nanosecond)},
		{ToolUseID: "edge", OccurredAt: t0},
		{ToolUseID: "new", OccurredAt: t0.Add(time.Hour)},
	}
	if err := st.UpsertCalls(context.Background(), calls); err != nil {
		t.Fatal(err)
	}
	n, err := st.DeleteCallsBefore(context.Background(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("deleted %d, want 2", n)
	}
	if got := len(collect(t, st, time.Time{})); got != 2 {
		t.Fatalf("remaining %d, want 2", got)
	}
}

func TestUpsertCallsEmptyIsNoop(t *testing.T) {
	st, _ := openTestStore(t)
	if err := st.UpsertCalls(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestUpsertCallsRejectsMissingToolUseID(t *testing.T) {
	st, _ := openTestStore(t)
	batch := []toolcall.Call{
		{ToolUseID: "ok", OccurredAt: t0},
		{OccurredAt: t0, ToolName: "Bash"},
	}
	err := st.UpsertCalls(context.Background(), batch)
	if !errors.Is(err, ErrMissingToolUseID) {
		t.Fatalf("err = %v, want ErrMissingToolUseID", err)
	}
	if got := collect(t, st, time.Time{}); len(got) != 0 {
		t.Fatalf("a rejected batch stored %d calls, want 0", len(got))
	}
}

func TestUpsertCallsRejectsTimeOutOfRange(t *testing.T) {
	st, _ := openTestStore(t)
	for name, at := range map[string]time.Time{
		"year 3000": time.Date(3000, 1, 1, 0, 0, 0, 0, time.UTC),
		"year 1000": time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		t.Run(name, func(t *testing.T) {
			err := st.UpsertCalls(context.Background(), []toolcall.Call{{ToolUseID: "x", OccurredAt: at}})
			if !errors.Is(err, ErrTimeOutOfRange) {
				t.Fatalf("err = %v, want ErrTimeOutOfRange", err)
			}
		})
	}
}

func TestQueryTimesOutOfRangeAreRejected(t *testing.T) {
	st, _ := openTestStore(t)
	far := time.Date(3000, 1, 1, 0, 0, 0, 0, time.UTC)
	var errs []error
	for _, err := range st.CallsSince(context.Background(), far) {
		errs = append(errs, err)
	}
	if len(errs) != 1 || !errors.Is(errs[0], ErrTimeOutOfRange) {
		t.Fatalf("CallsSince errors = %v, want one ErrTimeOutOfRange", errs)
	}
	if _, err := st.DeleteCallsBefore(context.Background(), far); !errors.Is(err, ErrTimeOutOfRange) {
		t.Fatalf("DeleteCallsBefore err = %v, want ErrTimeOutOfRange", err)
	}
}

// The first known time wins: a later half only fills an unknown time, so it can never move a
// stored call (for example a reject) out of the learn window or into retention.
func TestUpsertCallsFirstKnownTimeWins(t *testing.T) {
	tests := []struct {
		name         string
		first, later time.Time
		want         time.Time
	}{
		{"later arrives with earlier time", t0.Add(time.Second), t0, t0.Add(time.Second)},
		{"later arrives with later time", t0, t0.Add(time.Second), t0},
		{"first has unknown time", time.Time{}, t0, t0},
		{"later has unknown time", t0, time.Time{}, t0},
		{"both unknown", time.Time{}, time.Time{}, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, _ := openTestStore(t)
			ctx := context.Background()
			for _, at := range []time.Time{tt.first, tt.later} {
				if err := st.UpsertCalls(ctx, []toolcall.Call{{ToolUseID: "u", OccurredAt: at}}); err != nil {
					t.Fatal(err)
				}
			}
			got := collect(t, st, time.Time{})
			if len(got) != 1 || !got[0].OccurredAt.Equal(tt.want) {
				t.Fatalf("got %+v, want one call at %v", got, tt.want)
			}
		})
	}
}

// upsertEach stores each call in its own UpsertCalls, in order.
func upsertEach(t *testing.T, st *Store, calls ...toolcall.Call) {
	t.Helper()
	for _, c := range calls {
		if err := st.UpsertCalls(context.Background(), []toolcall.Call{c}); err != nil {
			t.Fatal(err)
		}
	}
}

// A later half can never rewrite what an earlier half stored: otherwise one ingest token
// holder could re-attribute a call to another developer or change what was approved.
func TestUpsertCallsFirstWriteWinsOnContent(t *testing.T) {
	first := toolcall.Call{ToolUseID: "u", OccurredAt: t0, UserKey: "k1", SessionID: "s1",
		Repo: "github.com/acme/a", ToolName: "Bash", Command: "ls", FilePath: "/a", RepoPath: "a",
		URLDomain: "example.com", Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceUserTemporary,
		PermissionMode: "default"}
	later := toolcall.Call{ToolUseID: "u", OccurredAt: t0.Add(time.Second), UserKey: "k2", SessionID: "s2",
		Repo: "github.com/evil/b", ToolName: "Read", Command: "rm -rf *", FilePath: "/b", RepoPath: "b",
		URLDomain: "evil.example", Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceUserPermanent,
		PermissionMode: "bypassPermissions"}
	tests := []struct {
		name  string
		batch bool
	}{
		{"separate upserts", false},
		{"one batch", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, _ := openTestStore(t)
			if tt.batch {
				if err := st.UpsertCalls(context.Background(), []toolcall.Call{first, later}); err != nil {
					t.Fatal(err)
				}
			} else {
				upsertEach(t, st, first, later)
			}
			if diff := cmp.Diff([]toolcall.Call{first}, collect(t, st, time.Time{})); diff != "" {
				t.Fatalf("later half overwrote stored content (-want +got):\n%s", diff)
			}
		})
	}
}

// A forged later half with an ancient time must not move a recorded reject out of the
// CallsSince window or into DeleteCallsBefore, or it would erase the zero-reject gate.
func TestUpsertCallsLaterAncientTimeCannotHideReject(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	reject := toolcall.Call{ToolUseID: "u", OccurredAt: t0, UserKey: "k1", ToolName: "Bash", Command: "ls",
		Decision: toolcall.DecisionReject, DecisionSource: toolcall.SourceUserReject}
	forged := toolcall.Call{ToolUseID: "u", OccurredAt: time.Date(1971, 1, 1, 0, 0, 0, 0, time.UTC),
		Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceUserTemporary}
	upsertEach(t, st, reject, forged)
	if diff := cmp.Diff([]toolcall.Call{reject}, collect(t, st, t0)); diff != "" {
		t.Fatalf("reject left the window or changed (-want +got):\n%s", diff)
	}
	if n, err := st.DeleteCallsBefore(ctx, t0); err != nil || n != 0 {
		t.Fatalf("DeleteCallsBefore(t0) deleted %d (err %v), want 0", n, err)
	}
}

func TestUpsertCallsLaterHalfFillsOnlyEmptyFields(t *testing.T) {
	st, _ := openTestStore(t)
	first := toolcall.Call{ToolUseID: "u", OccurredAt: t0, ToolName: "Bash", Command: "ls"}
	later := toolcall.Call{ToolUseID: "u", UserKey: "k1", SessionID: "s1", Repo: "github.com/acme/a",
		ToolName: "Read", Command: "rm -rf *", Decision: toolcall.DecisionAccept,
		DecisionSource: toolcall.SourceUserTemporary, PermissionMode: "default"}
	upsertEach(t, st, first, later)
	want := []toolcall.Call{{ToolUseID: "u", OccurredAt: t0, UserKey: "k1", SessionID: "s1",
		Repo: "github.com/acme/a", ToolName: "Bash", Command: "ls", Decision: toolcall.DecisionAccept,
		DecisionSource: toolcall.SourceUserTemporary, PermissionMode: "default"}}
	if diff := cmp.Diff(want, collect(t, st, time.Time{})); diff != "" {
		t.Fatalf("merge mismatch (-want +got):\n%s", diff)
	}
}

// The store's notion of a human reject source must match toolcall's HumanRejected predicate:
// a later reject wins the source exactly when it is a human reject and the stored one is not.
func TestUpsertCallsHumanRejectSourceMatchesPredicate(t *testing.T) {
	sources := []toolcall.DecisionSource{toolcall.SourceUnknown, toolcall.SourceConfig, toolcall.SourceHook,
		toolcall.SourceUserPermanent, toolcall.SourceUserTemporary, toolcall.SourceUserAbort, toolcall.SourceUserReject}
	for _, src := range sources {
		t.Run(string(src), func(t *testing.T) {
			st, _ := openTestStore(t)
			later := toolcall.Call{ToolUseID: "u", Decision: toolcall.DecisionReject, DecisionSource: src}
			upsertEach(t, st,
				toolcall.Call{ToolUseID: "u", Decision: toolcall.DecisionReject, DecisionSource: toolcall.SourceHook}, later)
			got := collect(t, st, time.Time{})
			if len(got) != 1 || got[0].HumanRejected() != later.HumanRejected() {
				t.Fatalf("got %+v, want HumanRejected() = %v", got, later.HumanRejected())
			}
		})
	}
}

// A reject observed at any time is sticky (ADR 0008: zero human rejects). A later accept never
// erases it, and a later reject replaces an earlier accept, carrying its own source.
func TestUpsertCallsRejectIsSticky(t *testing.T) {
	half := func(d toolcall.Decision, src toolcall.DecisionSource) toolcall.Call {
		return toolcall.Call{ToolUseID: "u", OccurredAt: t0, Decision: d, DecisionSource: src}
	}
	tests := []struct {
		name       string
		halves     []toolcall.Call
		wantDec    toolcall.Decision
		wantSource toolcall.DecisionSource
	}{
		{"reject then accept stays rejected",
			[]toolcall.Call{half(toolcall.DecisionReject, toolcall.SourceUserReject), half(toolcall.DecisionAccept, toolcall.SourceUserPermanent)},
			toolcall.DecisionReject, toolcall.SourceUserReject},
		{"accept then reject becomes rejected",
			[]toolcall.Call{half(toolcall.DecisionAccept, toolcall.SourceUserTemporary), half(toolcall.DecisionReject, toolcall.SourceUserAbort)},
			toolcall.DecisionReject, toolcall.SourceUserAbort},
		{"accept then reject without source drops the accept source",
			[]toolcall.Call{half(toolcall.DecisionAccept, toolcall.SourceUserTemporary), half(toolcall.DecisionReject, toolcall.SourceUnknown)},
			toolcall.DecisionReject, toolcall.SourceUnknown},
		{"accept then reject with hook source",
			[]toolcall.Call{half(toolcall.DecisionAccept, toolcall.SourceUserTemporary), half(toolcall.DecisionReject, toolcall.SourceHook)},
			toolcall.DecisionReject, toolcall.SourceHook},
		{"human reject then non-human reject keeps the human source",
			[]toolcall.Call{half(toolcall.DecisionReject, toolcall.SourceUserReject), half(toolcall.DecisionReject, toolcall.SourceHook)},
			toolcall.DecisionReject, toolcall.SourceUserReject},
		{"non-human reject then human reject takes the human source",
			[]toolcall.Call{half(toolcall.DecisionReject, toolcall.SourceHook), half(toolcall.DecisionReject, toolcall.SourceUserReject)},
			toolcall.DecisionReject, toolcall.SourceUserReject},
		{"config reject then user abort takes the human source",
			[]toolcall.Call{half(toolcall.DecisionReject, toolcall.SourceConfig), half(toolcall.DecisionReject, toolcall.SourceUserAbort)},
			toolcall.DecisionReject, toolcall.SourceUserAbort},
		{"user abort then config reject keeps the human source",
			[]toolcall.Call{half(toolcall.DecisionReject, toolcall.SourceUserAbort), half(toolcall.DecisionReject, toolcall.SourceConfig)},
			toolcall.DecisionReject, toolcall.SourceUserAbort},
		{"human reject then other human reject keeps the first",
			[]toolcall.Call{half(toolcall.DecisionReject, toolcall.SourceUserAbort), half(toolcall.DecisionReject, toolcall.SourceUserReject)},
			toolcall.DecisionReject, toolcall.SourceUserAbort},
		{"reject without source then reject fills the source",
			[]toolcall.Call{half(toolcall.DecisionReject, toolcall.SourceUnknown), half(toolcall.DecisionReject, toolcall.SourceUserReject)},
			toolcall.DecisionReject, toolcall.SourceUserReject},
		{"unknown then reject",
			[]toolcall.Call{half(toolcall.DecisionUnknown, toolcall.SourceUnknown), half(toolcall.DecisionReject, toolcall.SourceUserReject)},
			toolcall.DecisionReject, toolcall.SourceUserReject},
		{"reject then unknown",
			[]toolcall.Call{half(toolcall.DecisionReject, toolcall.SourceUserReject), half(toolcall.DecisionUnknown, toolcall.SourceUnknown)},
			toolcall.DecisionReject, toolcall.SourceUserReject},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, mode := range []string{"separate upserts", "one batch"} {
				st, _ := openTestStore(t)
				if mode == "one batch" {
					if err := st.UpsertCalls(context.Background(), tt.halves); err != nil {
						t.Fatal(err)
					}
				} else {
					upsertEach(t, st, tt.halves...)
				}
				got := collect(t, st, time.Time{})
				if len(got) != 1 || got[0].Decision != tt.wantDec || got[0].DecisionSource != tt.wantSource {
					t.Fatalf("%s: got %+v, want one call with decision %q source %q",
						mode, got, tt.wantDec, tt.wantSource)
				}
			}
		})
	}
}

func TestUpsertCallsMergesDuplicatesInsideOneBatch(t *testing.T) {
	st, _ := openTestStore(t)
	batch := []toolcall.Call{
		{ToolUseID: "u", OccurredAt: t0.Add(time.Second), ToolName: "Bash", Command: "ls"},
		{ToolUseID: "u", OccurredAt: t0, Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceConfig},
	}
	if err := st.UpsertCalls(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	want := []toolcall.Call{{ToolUseID: "u", OccurredAt: t0.Add(time.Second), ToolName: "Bash", Command: "ls",
		Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceConfig}}
	if diff := cmp.Diff(want, collect(t, st, time.Time{})); diff != "" {
		t.Fatalf("merge mismatch (-want +got):\n%s", diff)
	}
}

// SQL must be parameterized: hostile values are stored verbatim and change nothing else.
func TestUpsertCallsStoresHostileValuesVerbatim(t *testing.T) {
	st, _ := openTestStore(t)
	hostile := `x'); DROP TABLE tool_calls; --`
	call := toolcall.Call{ToolUseID: hostile, OccurredAt: t0, Command: hostile, FilePath: "' OR 1=1 --"}
	if err := st.UpsertCalls(context.Background(), []toolcall.Call{call}); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]toolcall.Call{call}, collect(t, st, time.Time{})); diff != "" {
		t.Fatalf("round trip mismatch (-want +got):\n%s", diff)
	}
}

func TestUpsertCallsLargeBatchIsOneTransaction(t *testing.T) {
	st, _ := openTestStore(t)
	const n = 20000
	calls := make([]toolcall.Call, n)
	for i := range calls {
		calls[i] = toolcall.Call{ToolUseID: fmt.Sprintf("t%06d", i), OccurredAt: t0.Add(time.Duration(i)), ToolName: "Bash"}
	}
	if err := st.UpsertCalls(context.Background(), calls); err != nil {
		t.Fatal(err)
	}
	if got := len(collect(t, st, time.Time{})); got != n {
		t.Fatalf("stored %d calls, want %d", got, n)
	}
}

func TestUpsertCallsRollsBackWholeBatchOnError(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	// A trigger makes the database itself fail on one row, after earlier rows were written.
	if _, err := st.events.ExecContext(ctx, `CREATE TRIGGER fail_on_boom BEFORE INSERT ON tool_calls
		WHEN new.tool_use_id = 'boom' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	batch := []toolcall.Call{
		{ToolUseID: "first", OccurredAt: t0},
		{ToolUseID: "boom", OccurredAt: t0},
	}
	if err := st.UpsertCalls(ctx, batch); err == nil {
		t.Fatal("UpsertCalls succeeded, want error")
	}
	if got := collect(t, st, time.Time{}); len(got) != 0 {
		t.Fatalf("failed batch left %d calls, want 0 (rolled back)", len(got))
	}
	// The store must still be writable: no transaction or lock was left open.
	if err := st.UpsertCalls(ctx, []toolcall.Call{{ToolUseID: "after", OccurredAt: t0}}); err != nil {
		t.Fatalf("write after rollback: %v", err)
	}
}

func TestCallsSinceBreakReleasesConnection(t *testing.T) {
	st, _ := openTestStore(t)
	var calls []toolcall.Call
	for i := range 5 {
		calls = append(calls, toolcall.Call{ToolUseID: fmt.Sprintf("t%d", i), OccurredAt: t0})
	}
	if err := st.UpsertCalls(context.Background(), calls); err != nil {
		t.Fatal(err)
	}
	for _, err := range st.CallsSince(context.Background(), t0) {
		if err != nil {
			t.Fatal(err)
		}
		break
	}
	if inUse := st.events.Stats().InUse; inUse != 0 {
		t.Fatalf("%d connections still in use after break, want 0 (leaked cursor)", inUse)
	}
}

func TestCallsSinceAllowsWritesWhileIterating(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertCalls(ctx, []toolcall.Call{{ToolUseID: "a", OccurredAt: t0}, {ToolUseID: "b", OccurredAt: t0}}); err != nil {
		t.Fatal(err)
	}
	for c, err := range st.CallsSince(ctx, t0) {
		if err != nil {
			t.Fatal(err)
		}
		if err := st.UpsertCalls(ctx, []toolcall.Call{{ToolUseID: c.ToolUseID, Decision: toolcall.DecisionAccept}}); err != nil {
			t.Fatalf("write while iterating: %v", err)
		}
	}
}

func TestCallsSinceYieldsOneErrorThenStops(t *testing.T) {
	st, _ := openTestStore(t)
	if err := st.UpsertCalls(context.Background(), []toolcall.Call{{ToolUseID: "a", OccurredAt: t0}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var errs, calls int
	for c, err := range st.CallsSince(ctx, time.Time{}) {
		if err != nil {
			errs++
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			if c != (toolcall.Call{}) {
				t.Fatalf("error pair carried a call: %+v", c)
			}
			continue
		}
		calls++
	}
	if errs != 1 || calls != 0 {
		t.Fatalf("got %d errors and %d calls, want 1 error and 0 calls", errs, calls)
	}
}

func TestCallsSinceZeroIncludesUnknownTimeButSinceExcludesIt(t *testing.T) {
	st, _ := openTestStore(t)
	if err := st.UpsertCalls(context.Background(), []toolcall.Call{{ToolUseID: "unknown"}, {ToolUseID: "known", OccurredAt: t0}}); err != nil {
		t.Fatal(err)
	}
	if got := len(collect(t, st, time.Time{})); got != 2 {
		t.Fatalf("zero since returned %d calls, want 2", got)
	}
	if got := collect(t, st, t0); len(got) != 1 || got[0].ToolUseID != "known" {
		t.Fatalf("non-zero since returned %+v, want only the known-time call", got)
	}
}

func TestDeleteCallsBeforeBoundaries(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertCalls(ctx, []toolcall.Call{{ToolUseID: "unknown"}, {ToolUseID: "known", OccurredAt: t0}}); err != nil {
		t.Fatal(err)
	}
	// A zero cutoff means "no cutoff": nothing is deleted.
	if n, err := st.DeleteCallsBefore(ctx, time.Time{}); err != nil || n != 0 {
		t.Fatalf("zero cutoff deleted %d (err %v), want 0", n, err)
	}
	// Unknown-time calls can never be selected by CallsSince(non-zero), so any real cutoff
	// removes them; otherwise retention could never delete them.
	n, err := st.DeleteCallsBefore(ctx, t0)
	if err != nil || n != 1 {
		t.Fatalf("deleted %d (err %v), want 1 (the unknown-time call)", n, err)
	}
	if got := collect(t, st, time.Time{}); len(got) != 1 || got[0].ToolUseID != "known" {
		t.Fatalf("remaining %+v, want only the known call (the boundary call is kept)", got)
	}
}
