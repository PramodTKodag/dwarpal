package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const (
	tokenPrefix = "dwp_"
	tokenBytes  = 32
)

var errTokenExists = errors.New("an ingest token already exists; use `dwarpal token rotate` to replace it")

func newTokenCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Manage the write-only ingest token",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "create",
			Short: "Create the ingest token (fails if one exists)",
			Args:  cobra.NoArgs,
			RunE:  func(c *cobra.Command, _ []string) error { return g.issueToken(c.Context(), false) },
		},
		&cobra.Command{
			Use:   "rotate",
			Short: "Replace the ingest token; the old one stops working at once",
			Args:  cobra.NoArgs,
			RunE:  func(c *cobra.Command, _ []string) error { return g.issueToken(c.Context(), true) },
		},
	)
	return cmd
}

const (
	saveTokenNotice   = "Save this token now; dwarpal stores only its hash and cannot show it again."
	rotateTokenNotice = "Updated ingest-token. Claude Code sessions that are already running keep sending " +
		"the old token, and dwarpal refuses their events, until they re-run the headers helper; " +
		"restart them to switch now."
)

// issueToken stores the hash of a new token and prints the token once to stdout. create stores
// only if no token exists. rotate replaces the stored hash and, when an ingest-token file exists
// next to the config (init writes one), updates it through replaceTokenFile.
func (g *globals) issueToken(ctx context.Context, replace bool) error {
	cfgPath, err := g.configFile()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	token := newToken()
	hash := ingest.HashToken(token)
	if !replace {
		switch err := st.CreateIngestTokenHash(ctx, hash); {
		case errors.Is(err, store.ErrExists):
			return errTokenExists
		case err != nil:
			return fmt.Errorf("token: %w", err)
		}
		return g.printToken(token, saveTokenNotice)
	}
	updated, err := replaceTokenFile(tokenFilePath(cfgPath), token, func() error {
		return st.SetIngestTokenHash(ctx, hash)
	})
	return g.finishRotate(token, updated, err)
}

// finishRotate reports a rotate. Before the hash is stored any error means nothing changed, so
// no token is printed. Once it is stored the token is printed even if ingest-token is stale,
// because the server now accepts only the new token.
func (g *globals) finishRotate(token string, updated bool, err error) error {
	switch {
	case errors.Is(err, errTokenFileNotUpdated):
		printErr := g.printToken(token, "")
		return errors.Join(printErr, fmt.Errorf("token: %w; put the token printed above into "+
			"ingest-token next to dwarpal.yaml with mode 0600, or run dwarpal token rotate again", err))
	case err != nil:
		return fmt.Errorf("token: %w", err)
	case updated:
		return g.printToken(token, rotateTokenNotice)
	default:
		return g.printToken(token, saveTokenNotice)
	}
}

// printToken prints token once to stdout and notice, if any, to stderr.
func (g *globals) printToken(token, notice string) error {
	if _, err := fmt.Fprintln(g.stdout, token); err != nil {
		return fmt.Errorf("token: stored, but writing it to stdout failed (%w); run `dwarpal token rotate` to issue a new one", err)
	}
	if notice != "" {
		fmt.Fprintln(g.stderr, notice)
	}
	return nil
}

// newToken returns "dwp_" + base64url(32 random bytes), without padding. crypto/rand.Read
// cannot fail: the runtime aborts the process if the system random source is unavailable.
func newToken() string {
	b := make([]byte, tokenBytes)
	_, _ = rand.Read(b)
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}
