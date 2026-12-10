//go:build unix

package jobs

import (
	"errors"
	"path/filepath"
	"testing"
)

// S03: opening a FIFO for reading blocks until a writer appears. A FIFO given as the company
// file or the token file must be refused at once, with no output.
func TestExportRefusesFIFOInputs(t *testing.T) {
	tests := map[string]func(t *testing.T, fifo string, opts *ExportOptions){
		"company file":      func(_ *testing.T, fifo string, opts *ExportOptions) { opts.CompanyFile = fifo },
		"ingest token file": func(_ *testing.T, fifo string, opts *ExportOptions) { opts.IngestTokenFile = fifo },
		"symlink to a FIFO as the token file": func(t *testing.T, fifo string, opts *ExportOptions) {
			opts.IngestTokenFile = filepath.Join(t.TempDir(), "token-link")
			symlink(t, fifo, opts.IngestTokenFile)
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			st, cfg, reposDir, out := exportFixture(t)
			passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
			fifo := filepath.Join(t.TempDir(), "fifo")
			mkfifo(t, fifo)
			opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IncludeCompany: true}
			setup(t, fifo, &opts)
			err := errWithin(t, func() error {
				_, err := Export(t.Context(), st, cfg, opts)
				return err
			})
			if !errors.Is(err, errNotRegularFile) {
				t.Fatalf("err = %v, want errNotRegularFile", err)
			}
			requireNoOutput(t, st, out)
		})
	}
	t.Run("readCompanyFile", func(t *testing.T) {
		fifo := filepath.Join(t.TempDir(), "fifo")
		mkfifo(t, fifo)
		err := errWithin(t, func() error { _, err := readCompanyFile(fifo); return err })
		if !errors.Is(err, errNotRegularFile) {
			t.Fatalf("err = %v, want errNotRegularFile", err)
		}
	})
}
