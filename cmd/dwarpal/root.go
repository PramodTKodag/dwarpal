package main

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

const (
	defaultConfigPath = "dwarpal.yaml"
	configEnv         = "DWARPAL_CONFIG"
)

// globals holds the persistent flags and the process environment shared by all commands.
type globals struct {
	configPath string
	logLevel   string
	getenv     func(string) string
	stdout     io.Writer
	stderr     io.Writer
	root       *cobra.Command
}

func newRootCmd(getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	g := &globals{getenv: getenv, stdout: stdout, stderr: stderr}
	root := &cobra.Command{
		Use:           "dwarpal",
		Short:         "Learn least-privilege Claude Code permission rules from telemetry",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.PersistentFlags().StringVar(&g.configPath, "config", defaultConfigPath,
		"path to dwarpal.yaml (env "+configEnv+")")
	root.PersistentFlags().StringVar(&g.logLevel, "log-level", "info", "debug, info, warn or error")
	g.root = root
	root.AddCommand(newServeCmd(g), newTokenCmd(g), newHealthcheckCmd(g), newSuggestCmd(g), newReplayCmd(g), newExportCmd(g), newVersionCmd(g))
	return root
}

// loadConfig resolves the config path (flag, then DWARPAL_CONFIG, then default) and loads it.
func (g *globals) loadConfig() (config.Config, error) {
	path := g.configPath
	if !g.root.PersistentFlags().Changed("config") {
		if env := g.getenv(configEnv); env != "" {
			path = env
		}
	}
	return config.Load(path)
}

// logger returns a slog logger on stderr; JSON for the long-running server, text otherwise.
func (g *globals) logger(json bool) (*slog.Logger, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(g.logLevel)); err != nil {
		return nil, fmt.Errorf("--log-level %q: want debug, info, warn or error", g.logLevel)
	}
	opts := &slog.HandlerOptions{Level: level}
	if json {
		return slog.New(slog.NewJSONHandler(g.stderr, opts)), nil
	}
	return slog.New(slog.NewTextHandler(g.stderr, opts)), nil
}
