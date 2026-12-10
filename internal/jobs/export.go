package jobs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// DefaultOutDir is where export writes when --out is not given.
const DefaultOutDir = "dwarpal-out"

// Output file paths, relative to the export folder.
const (
	companyOutPath = "company/managed-settings.json"
	diffOutPath    = "diff.patch"
	reportOutPath  = "report.md"
)

// ExportOptions are the inputs of one export run.
type ExportOptions struct {
	Options
	OutDir          string // --out; default DefaultOutDir
	IngestTokenFile string // --ingest-token-file; optional
	// IncludeCompany writes company/managed-settings.json and the warnings about it. False is a
	// solo export: only the repo settings files, diff.patch and report.md.
	IncludeCompany bool
}

// ExportResult describes a written export.
//
// Warnings are Markdown, in report.md order. Repo names and rule text in them are code spans
// but NOT escaped: a caller printing them to a terminal must escape them first.
type ExportResult struct {
	Dir      string   // absolute path of the new <OutDir>/export-<YYYYMMDDTHHMMSSZ> folder
	Files    []string // slash-separated, relative to Dir, sorted
	Warnings []string // see the type doc
}

// Export refuses with these before taking the job lock (ErrEmptyIngestToken: after it).
var (
	ErrReposDirRequired  = errors.New("export needs --repos")
	ErrPublicURLRequired = errors.New("export needs public_url in the config")
	ErrEmptyIngestToken  = errors.New("ingest token file is empty")
)

// Export writes the company file (only with opts.IncludeCompany), one merged settings file per
// discovered repo with new rules, diff.patch and report.md for the latest suggestion set into a
// new <OutDir>/export-<timestamp> folder, then records the export. It refuses (ErrReplayNotPassed)
// unless the latest replay of that set passed and a fresh replay of the exact rules being written
// still passes. It holds the job lock for the whole run. A failure leaves no export folder behind.
func Export(ctx context.Context, st *store.Store, cfg config.Config, opts ExportOptions) (ExportResult, error) {
	opts, err := checkExportInputs(cfg, opts)
	if err != nil {
		return ExportResult{}, fmt.Errorf("export: %w", err)
	}
	var res ExportResult
	err = WithLock(cfg.DataDir, func() error {
		var err error
		res, err = exportLatest(ctx, st, cfg, opts)
		return err
	})
	if err != nil {
		return ExportResult{}, fmt.Errorf("export: %w", err)
	}
	return res, nil
}

// checkExportInputs refuses missing inputs before the lock is taken and makes OutDir absolute.
func checkExportInputs(cfg config.Config, opts ExportOptions) (ExportOptions, error) {
	switch {
	case opts.ReposDir == "":
		return ExportOptions{}, ErrReposDirRequired
	case cfg.PublicURL == "":
		return ExportOptions{}, ErrPublicURLRequired
	case opts.Now.IsZero():
		return ExportOptions{}, errors.New("options.Now is required")
	}
	if opts.OutDir == "" {
		opts.OutDir = DefaultOutDir
	}
	out, err := filepath.Abs(opts.OutDir)
	if err != nil {
		return ExportOptions{}, fmt.Errorf("out dir: %w", err)
	}
	opts.OutDir = out
	return opts, nil
}

