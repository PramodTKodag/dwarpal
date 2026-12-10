package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/service"
)

func newServiceCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Write or remove the per-user unit that keeps dwarpal serve running (opt-in)",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "install",
			Short: "Write the LaunchAgent or systemd --user unit and print the command that enables it",
			Long:  "Writes the unit file and shows it. It never enables or starts anything: run the printed command yourself.",
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return g.runServiceInstall(runtime.GOOS) },
		},
		&cobra.Command{
			Use:   "uninstall",
			Short: "Remove the unit file and print the command that stops the service",
			Long: "Stop the service first with the command service install printed. systemd: uninstall refuses " +
				"while the unit is enabled. macOS: run launchctl bootout gui/<uid>/" + service.Label +
				" (it also works after the file is gone; dwarpal cannot see launchd state without running launchctl).",
			Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return g.runServiceUninstall(runtime.GOOS) },
		},
	)
	return cmd
}

func (g *globals) serviceUnitFor(goos string) (service.Unit, error) {
	cfgPath, err := g.configFile()
	if err != nil {
		return service.Unit{}, err
	}
	absCfg, err := filepath.Abs(cfgPath)
	if err != nil {
		return service.Unit{}, fmt.Errorf("service: config path: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return service.Unit{}, fmt.Errorf("service: executable: %w", err)
	}
	u, err := service.New(service.Spec{
		GOOS: goos, Home: g.getenv("HOME"), XDGConfigHome: g.getenv("XDG_CONFIG_HOME"),
		UID: os.Getuid(), Executable: exe, ConfigPath: absCfg,
	})
	if err != nil {
		return service.Unit{}, fmt.Errorf("service: %w", err)
	}
	return u, nil
}

func (g *globals) runServiceInstall(goos string) error {
	if _, err := g.loadConfig(); err != nil {
		return err
	}
	u, err := g.serviceUnitFor(goos)
	if err != nil {
		return err
	}
	changed, err := service.Install(u)
	if err != nil {
		return err
	}
	verb := "wrote"
	if !changed {
		verb = "unchanged"
	}
	fmt.Fprintf(g.stdout, "%s %s:\n\n%s\nRun this to start it now and at every login:\n  %s\n"+
		"To remove it later, first stop it with:\n  %s\nthen run dwarpal service uninstall.\n",
		verb, u.Path, u.Content, u.EnableCommand, u.DisableCommand)
	return nil
}

func (g *globals) runServiceUninstall(goos string) error {
	u, err := g.serviceUnitFor(goos)
	if err != nil {
		return err
	}
	if err := service.Uninstall(u); err != nil {
		return fmt.Errorf("%w; run: %s", err, u.DisableCommand)
	}
	fmt.Fprintf(g.stdout, "removed %s\nIf it is still running, stop it with:\n  %s\n", u.Path, u.DisableCommand)
	return nil
}
