package main

import (
	"io"

	"github.com/spf13/cobra"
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
	root.AddCommand(newVersionCmd(g))
	return root
}
