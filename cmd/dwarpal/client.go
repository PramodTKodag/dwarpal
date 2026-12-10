package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/clientsetup"
	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
)

type writeOptions struct{ yes, dryRun bool }

func newClientCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "client",
		Short: "Point this machine's Claude Code at dwarpal",
		Args:  cobra.NoArgs,
	}
	var setupOpts, undoOpts writeOptions
	setup := &cobra.Command{
		Use:   "setup",
		Short: "Add the telemetry env and otelHeadersHelper to ~/.claude/settings.json",
		Long: "Shows a diff and asks before writing. Touches only env and otelHeadersHelper. The first write " +
			"keeps the original as a 0600 copy in dwarpal's config directory (later writes keep that first copy); " +
			"the new file is written atomically. Refuses a symlinked settings file. Without a terminal, --yes is required.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return g.runClientSetup(cmd.InOrStdin(), setupOpts) },
	}
	undo := &cobra.Command{
		Use:   "undo",
		Short: "Restore ~/.claude/settings.json as it was before client setup, then drop the backup",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return g.runClientUndo(cmd.InOrStdin(), undoOpts) },
	}
	for c, o := range map[*cobra.Command]*writeOptions{setup: &setupOpts, undo: &undoOpts} {
		c.Flags().BoolVar(&o.yes, "yes", false, "write without asking")
		c.Flags().BoolVar(&o.dryRun, "dry-run", false, "print the diff and write nothing")
	}
	token := &cobra.Command{
		Use:   "token",
		Short: "Print the OTLP auth header JSON (Claude Code runs this as otelHeadersHelper)",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return g.runClientToken() },
	}
	cmd.AddCommand(setup, undo, token)
	return cmd
}

// helperCommand is the otelHeadersHelper value for this binary and config.
func (g *globals) helperCommand() (string, error) {
	cfgPath, err := g.configFile()
	if err != nil {
		return "", err
	}
	absCfg, err := filepath.Abs(cfgPath)
	if err != nil {
		return "", fmt.Errorf("client setup: config path: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("client setup: executable: %w", err)
	}
	return clientsetup.HelperCommand(exe, absCfg), nil
}

func (g *globals) runClientSetup(stdin io.Reader, opts writeOptions) error {
	cfgPath, err := g.configFile()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	helper, err := g.helperCommand()
	if err != nil {
		return err
	}
	path, err := userSettingsPath(g.getenv)
	if err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	snap, err := readSettingsFile(path)
	if err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	plan, err := clientsetup.NewPlan(clientsetup.Input{Existing: snap.data, Endpoint: cfg.PublicURL, HelperCommand: helper})
	if err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	for _, w := range plan.Warnings {
		fmt.Fprintf(g.stdout, "warning: %s\n", w)
	}
	if len(plan.Changes) == 0 {
		fmt.Fprintln(g.stdout, "Claude Code settings already point at dwarpal; nothing to change.")
		return nil
	}
	fmt.Fprint(g.stdout, plan.Diff)
	for _, c := range plan.Changes {
		verb := "add    "
		if c.Replaced {
			verb = "replace"
		}
		fmt.Fprintf(g.stdout, "%s %s\n", verb, c.Key)
	}
	if opts.dryRun {
		return nil
	}
	if err := confirm(stdin, g.stderr, opts.yes, "Write "+path+"?"); err != nil {
		return err
	}
	if err := commitSettings(snap, plan.New, cfgPath); err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	fmt.Fprintf(g.stdout, "wrote %s\nStart a new Claude Code session to pick it up. dwarpal client undo restores the original.\n", path)
	return nil
}

func (g *globals) runClientUndo(stdin io.Reader, opts writeOptions) error {
	cfgPath, err := g.configFile()
	if err != nil {
		return err
	}
	path, err := userSettingsPath(g.getenv)
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	restored, record, err := readOriginal(cfgPath)
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	snap, err := readSettingsFile(path)
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	if err := g.showRestoreDiff(snap.data, restored); err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	if opts.dryRun {
		return nil
	}
	if err := confirm(stdin, g.stderr, opts.yes, "Restore "+path+"?"); err != nil {
		return err
	}
	same, err := snap.unchanged()
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	if !same {
		return errSettingsChanged
	}
	if restored == nil { // setup created the file, so undo removes it
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("client undo: %w", fileError("remove", settingsName, err))
		}
	} else if err := writeFileAtomic(path, restored, snap.perm); err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	if err := os.Remove(record); err != nil {
		return fmt.Errorf("client undo: %w", fileError("remove", filepath.Base(record), err))
	}
	fmt.Fprintf(g.stdout, "restored %s\n", path)
	return nil
}

// showRestoreDiff prints the restore diff, preceded by one notice line when the current file is not
// one dwarpal can read as settings (invalid JSON, a duplicate key, a non-object env). The notice
// never carries the file's content. A nil original means setup created the file, so undo removes it.
func (g *globals) showRestoreDiff(current, original []byte) error {
	diff, currentReadable, err := restoreDiff(current, original)
	if err != nil {
		return err
	}
	if !currentReadable {
		outcome := "restoring the original will replace it"
		if original == nil {
			outcome = "undo will remove it"
		}
		fmt.Fprintf(g.stdout, "notice: the current Claude Code settings file is not one dwarpal can read, so it is not shown; %s.\n", outcome)
	}
	fmt.Fprint(g.stdout, diff)
	return nil
}

// restoreDiff is the masked diff from the current settings to the original. The original helper is
// masked first: MaskedDiff shows the new side's helper, which on a restore is the user's own command
// and may embed a credential. A current file that is not valid settings JSON cannot be masked, so it
// is never shown: the diff is then the original as additions and currentReadable is false. An
// original that is not valid is an error.
func restoreDiff(current, original []byte) (diff string, currentReadable bool, err error) {
	masked, err := export.MaskTopLevelRaw(original, clientsetup.HelperKey)
	if err != nil {
		return "", false, fmt.Errorf("mask original helper: %w", err)
	}
	diff, err = clientsetup.MaskedDiff(current, masked)
	if err == nil {
		return diff, true, nil
	}
	if !errors.Is(err, export.ErrInvalidSettings) {
		return "", false, err
	}
	if diff, err = clientsetup.MaskedDiff(nil, masked); err != nil { // the original is the invalid side
		return "", false, err
	}
	return diff, false, nil
}

// runClientToken prints the header JSON. It needs only the config path, not a valid config,
// so it stays fast and quiet when Claude Code runs it.
func (g *globals) runClientToken() error {
	cfgPath, err := g.configFile()
	if err != nil {
		return err
	}
	token, err := readTokenFile(tokenFilePath(cfgPath))
	if err != nil {
		return fmt.Errorf("client token: %w", err)
	}
	out, err := clientsetup.HeadersJSON(token)
	if err != nil {
		return fmt.Errorf("client token: %w", err)
	}
	if _, err := g.stdout.Write(out); err != nil {
		return fmt.Errorf("client token: %w", err)
	}
	return nil
}
