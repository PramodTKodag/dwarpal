package main

import (
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

const configEnv = "DWARPAL_CONFIG"

// globals holds the persistent flags and the process environment shared by all commands.
type globals struct {
	configPath string
	logLevel   string
	goos       string // runtime.GOOS; a field so tests can resolve paths for another OS
	getenv     func(string) string
	stdout     io.Writer
	stderr     io.Writer
	root       *cobra.Command
}

func newRootCmd(getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	g := &globals{goos: runtime.GOOS, getenv: getenv, stdout: stdout, stderr: stderr}
	root := &cobra.Command{
		Use:           "dwarpal",
		Short:         "Learn least-privilege Claude Code permission rules from telemetry",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.PersistentFlags().StringVar(&g.configPath, "config", "",
		"path to dwarpal.yaml (env "+configEnv+"; default: dwarpal.yaml in the per-user config directory)")
	root.PersistentFlags().StringVar(&g.logLevel, "log-level", "info", "debug, info, warn or error")
	g.root = root
	root.AddCommand(newInitCmd(g), newSetupCmd(g), newServeCmd(g), newTokenCmd(g), newHealthcheckCmd(g), newSuggestCmd(g), newReplayCmd(g), newExportCmd(g), newReportCmd(g), newClientCmd(g), newDoctorCmd(g), newServiceCmd(g), newVersionCmd(g))
	return root
}

// configFile resolves the config path: --config, then DWARPAL_CONFIG, then dwarpal.yaml in the
// per-user config directory. Windows has no per-user default, so there it needs one of the first two.
func (g *globals) configFile() (string, error) {
	if g.root.PersistentFlags().Changed("config") {
		return g.configPath, nil
	}
	if env := g.getenv(configEnv); env != "" {
		return env, nil
	}
	dirs, err := config.ResolveUserDirs(g.goos, g.getenv)
	if err != nil {
		return "", fmt.Errorf("config path: pass --config or set %s: %w", configEnv, err)
	}
	return filepath.Join(dirs.Config, config.ConfigFileName), nil
}

// loadConfig loads the config at configFile.
func (g *globals) loadConfig() (config.Config, error) {
	path, err := g.configFile()
	if err != nil {
		return config.Config{}, err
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
