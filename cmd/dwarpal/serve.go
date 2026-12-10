package main

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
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
			warnTLSWithoutPublicURL(cfg, logger)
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

// warnTLSWithoutPublicURL tells the operator that ingest allows only loopback Host values until
// public_url is set. Plain loopback mode derives public_url, so only TLS can leave it empty.
// The message carries no config value.
func warnTLSWithoutPublicURL(cfg config.Config, logger *slog.Logger) {
	if (cfg.TLS.CertFile == "" && cfg.TLS.KeyFile == "") || cfg.PublicURL != "" {
		return
	}
	logger.Warn("TLS is enabled but public_url is empty: non-loopback requests are refused with 421 until public_url is set")
}
