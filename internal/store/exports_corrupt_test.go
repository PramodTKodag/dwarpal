package store

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestExportHistoryCorruptRow checks that a damaged exports row fails the read with an error
// that names the column but never echoes the stored value, which may hold rule text.
func TestExportHistoryCorruptRow(t *testing.T) {
	const secret = "Bash(curl https://secret.example/token *)"
	tests := []struct {
		name      string
		createdAt string
		exported  string
		wantErr   string
	}{
		{"bad created_at", secret, `{}`, "export history: created_at:"},
		{"bad rules", "2026-12-08T12:00:00Z", `{"Company": "` + secret, "export history: decode rules:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			st, err := Open(ctx, filepath.Join(t.TempDir(), "data"))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			if _, err := st.state.ExecContext(ctx,
				`INSERT INTO exports (set_id, created_at, exported, content_sha) VALUES (1, ?, ?, ?)`,
				tt.createdAt, tt.exported, strings.Repeat("ab", 32)); err != nil {
				t.Fatal(err)
			}
			_, err = st.ExportHistory(ctx)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error echoes the stored value: %v", err)
			}
		})
	}
}
