package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

var (
	errTokenInsideDataDir  = errors.New("the token file would be inside data_dir, which gets backed up; choose another --data-dir")
	errTokenMismatch       = errors.New("the ingest token file does not match the stored token; run dwarpal token rotate")
	errTokenFileMissing    = errors.New("an ingest token exists but its file is missing; run dwarpal init --replace-token to issue a new one")
	errConfigDataDirExists = errors.New("dwarpal.yaml already exists with another data_dir; run dwarpal init --replace-config with the same --data-dir to rewrite it")
)

type initOptions struct {
	dataDir       string
	replaceConfig bool
	replaceToken  bool
}

func newInitCmd(g *globals) *cobra.Command {
	var opts initOptions
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set up dwarpal for one developer on this machine",
		Long: "Creates the per-user config and data directories (0700), writes dwarpal.yaml for plain HTTP " +
			"on 127.0.0.1:4318 with solo learning thresholds, and creates the ingest token: its hash goes " +
			"to the database, the token itself to ingest-token (0600) next to dwarpal.yaml. Safe to re-run; " +
			"it never replaces the config or the token without --replace-config or --replace-token. " +
			"To change the token later use dwarpal token rotate, which also updates ingest-token; " +
			"--replace-token is for a lost ingest-token file.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return g.runInit(cmd.Context(), opts) },
	}
	f := cmd.Flags()
	f.StringVar(&opts.dataDir, "data-dir", "", "database directory (default: the per-user data directory)")
	f.BoolVar(&opts.replaceConfig, "replace-config", false, "rewrite an existing dwarpal.yaml")
	f.BoolVar(&opts.replaceToken, "replace-token", false, "issue a new ingest token and write ingest-token even if it was lost; the old token stops working at once")
	return cmd
}

func (g *globals) runInit(ctx context.Context, opts initOptions) error {
	path, err := g.configFile()
	if err != nil {
		return err
	}
	cfgPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("init: config path: %w", err)
	}
	dataDir, err := g.initDataDir(opts.dataDir)
	if err != nil {
		return err
	}
	tokenPath := tokenFilePath(cfgPath)
	if within(dataDir, tokenPath) { // checked before anything is written
		return errTokenInsideDataDir
	}
	if err := ensurePrivateDir(filepath.Dir(cfgPath)); err != nil {
		return err
	}
	cfg, err := g.initConfig(cfgPath, dataDir, opts)
	if err != nil {
		return err
	}
	// A kept config may name another, even a relative, data_dir. store.Open resolves a relative
	// one against the working directory, so resolve it the same way before comparing.
	keptDataDir, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("init: data dir: %w", err)
	}
	if within(keptDataDir, tokenPath) {
		return errTokenInsideDataDir
	}
	return g.initToken(ctx, keptDataDir, tokenPath, opts.replaceToken)
}

// initDataDir is --data-dir made absolute, or the per-user data directory. Windows has no
// per-user data directory, so there --data-dir is required.
func (g *globals) initDataDir(flag string) (string, error) {
	if flag != "" {
		abs, err := filepath.Abs(flag)
		if err != nil {
			return "", fmt.Errorf("init: data dir: %w", err)
		}
		return abs, nil
	}
	dirs, err := config.ResolveUserDirs(g.goos, g.getenv)
	if err != nil {
		return "", fmt.Errorf("init: data dir: pass --data-dir: %w", err)
	}
	return dirs.Data, nil
}

// within reports whether path is dir or below it. It fails closed: paths it cannot relate (one
// absolute, one relative) count as inside, so a token file is never written on a guess.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ensurePrivateDir creates dir with 0700 and refuses an existing one others can access.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("init: %w", fileError("create", "config dir", err))
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("init: %w", fileError("check", "config dir", err))
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return errors.New("init: config dir is accessible by group or others; run chmod 700 on it")
	}
	return nil
}

// initConfig writes the solo config unless one exists, and returns the config in effect.
func (g *globals) initConfig(path, dataDir string, opts initOptions) (config.Config, error) {
	_, statErr := os.Lstat(path)
	exists := statErr == nil
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return config.Config{}, fmt.Errorf("init: %w", fileError("check", config.ConfigFileName, statErr))
	}
	if exists && !opts.replaceConfig {
		cfg, err := config.Load(path)
		if err != nil {
			return config.Config{}, fmt.Errorf("init: %w", err)
		}
		if opts.dataDir != "" && cfg.DataDir != dataDir {
			return config.Config{}, errConfigDataDirExists
		}
		fmt.Fprintf(g.stdout, "kept     %s\n", path)
		return cfg, nil
	}
	body, err := config.SoloYAML(dataDir)
	if err != nil {
		return config.Config{}, fmt.Errorf("init: %w", err)
	}
	if err := writeFileAtomic(path, body, 0o600); err != nil {
		return config.Config{}, fmt.Errorf("init: %w", err)
	}
	fmt.Fprintf(g.stdout, "wrote    %s\n", path)
	return config.Load(path)
}

// initToken opens the store and makes the token file and the stored hash agree.
func (g *globals) initToken(ctx context.Context, dataDir, tokenPath string, replace bool) (err error) {
	st, err := store.Open(ctx, dataDir) // creates data_dir with 0700
	if err != nil {
		return fmt.Errorf("init: %w", err)
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close store: %w", closeErr))
		}
	}()
	return g.reconcileToken(ctx, st, tokenPath, replace)
}

// reconcileToken makes the token file and the stored hash agree, creating a token when there is
// none. It never prints the token.
func (g *globals) reconcileToken(ctx context.Context, st *store.Store, tokenPath string, replace bool) error {
	stored, hashErr := st.IngestTokenHash(ctx)
	hasHash := hashErr == nil
	if hashErr != nil && !errors.Is(hashErr, store.ErrNotFound) {
		return fmt.Errorf("init: %w", hashErr)
	}
	fileToken, fileErr := readTokenFile(tokenPath)
	hasFile := fileErr == nil
	if fileErr != nil && !errors.Is(fileErr, fs.ErrNotExist) {
		return fmt.Errorf("init: %w", fileErr)
	}
	switch {
	case replace || (!hasHash && !hasFile):
		token := newToken()
		err := installTokenFile(tokenPath, token, func() error {
			return st.SetIngestTokenHash(ctx, ingest.HashToken(token))
		})
		if errors.Is(err, errTokenFileNotUpdated) {
			return fmt.Errorf("init: token: %w; run dwarpal init --replace-token again", err)
		}
		if err != nil {
			return fmt.Errorf("init: token: %w", err)
		}
		fmt.Fprintf(g.stdout, "wrote    %s (ingest token, 0600)\n", tokenPath)
	case hasHash && !hasFile:
		return errTokenFileMissing
	case !hasHash:
		if err := st.CreateIngestTokenHash(ctx, ingest.HashToken(fileToken)); err != nil {
			return fmt.Errorf("init: token: %w", err)
		}
		fmt.Fprintf(g.stdout, "stored   the hash of %s\n", tokenPath)
	default:
		presented := ingest.HashToken(fileToken)
		if subtle.ConstantTimeCompare(presented[:], stored[:]) != 1 {
			return errTokenMismatch
		}
		fmt.Fprintf(g.stdout, "kept     %s\n", tokenPath)
	}
	return nil
}