// exportLatest plans, checks, renders, writes and records one export. Nothing is rendered
// before planExport refused non-canonical rules and the fresh replay passed.
func exportLatest(ctx context.Context, st *store.Store, cfg config.Config, opts ExportOptions) (ExportResult, error) {
	set, setID, err := replayedSet(ctx, st)
	if err != nil {
		return ExportResult{}, err
	}
	token, err := readIngestToken(opts.IngestTokenFile)
	if err != nil {
		return ExportResult{}, err
	}
	deny, err := effectiveDenyList(cfg.DenyList)
	if err != nil {
		return ExportResult{}, err
	}
	existing, checkouts, err := LoadExisting(ctx, opts.Options)
	if err != nil {
		return ExportResult{}, err
	}
	humanRemoved, _, err := exportHistory(ctx, st, existing)
	if err != nil {
		return ExportResult{}, err
	}
	plan, err := planExport(set, existing, checkouts, humanRemoved, deny, opts.CompanyFile, opts.IncludeCompany)
	if err != nil {
		return ExportResult{}, err
	}
	rep, err := freshReplay(ctx, st, cfg, opts.Now, plan)
	if err != nil {
		return ExportResult{}, err
	}
	tel := export.Telemetry{Endpoint: cfg.PublicURL, IngestToken: token}
	files, warnings, err := renderExport(plan, rep, opts, deny, tel)
	if err != nil {
		return ExportResult{}, err
	}
	rec := store.ExportRecord{SetID: setID, CreatedAt: opts.Now.UTC(), Exported: plan.exported}
	dir, err := writeAndRecord(ctx, st, opts.OutDir, rec, files)
	if err != nil {
		return ExportResult{}, err
	}
	return ExportResult{Dir: dir, Files: slices.Sorted(maps.Keys(files)), Warnings: warnings}, nil
}

// renderExport renders every output file: the settings files, diff.patch with secrets masked,
// and report.md listing only the written suggestions. Warnings are the plan's, then the
// company file's (without the company file: only the ones every export carries).
func renderExport(p exportPlan, rep replay.Report, opts ExportOptions, deny []denylist.Entry, tel export.Telemetry,
) (map[string][]byte, []string, error) {
	files, diffs, companyWarnings, err := renderSettings(p, opts, deny, tel)
	if err != nil {
		return nil, nil, err
	}
	warnings := slices.Concat(p.warnings, companyWarnings)
	files[diffOutPath] = []byte(maskToken(strings.Join(diffs, ""), tel.IngestToken))
	files[reportOutPath] = export.RenderReport(p.reported, rep, warnings, opts.IncludeCompany)
	return files, warnings, nil
}

// renderSettings renders the company file, when opts.IncludeCompany asks for it, and one
// settings file per repo that gets rules, with one diff per file in path order. The company diff
// masks env secrets on both sides. Without the company file, the deny list has nowhere else to
// live, so it is merged into every repo file written; the replay counted on it.
func renderSettings(p exportPlan, opts ExportOptions, deny []denylist.Entry, tel export.Telemetry,
) (files map[string][]byte, diffs, warnings []string, err error) {
	files = map[string][]byte{}
	if opts.IncludeCompany {
		companyOld, err := readCompanyFile(opts.CompanyFile)
		if err != nil {
			return nil, nil, nil, err
		}
		companyNew, companyWarnings, err := export.CompanySettings(companyOld, p.write.Company, deny, tel)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("render settings: %w", err)
		}
		companyDiff, err := maskedDiff(companyOutPath, companyOld, companyNew)
		if err != nil {
			return nil, nil, nil, err
		}
		files[companyOutPath] = companyNew
		diffs = append(diffs, companyDiff)
		warnings = companyWarnings
	} else {
		warnings = export.AlwaysWarnings()
	}
	for _, repo := range slices.Sorted(maps.Keys(p.write.Repos)) {
		rel, err := repoOutPath(repo)
		if err != nil {
			return nil, nil, nil, err
		}
		old, err := readRepoSettings(p.checkouts[repo])
		if err != nil {
			return nil, nil, nil, fmt.Errorf("render settings: %s: %w", repo, err)
		}
		add := p.write.Repos[repo]
		if !opts.IncludeCompany {
			add = withDenyRules(add, deny)
		}
		merged, err := export.MergeSettings(old, add)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("render settings: %s: %w", repo, err)
		}
		files[rel] = merged
		diffs = append(diffs, export.UnifiedDiff(rel, old, merged))
	}
	return files, diffs, warnings, nil
}

// withDenyRules returns set with the deny list's rules added to its deny list; set is not changed.
func withDenyRules(set rules.Set, deny []denylist.Entry) rules.Set {
	set.Deny = slices.Clone(set.Deny)
	for _, e := range deny {
		set.Deny = append(set.Deny, e.Rule)
	}
	return set
}

