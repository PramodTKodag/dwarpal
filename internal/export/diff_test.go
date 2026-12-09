package export

import "testing"

func TestUnifiedDiff(t *testing.T) {
	tests := []struct {
		name     string
		old, new []byte
		want     string
	}{
		{
			name: "changed file",
			old:  []byte("{\n  \"a\": 1\n}\n"),
			new:  []byte("{\n  \"a\": 2\n}\n"),
			want: "--- a/x.json\n+++ b/x.json\n@@ -1,3 +1,3 @@\n {\n-  \"a\": 1\n+  \"a\": 2\n }\n",
		},
		{
			name: "new file",
			new:  []byte("{}\n"),
			want: "--- /dev/null\n+++ b/x.json\n@@ -0,0 +1 @@\n+{}\n",
		},
		{
			name: "existing empty file is not a new file",
			old:  []byte{},
			new:  []byte("{}\n"),
			want: "--- a/x.json\n+++ b/x.json\n@@ -0,0 +1 @@\n+{}\n",
		},
		{
			name: "emptied file",
			old:  []byte("{}\n"),
			new:  nil,
			want: "--- a/x.json\n+++ b/x.json\n@@ -1 +0,0 @@\n-{}\n",
		},
		{
			name: "missing trailing newline is marked",
			old:  []byte("{}"),
			new:  []byte("{}\n"),
			want: "--- a/x.json\n+++ b/x.json\n@@ -1 +1 @@\n-{}\n\\ No newline at end of file\n+{}\n",
		},
		{
			name: "unchanged",
			old:  []byte("{}\n"),
			new:  []byte("{}\n"),
			want: "",
		},
		{
			name: "both empty",
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := UnifiedDiff("x.json", tt.old, tt.new); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUnifiedDiffIsDeterministic(t *testing.T) {
	old := []byte("{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3\n}\n")
	new := []byte("{\n  \"a\": 1,\n  \"c\": 4,\n  \"d\": 5\n}\n")
	first := UnifiedDiff("x.json", old, new)
	for range 20 {
		if got := UnifiedDiff("x.json", old, new); got != first {
			t.Fatalf("UnifiedDiff is not deterministic:\n%q\n%q", first, got)
		}
	}
}
