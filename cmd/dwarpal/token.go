package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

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

// issueToken stores the hash of a new token and prints the token once to stdout.
// create stores atomically only if no token exists; rotate replaces the stored hash.
func (g *globals) issueToken(ctx context.Context, replace bool) error {
	cfg, err := g.loadConfig()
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
	if replace {
		err = st.SetIngestTokenHash(ctx, hash)
	} else {
		err = st.CreateIngestTokenHash(ctx, hash)
	}
	switch {
	case errors.Is(err, store.ErrExists):
		return errTokenExists
	case err != nil:
		return fmt.Errorf("token: %w", err)
	}
	if _, err := fmt.Fprintln(g.stdout, token); err != nil {
		return fmt.Errorf("token: stored, but writing it to stdout failed (%w); run `dwarpal token rotate` to issue a new one", err)
	}
	fmt.Fprintln(g.stderr, "Save this token now; dwarpal stores only its hash and cannot show it again.")
	return nil
}

// newToken returns "dwp_" + base64url(32 random bytes), without padding. crypto/rand.Read
// cannot fail: the runtime aborts the process if the system random source is unavailable.
func newToken() string {
	b := make([]byte, tokenBytes)
	_, _ = rand.Read(b)
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}
