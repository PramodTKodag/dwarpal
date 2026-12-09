package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const (
	formatText = "text"
	formatJSON = "json"
)

// errReplayFailed means replay ran and found over-broad rules. code maps it to exit 2.
var errReplayFailed = errors.New("replay found over-broad rules")

func newReplayCmd(g *globals) *cobra.Command {
	var (
		opts   jobs.Options
		format string
	)
	cmd := &cobra.Command{
		Use:   "replay",
		Short: "Test the latest suggestions against recorded history",
		Long: `Test the latest suggestion set against the recorded call history and print the report.
Exit code 2 means a proposed rule would newly allow a call a human rejected, or a new allow
rule the matcher cannot verify could cover one.
The text format is for terminals; the json format is for machines and pipes.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != formatText && format != formatJSON {
				return fmt.Errorf("replay: --format must be %s or %s, got %q", formatText, formatJSON, format)
			}
			logger, err := g.logger(false)
			if err != nil {
				return err
			}
			cfg, err := g.loadConfig()
			if err != nil {
				return err
			}
			opts.Now = time.Now().UTC()
			return runReplay(cmd.Context(), cfg, opts, format, g.stdout, logger)
		},
	}
	cmd.Flags().StringVar(&opts.ReposDir, "repos", "", "directory of repo checkouts; their .claude/settings.json rules count as existing")
	cmd.Flags().StringVar(&opts.CompanyFile, "company-file", "", "current managed-settings.json; its rules count as existing")
	cmd.Flags().StringVar(&format, "format", formatText, "report format: text for terminals, json for machines and pipes")
	return cmd
}

// runReplay opens the store, runs the replay job and prints the report to stdout.
// The store opens before the job takes the lock, so migrations never run under it.
// A report that did not pass is still printed; the returned error wraps errReplayFailed.
func runReplay(ctx context.Context, cfg config.Config, opts jobs.Options, format string, stdout io.Writer, logger *slog.Logger) (err error) {
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close store: %w", closeErr))
		}
	}()

	rep, err := jobs.Replay(ctx, st, cfg, opts)
	if err != nil {
		return err
	}
	logger.Info("replay finished",
		"calls", rep.TotalCalls,
		"popups_removed", rep.PopupsRemoved,
		"over_broad", len(rep.OverBroad),
		"passed", rep.Passed())

	out := replay.RenderText(rep)
	if format == formatJSON {
		if out, err = replay.RenderJSON(rep); err != nil {
			return fmt.Errorf("render replay report: %w", err)
		}
	}
	if _, err := stdout.Write(out); err != nil {
		return fmt.Errorf("write replay output: %w", err)
	}
	if !rep.Passed() {
		return fmt.Errorf("%w: %d calls a human rejected would be allowed", errReplayFailed, len(rep.OverBroad))
	}
	return nil
}
