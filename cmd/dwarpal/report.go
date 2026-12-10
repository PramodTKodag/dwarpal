package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
)

func newReportCmd(g *globals) *cobra.Command {
	var opts jobs.ExportOptions
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Suggest, replay and export in one step; exit 2 when replay fails",
		Long: "Runs suggest, then replay, then export into --out, and prints the result and the diff.\n" +
			"Replay is a mandatory gate: if it fails, report stops with exit code 2 and writes nothing into --out.\n" +
			"Each step takes the job lock on its own; export replays the exact rules it writes again.\n" +
			"The company file gets the ingest token from --ingest-token-file, else from ingest-token next to dwarpal.yaml.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger, err := g.logger(false)
			if err != nil {
				return err
			}
			cfgPath, err := g.configFile()
			if err != nil {
				return err
			}
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			if opts.IngestTokenFile == "" {
				// init writes ingest-token next to the config; use it when it is there.
				if _, err := os.Lstat(tokenFilePath(cfgPath)); !errors.Is(err, fs.ErrNotExist) {
					opts.IngestTokenFile = tokenFilePath(cfgPath)
				}
			}
			opts.Now = time.Now().UTC()
			return runReport(cmd.Context(), cfg, opts, realReportSteps, g.stdout, logger)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.ReposDir, "repos", "", "directory whose immediate children are git checkouts (required)")
	f.StringVar(&opts.OutDir, "out", jobs.DefaultOutDir, "directory that receives one export-<timestamp> folder per run")
	f.StringVar(&opts.IngestTokenFile, "ingest-token-file", "", "file holding the ingest token (default: ingest-token next to dwarpal.yaml, if present)")
	if err := cmd.MarkFlagRequired("repos"); err != nil {
		panic(fmt.Sprintf("report: mark --repos required: %v", err)) // programming error: flag defined above
	}
	return cmd
}

// reportSteps are the three jobs report runs; tests swap them to prove the order and the gate.
type reportSteps struct {
	suggest func(context.Context, config.Config, jobs.Options, io.Writer, *slog.Logger) error
	replay  func(context.Context, config.Config, jobs.Options, string, io.Writer, *slog.Logger) error
	export  func(context.Context, config.Config, jobs.ExportOptions, io.Writer, *slog.Logger) (jobs.ExportResult, error)
}

var realReportSteps = reportSteps{suggest: runSuggest, replay: runReplay, export: runExport}

// runReport runs the three jobs in order and stops at the first failure; a failed replay
// returns an error wrapping errReplayFailed, which exits 2, and export never runs.
func runReport(ctx context.Context, cfg config.Config, opts jobs.ExportOptions, steps reportSteps, stdout io.Writer, logger *slog.Logger) error {
	if err := steps.suggest(ctx, cfg, opts.Options, stdout, logger); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	if err := steps.replay(ctx, cfg, opts.Options, formatText, stdout, logger); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	res, err := steps.export(ctx, cfg, opts, stdout, logger)
	if err != nil {
		return fmt.Errorf("report: %w", err)
	}
	return printExportDiff(stdout, res.Dir)
}

// printExportDiff prints diff.patch, escaped line by line for the terminal.
func printExportDiff(stdout io.Writer, dir string) error {
	diff, err := os.ReadFile(filepath.Join(dir, "diff.patch")) //nolint:gosec // G304: the folder export just wrote
	if err != nil {
		return fmt.Errorf("report: %w", fileError("read", "diff.patch", err))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nDiff of the files written (also in %s):\n", export.SafeText(filepath.Join(dir, "diff.patch")))
	for line := range strings.Lines(string(diff)) {
		b.WriteString(export.SafeText(strings.TrimSuffix(line, "\n")) + "\n")
	}
	b.WriteString("\nReview the files, then copy each repo file into its repository through a pull request.\n")
	if _, err := io.WriteString(stdout, b.String()); err != nil {
		return fmt.Errorf("report: write output: %w", err)
	}
	return nil
}
