package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/clientsetup"
	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

var errDoctorFailed = errors.New("doctor: one or more checks failed")

const noApprovalsHint = "events arrived, but none is an approved permission pop-up. Auto mode and " +
	"--dangerously-skip-permissions teach nothing; run claude --permission-mode default and approve pop-ups."

// restartHint follows every fix that changes what a running Claude Code session sends: the
// session caches the headers helper's output and re-runs it only after about 29 minutes.
const restartHint = ", then restart Claude Code"

func newDoctorCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check that the server, token, client settings and events are in place (read-only)",
		Long: "Changes nothing and writes no data: it opens the databases read-only and creates no directory. " +
			"While the server is stopped, SQLite may create its own 0600 -wal and -shm files next to the databases. " +
			"It prints generic findings and never the token or a settings value; an error about the config file can name its path. " +
			"Exit 0 when nothing failed (warnings allowed), 1 otherwise.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return g.runDoctor(cmd.Context()) },
	}
}

type doctorReport struct {
	g      *globals
	failed bool
}

func (r *doctorReport) ok(name, detail string) {
	fmt.Fprintf(r.g.stdout, "ok   %s: %s\n", name, detail)
}

func (r *doctorReport) warn(name, detail string) {
	fmt.Fprintf(r.g.stdout, "warn %s: %s\n", name, detail)
}

func (r *doctorReport) fail(name, detail string) {
	r.failed = true
	fmt.Fprintf(r.g.stdout, "FAIL %s: %s\n", name, detail)
}

func (g *globals) runDoctor(ctx context.Context) error {
	cfg, err := g.loadConfig()
	if err != nil {
		return err
	}
	rep := &doctorReport{g: g}
	g.checkServer(ctx, cfg, rep)
	g.checkClient(cfg, rep)
	if err := g.checkStore(ctx, cfg, rep); err != nil {
		return err
	}
	if rep.failed {
		return errDoctorFailed
	}
	return nil
}

func (g *globals) checkServer(ctx context.Context, cfg config.Config, rep *doctorReport) {
	target, err := newHealthTarget(cfg)
	if err != nil {
		rep.fail("server", "listen is not a loopback address doctor can probe")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	if err := target.probe(ctx); err != nil {
		rep.fail("server", "not reachable at "+target.url+"; start it with dwarpal serve or dwarpal service install")
		return
	}
	rep.ok("server", "answers at "+target.url)
}

func (g *globals) checkClient(cfg config.Config, rep *doctorReport) {
	helper, err := g.helperCommand()
	if err != nil {
		rep.fail("client", "cannot build the helper command")
		return
	}
	path, err := userSettingsPath(g.getenv)
	if err != nil {
		rep.fail("client", err.Error()) // errNoHome, errSettingsSymlink or a path-free fileError
		return
	}
	snap, err := readSettingsFile(path)
	if err != nil {
		rep.fail("client", "cannot read the Claude Code settings file")
		return
	}
	plan, err := clientsetup.NewPlan(clientsetup.Input{Existing: snap.data, Endpoint: cfg.PublicURL, HelperCommand: helper})
	switch {
	case err != nil:
		rep.fail("client", "the Claude Code settings file is not valid JSON")
	case len(plan.Changes) == 0:
		rep.ok("client", "Claude Code settings send telemetry to this server")
	case len(plan.Changes) == 1 && plan.Changes[0].Key == clientsetup.HelperKey && plan.Changes[0].Replaced:
		rep.warn("client", "otelHeadersHelper differs from this dwarpal binary and config; run dwarpal client setup"+restartHint)
	default:
		rep.fail("client", "telemetry settings missing or different; run dwarpal client setup"+restartHint)
	}
	for _, w := range plan.Warnings {
		rep.warn("client", w)
	}
}

// checkStore opens the databases read-only: doctor never creates or migrates anything.
func (g *globals) checkStore(ctx context.Context, cfg config.Config, rep *doctorReport) (err error) {
	st, err := store.OpenReadOnly(ctx, cfg.DataDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		rep.fail("data", "data_dir or its databases do not exist; run dwarpal init")
		return nil
	case errors.Is(err, store.ErrInsecurePermissions):
		rep.fail("data", "data_dir or a database file is accessible by others; make the directory 0700 and the files 0600")
		return nil
	case err != nil:
		rep.fail("data", "cannot open the databases read-only")
		return nil
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close store: %w", closeErr))
		}
	}()
	g.checkToken(ctx, st, rep)
	sum, err := summarizeCalls(ctx, st)
	if err != nil {
		return fmt.Errorf("doctor: %w", err)
	}
	switch {
	case sum.count == 0:
		rep.warn("events", "no tool calls stored yet; start a new Claude Code session and approve a pop-up")
	case sum.approved == 0:
		rep.warn("events", noApprovalsHint)
	default:
		rep.ok("events", fmt.Sprintf("%d tool calls stored, last at %s", sum.count, sum.last.Format(time.RFC3339)))
	}
	return nil
}

func (g *globals) checkToken(ctx context.Context, st *store.Store, rep *doctorReport) {
	cfgPath, err := g.configFile()
	if err != nil {
		rep.fail("token", "cannot locate the token file")
		return
	}
	token, err := readTokenFile(tokenFilePath(cfgPath))
	if err != nil {
		rep.fail("token", "cannot use the token file ("+tokenFileProblem(err)+"); run dwarpal init")
		return
	}
	want, err := st.IngestTokenHash(ctx)
	presented := ingest.HashToken(token)
	if err != nil || subtle.ConstantTimeCompare(presented[:], want[:]) != 1 {
		rep.fail("token", "token file does not match the stored hash; run dwarpal token rotate"+restartHint)
		return
	}
	// A local comparison: the /healthz probe in checkServer carries no token.
	rep.ok("token", "token file matches the stored hash (local check; the server probe is unauthenticated)")
}

// tokenFileProblem names the problem without quoting the file.
func tokenFileProblem(err error) string {
	switch {
	case errors.Is(err, errTokenFileExposed):
		return "readable by others"
	case errors.Is(err, errTokenFileInvalid):
		return "not a dwp_ token"
	case errors.Is(err, fs.ErrNotExist):
		return "missing"
	default:
		return "unreadable"
	}
}

// callSummary counts stored calls; doctor reads stored events only.
type callSummary struct {
	count, approved int
	last            time.Time
}

func summarizeCalls(ctx context.Context, st *store.Store) (callSummary, error) {
	var s callSummary
	for c, err := range st.CallsSince(ctx, time.Time{}) {
		if err != nil {
			return callSummary{}, err
		}
		s.count++
		if c.OccurredAt.After(s.last) {
			s.last = c.OccurredAt
		}
		if c.HumanApproved() {
			s.approved++
		}
	}
	return s, nil
}