// maskedDiff diffs before and after with every secret env value masked on both sides, so neither a
// rotated ingest token nor another company secret (proxy credentials) reaches diff.patch. Both
// sides are re-encoded, so the diff shows content changes, not the reformatting of a hand-written
// company file.
func maskedDiff(path string, before, after []byte) (string, error) {
	oldMasked, err := export.MaskEnvSecrets(before)
	if err != nil {
		return "", fmt.Errorf("render settings: %w", err)
	}
	newMasked, err := export.MaskEnvSecrets(after)
	if err != nil {
		return "", fmt.Errorf("render settings: %w", err)
	}
	return export.UnifiedDiff(path, oldMasked, newMasked), nil
}

// writeAndRecord writes files into a new export folder and records it with their content hash.
// If recording fails, the folder is removed: an unrecorded export would be invisible to the
// next export's human-removed check.
func writeAndRecord(ctx context.Context, st *store.Store, outDir string, rec store.ExportRecord, files map[string][]byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("write export: %w", err)
	}
	dir, err := writeExport(outDir, rec.CreatedAt, files)
	if err != nil {
		return "", err
	}
	rec.ContentSHA = contentSHA(files)
	if err := st.SaveExport(ctx, rec); err != nil {
		err = fmt.Errorf("record export: %w", err)
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			return "", errors.Join(err, exportError(rmErr))
		}
		return "", err
	}
	return dir, nil
}

// repoOutPath maps "host/owner/name" to "repos/host/owner/name/.claude/settings.json". It refuses
// any segment that could escape the output directory or hide or reorder text in a file name or
// diff header (non-graphic, bidi and format runes). Errors never carry the repo.
func repoOutPath(repo string) (string, error) {
	segments := strings.Split(repo, "/")
	if len(segments) < 3 {
		return "", errors.New("repo out path: not a host/owner/name path")
	}
	for _, s := range segments {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `\:`) ||
			strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsGraphic(r) || unicode.IsSpace(r) }) {
			return "", errors.New("repo out path: unsafe path segment")
		}
	}
	return "repos/" + repo + "/.claude/settings.json", nil
}

// readCompanyFile reads --company-file; nil without one. The operator names the file, so a
// symlink to it is followed (a Kubernetes ConfigMap mount is one); it must still be a regular
// file of at most 1 MiB. LoadExisting, which reads the same file first, does not follow a
// symlink, so Export still refuses a symlinked company file today.
func readCompanyFile(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	data, err := readFollowingSymlinks(path)
	if err != nil {
		return nil, fmt.Errorf("company file: %w", err)
	}
	return data, nil
}

// readRepoSettings reads <checkout>/.claude/settings.json; nil when it or .claude is missing.
// Both are repo-controlled, so readCheckoutSettings refuses a .claude that is not a real
// directory and a settings file that is a symlink, FIFO or device, never following or opening
// them: the content is copied into the export, so it must be this checkout's own file.
func readRepoSettings(checkout string) ([]byte, error) {
	data, err := readCheckoutSettings(checkout)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// readIngestToken reads --ingest-token-file, trimmed; "" without one. Like the company file it
// is operator-owned, so a symlink to it is followed.
func readIngestToken(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := readFollowingSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("ingest token file: %w", err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", ErrEmptyIngestToken
	}
	return token, nil
}

// minMaskedTokenLength is the shortest token maskToken replaces. Generated tokens are far
// longer; replacing a shorter one would rewrite unrelated text that merely contains it.
const minMaskedTokenLength = 16

// maskToken keeps the ingest token out of diff.patch, which reviewers paste into PRs and chats.
// It is a second layer behind maskedDiff, which already masks every secret env value, so a
// token shorter than minMaskedTokenLength is left to that layer.
func maskToken(diff, token string) string {
	if len(token) < minMaskedTokenLength {
		return diff
	}
	return strings.ReplaceAll(diff, token, "***")
}
