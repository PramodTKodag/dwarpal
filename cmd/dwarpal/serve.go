package main

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

func newServeCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Receive Claude Code telemetry over OTLP/HTTP and store redacted tool calls",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger, err := g.logger(true)
			if err != nil {
				return err
			}
			cfg, err := g.loadConfig()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			st, err := store.Open(ctx, cfg.DataDir)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			return ingest.Serve(ctx, cfg, st, logger)
		},
	}
}
