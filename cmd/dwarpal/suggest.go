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
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

func newSuggestCmd(g *globals) *cobra.Command {
	var opts jobs.Options
	cmd := &cobra.Command{
		Use:   "suggest",
		Short: "Learn candidate rules and print a drift summary since the last export",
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
			return runSuggest(cmd.Context(), cfg, opts, g.stdout, logger)
		},
	}
	cmd.Flags().StringVar(&opts.ReposDir, "repos", "", "directory of repo checkouts; their .claude/settings.json rules count as existing")
	cmd.Flags().StringVar(&opts.CompanyFile, "company-file", "", "current managed-settings.json; its rules count as existing")
	return cmd
}

// runSuggest opens the store, runs the suggest job and prints the set to stdout.
// The store opens before the job takes the lock, so migrations never run under it.
func runSuggest(ctx context.Context, cfg config.Config, opts jobs.Options, stdout io.Writer, logger *slog.Logger) (err error) {
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close store: %w", closeErr))
		}
	}()

	set, id, err := jobs.Suggest(ctx, st, cfg, opts)
	if err != nil {
		return err
	}
	logger.Info("suggestion set saved", "id", id, "suggestions", len(set.Suggestions), "conflicts", len(set.Conflicts))
	if _, err := fmt.Fprintf(stdout, "Suggestion set %d\n\n", id); err != nil {
		return fmt.Errorf("write suggestion output: %w", err)
	}
	if _, err := stdout.Write(learn.RenderText(set)); err != nil {
		return fmt.Errorf("write suggestion output: %w", err)
	}
	return nil
}
