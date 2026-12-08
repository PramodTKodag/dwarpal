package learn

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var update = flag.Bool("update", false, "update golden files")

// loadTrace reads a shared fixture trace: one JSON-encoded toolcall.Call per line.
func loadTrace(t *testing.T, name string) []toolcall.Call {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "traces", name))
	if err != nil {
		t.Fatal(err)
	}
	var calls []toolcall.Call
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var c toolcall.Call
		if err := json.Unmarshal(line, &c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		calls = append(calls, c)
	}
	return calls
}

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Errorf("%s mismatch (-want +got):\n%s", name, diff)
	}
}

// goldenParams are the thresholds and existing settings behind the basic goldens. The
// existing company and repo deny rules both block the learned Edit glob, so the goldens
// pin both fixed conflict reasons.
func goldenParams() Params {
	return Params{
		Now:                  time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		MinDevelopers:        2,
		MinCalls:             3,
		MinFilesForDirGlob:   3,
		CompanyFloorMinRepos: 2,
		Deny:                 denylist.Builtin(),
		Existing: rules.Layers{
			Company: rules.Set{
				Allow: []rules.Rule{
					{Tool: "Bash", Specifier: "ls *"},
					{Tool: "Bash", Specifier: "docker ps *"},
				},
				Deny: []rules.Rule{{Tool: "Edit", Specifier: "src/lib/**"}},
			},
			Repos: map[string]rules.Set{
				"github.com/acme/web": {Deny: []rules.Rule{{Tool: "Edit", Specifier: "src/views/**"}}},
			},
		},
	}
}

func TestLearnGolden(t *testing.T) {
	p := goldenParams()
	set, err := Learn(seq(loadTrace(t, "basic.jsonl")), p)
	if err != nil {
		t.Fatal(err)
	}
	js, err := json.MarshalIndent(set, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "basic.json.golden", append(js, '\n'))
	checkGolden(t, "basic.txt.golden", RenderText(set))

	again, err := Learn(seq(loadTrace(t, "basic.jsonl")), p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(RenderText(set), RenderText(again)) {
		t.Error("Learn is not deterministic across runs")
	}
}

// TestLearnGoldenCoversEveryConflictReason keeps a regenerated golden from silently
// losing a conflict source: the deny list, an existing company deny, an existing repo deny.
func TestLearnGoldenCoversEveryConflictReason(t *testing.T) {
	set, err := Learn(seq(loadTrace(t, "basic.jsonl")), goldenParams())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range set.Conflicts {
		got = append(got, c.Reason)
	}
	for _, want := range []string{reasonExistingCompanyDeny, reasonExistingRepoDeny} {
		if !slices.Contains(got, want) {
			t.Errorf("conflict reasons %q lack %q", got, want)
		}
	}
	if len(got) < 3 {
		t.Errorf("got %d conflicts, want the builtin .env conflict as well as both existing-deny conflicts", len(got))
	}
}
