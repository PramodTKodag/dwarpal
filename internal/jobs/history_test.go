package jobs

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// layers builds a rules.Layers holding rs.
func layers(rs ...rules.ScopedRule) rules.Layers {
	var l rules.Layers
	for _, r := range rs {
		l = l.Add(r)
	}
	return l
}

// saveExport records an export of exported for setID at the given time.
func saveExport(t *testing.T, st *store.Store, setID int64, at time.Time, exported ...rules.ScopedRule) {
	t.Helper()
	rec := store.ExportRecord{SetID: setID, CreatedAt: at, Exported: layers(exported...), ContentSHA: strings.Repeat("ab", 32)}
	if err := st.SaveExport(t.Context(), rec); err != nil {
		t.Fatalf("SaveExport: %v", err)
	}
}

func TestExportHistoryNeverExported(t *testing.T) {
	st, _ := jobFixture(t)
	removed, lastAt, err := exportHistory(t.Context(), st, layers(repoAllow(frontendRepo, "npm test *")))
	if err != nil || removed != nil || !lastAt.IsZero() {
		t.Fatalf("exportHistory = %v, %v, %v; want nil, zero, nil", removed, lastAt, err)
	}
}

// Export #1 wrote A and B to the frontend repo and the human merged them. Export #2 wrote D to
// the same repo and is not merged yet. D must not count as removed: adoption is judged per
// export, so #1 being merged says nothing about #2. Once the human deletes B, B is removed.
func TestExportHistoryJudgesAdoptionPerExport(t *testing.T) {
	st, _ := jobFixture(t)
	a, b := repoAllow(frontendRepo, "npm test *"), repoAllow(frontendRepo, "npm run lint *")
	d := repoAllow(frontendRepo, "npm run build *")
	saveExport(t, st, 1, jobNow, a, b)
	saveExport(t, st, 2, jobNow.Add(time.Hour), d)

	removed, lastAt, err := exportHistory(t.Context(), st, layers(a, b))
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 {
		t.Errorf("removed = %v; an export that is not merged yet is not a human removal", removed)
	}
	if !lastAt.Equal(jobNow.Add(time.Hour)) {
		t.Errorf("lastAt = %v, want %v", lastAt, jobNow.Add(time.Hour))
	}

	removed, _, err = exportHistory(t.Context(), st, layers(a))
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]rules.ScopedRule{b}, removed); diff != "" {
		t.Errorf("removed (-want +got):\n%s", diff)
	}
}

// Rule R is exported in #1 and deleted by the human. Export #2 omits it, so Exported(#2) lacks
// R, and #3 omits it again. R stays removed because #1 is still evaluated.
func TestExportHistoryRemembersRemovalAcrossExports(t *testing.T) {
	st, _ := jobFixture(t)
	r, s := repoAllow(frontendRepo, "npm run lint *"), repoAllow(frontendRepo, "npm test *")
	tRule := repoAllow(frontendRepo, "npm ci *")
	saveExport(t, st, 1, jobNow, r, s)
	saveExport(t, st, 2, jobNow.Add(time.Hour), tRule)
	saveExport(t, st, 3, jobNow.Add(2*time.Hour))
	existing := layers(s, tRule)

	removed, lastAt, err := exportHistory(t.Context(), st, existing)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]rules.ScopedRule{r}, removed); diff != "" {
		t.Errorf("removed (-want +got):\n%s", diff)
	}
	if !lastAt.Equal(jobNow.Add(2 * time.Hour)) {
		t.Errorf("lastAt = %v, want the newest export", lastAt)
	}

	set := learnSet(suggestion("r", r), suggestion("s", s), suggestion("t", tRule))
	p, err := planExport(set, existing, map[string]string{frontendRepo: "/repos/frontend"}, removed, nil, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(p.write.Rules(), r) || slices.Contains(p.exported.Rules(), r) {
		t.Errorf("export #4 would re-add %v: write %v, exported %v", r, p.write.Rules(), p.exported.Rules())
	}
	if !hasWarning(p.warnings, "`Bash(npm run lint *)` was not exported: a human removed the same rule") {
		t.Errorf("no human-removed warning in %q", p.warnings)
	}
}

// The same removal found through two exports is reported once, and results are in
// rules.CompareScoped order whatever the save order.
func TestExportHistoryDedupsAndSorts(t *testing.T) {
	st, _ := jobFixture(t)
	cKept, cGone := companyAllow("git status *"), companyAllow("git diff *")
	rKept, rGone := repoAllow(frontendRepo, "npm test *"), repoAllow(frontendRepo, "npm run lint *")
	// Saved newest first: lastAt is the newest created_at, not the last row.
	saveExport(t, st, 1, jobNow.Add(time.Hour), rGone, rKept, cGone, cKept)
	saveExport(t, st, 2, jobNow, rGone, rKept)

	removed, lastAt, err := exportHistory(t.Context(), st, layers(cKept, rKept))
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]rules.ScopedRule{cGone, rGone}, removed); diff != "" {
		t.Errorf("removed (-want +got):\n%s", diff)
	}
	if !lastAt.Equal(jobNow.Add(time.Hour)) {
		t.Errorf("lastAt = %v, want %v", lastAt, jobNow.Add(time.Hour))
	}
}
