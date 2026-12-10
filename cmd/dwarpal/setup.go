package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

func newSetupCmd(g *globals) *cobra.Command {
	var dataDir string
	var write writeOptions
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Run init, then client setup: everything a solo developer needs before dwarpal serve",
		Long: "Runs dwarpal init, then dwarpal client setup, then prints the next steps. It creates the " +
			"config, the ingest token and the databases, then shows a diff of ~/.claude/settings.json and " +
			"asks before writing it. Safe to re-run. If you decline the diff, init's work stays. Without a " +
			"terminal, --yes is required. For other init or client setup options, run them separately.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return g.runSetup(cmd, dataDir, write)
		},
	}
	f := cmd.Flags()
	f.StringVar(&dataDir, "data-dir", "", "database directory (default: the per-user data directory)")
	f.BoolVar(&write.yes, "yes", false, "write without asking")
	return cmd
}

func (g *globals) runSetup(cmd *cobra.Command, dataDir string, write writeOptions) error {
	if err := g.runInit(cmd.Context(), initOptions{dataDir: dataDir}); err != nil {
		return err
	}
	if err := g.runClientSetup(cmd.InOrStdin(), write); err != nil {
		return err
	}
	printNextSteps(g.stdout)
	return nil
}

func printNextSteps(w io.Writer) {
	fmt.Fprint(w, "\nNext steps:\n"+
		"  1. dwarpal serve                     start the server and leave that terminal open\n"+
		"  2. claude --permission-mode default  in a NEW Claude Code session, work as usual and approve pop-ups\n"+
		"  3. dwarpal doctor                    check the server, token, settings and events\n"+
		"  4. dwarpal report --repos <dir>      <dir> is a folder whose children are your git checkouts\n")
}
