package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const exportLong = `Export writes the reviewed settings files into a new folder on every run:

  <out>/export-<YYYYMMDDTHHMMSSZ>/
    company/managed-settings.json
    repos/<host>/<owner>/<repo>/.claude/settings.json
    diff.patch
    report.md

Earlier exports are kept. Export runs only after ` + "`dwarpal replay`" + ` passed for the latest
suggestion set; otherwise it exits 2. It also exits 2 when a fresh replay of the rules being written
fails.

Binary:
  ` + export.BinaryExportCommand + `

Docker Compose:
  ` + export.ComposeExportCommand + `
  On Linux, create ./dwarpal-out first and make it writable by the container user (UID 65532).`

func newExportCmd(g *globals) *cobra.Command {
	var opts jobs.ExportOptions
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write the company file and merged repo settings files for review",
		Long:  exportLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger, err := g.logger(false)
			if err != nil {
				return err
			}
			cfg, err := g.loadConfig()
			if err != nil {
				return err
			}
			opts.Now = time.Now().UTC()
			opts.IncludeCompany = true // export is the team flow: it always writes the company file
			_, err = runExport(cmd.Context(), cfg, opts, g.stdout, logger)
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.ReposDir, "repos", "", "directory whose immediate children are git checkouts (required)")
	f.StringVar(&opts.CompanyFile, "company-file", "", "current managed-settings.json to merge into")
	f.StringVar(&opts.IngestTokenFile, "ingest-token-file", "", "file holding the ingest token for OTEL_EXPORTER_OTLP_HEADERS")
	f.StringVar(&opts.OutDir, "out", jobs.DefaultOutDir, "directory that receives one export-<timestamp> folder per run")
	if err := cmd.MarkFlagRequired("repos"); err != nil {
		panic(fmt.Sprintf("export: mark --repos required: %v", err)) // programming error: flag defined above
	}
	return cmd
}

// runExport opens the store, runs the export job and prints what it wrote, then its warnings,
// to stdout, and returns the result. Warnings and file names are derived from calls and repo
// names, so every one is escaped for the terminal; the log carries counts only. The store opens
// before the job takes the lock, so migrations never run under it.
func runExport(ctx context.Context, cfg config.Config, opts jobs.ExportOptions, stdout io.Writer, logger *slog.Logger) (res jobs.ExportResult, err error) {
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return jobs.ExportResult{}, err
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close store: %w", closeErr))
		}
	}()

	res, err = jobs.Export(ctx, st, cfg, opts)
	if err != nil {
		return jobs.ExportResult{}, err
	}
	logger.Info("export written", slog.Int("files", len(res.Files)), slog.Int("warnings", len(res.Warnings)))

	for _, f := range res.Files {
		if _, err := fmt.Fprintf(stdout, "wrote %s\n", filepath.Join(res.Dir, export.SafeText(filepath.FromSlash(f)))); err != nil {
			return jobs.ExportResult{}, fmt.Errorf("write export output: %w", err)
		}
	}
	for _, w := range res.Warnings {
		if _, err := fmt.Fprintf(stdout, "warning: %s\n", export.SafeText(w)); err != nil {
			return jobs.ExportResult{}, fmt.Errorf("write export output: %w", err)
		}
	}
	return res, nil
}
