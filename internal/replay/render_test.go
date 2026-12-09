package replay

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var update = flag.Bool("update", false, "update golden files")

func sampleReport() Report {
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	return Report{
		TotalCalls:    6,
		PopupsRemoved: 1,
		OverBroad: []Item{{
			Call: toolcall.Call{
				ToolUseID: "toolu_02", OccurredAt: at, Repo: frontend, ToolName: "Bash",
				Command: "npm test --watch", Decision: toolcall.DecisionReject,
				DecisionSource: toolcall.SourceUserReject,
			},
			Rules: []rules.ScopedRule{repoRule(rules.Allow, "Bash", "npm test *")},
		}},
		NewlyBlocked: []Item{{
			Call: toolcall.Call{
				ToolUseID: "toolu_03", OccurredAt: at.Add(time.Minute), Repo: frontend, ToolName: "Bash",
				Command: "git push origin main", Decision: toolcall.DecisionAccept,
				DecisionSource: toolcall.SourceUserPermanent,
			},
			Rules: []rules.ScopedRule{repoRule(rules.Deny, "Bash", "git push *")},
		}},
		Stale:        []rules.ScopedRule{repoRule(rules.Allow, "Bash", "make lint *")},
		Unverifiable: []rules.ScopedRule{repoRule(rules.Allow, "Read", "./docs/**")},
	}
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
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch (run with -update after review)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestRenderText(t *testing.T) {
	checkGolden(t, "report_failed.txt.golden", RenderText(sampleReport()))
	checkGolden(t, "report_passed.txt.golden", RenderText(Report{TotalCalls: 3, PopupsRemoved: 2}))
}

func TestRenderJSON(t *testing.T) {
	got, err := RenderJSON(sampleReport())
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "report_failed.json.golden", got)

	empty, err := RenderJSON(Report{})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(empty, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"over_broad", "newly_blocked", "stale", "unverifiable"} {
		if list, ok := decoded[key].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %#v, want empty list", key, decoded[key])
		}
	}
	if decoded["passed"] != true {
		t.Errorf("passed = %v, want true", decoded["passed"])
	}
}

func TestRenderTextCapsLongLists(t *testing.T) {
	var rep Report
	for range maxListed + 5 {
		rep.NewlyBlocked = append(rep.NewlyBlocked, Item{Call: toolcall.Call{ToolName: "Bash", Command: "x"}})
	}
	if !bytes.Contains(RenderText(rep), []byte("  ... and 5 more\n")) {
		t.Errorf("text report does not cap the newly blocked list:\n%s", RenderText(rep))
	}
}

// Call and rule text comes from telemetry and repo-committed settings, so a hostile value must
// not move the cursor, clear the screen, forge a report line or reorder text with bidi runes.
func TestRenderTextEscapesControlAndBidiRunes(t *testing.T) {
	rep := Report{OverBroad: []Item{{
		Call:  toolcall.Call{ToolName: "Bash", Command: "a\x1b[2J\n fake", Repo: frontend},
		Rules: []rules.ScopedRule{repoRule(rules.Allow, "Bash", "a\u202e b *")},
	}}}
	got := RenderText(rep)

	if bytes.ContainsRune(got, 0x1b) || bytes.ContainsRune(got, 0x202e) {
		t.Errorf("text report contains a raw ESC or bidi rune:\n%q", got)
	}
	wantLine := []byte("  - Bash: a\\u001b[2J\\u000a fake (github.com/acme/frontend)\n")
	if !bytes.Contains(got, wantLine) {
		t.Errorf("command not escaped onto one line; want line %q in:\n%q", wantLine, got)
	}
	wantRule := []byte("      by repo github.com/acme/frontend allow Bash(a\\u202e b *)\n")
	if !bytes.Contains(got, wantRule) {
		t.Errorf("rule not escaped; want line %q in:\n%q", wantRule, got)
	}
}
