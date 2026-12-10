package archtest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/PramodTKodag/dwarpal"

// kind is a package's role in the functional core / imperative shell split (ADR 0017).
type kind string

const (
	core     kind = "core"     // pure: no I/O, no clock, no randomness
	shell    kind = "shell"    // effects live here
	testOnly kind = "testonly" // test helpers with no runtime code
)

// boundary declares what one package may import. Internal imports are listed by short name
// ("toolcall"); external imports by module path prefix.
type boundary struct {
	kind     kind
	internal []string
	external []string
	stdlib   []string // restricted standard-library packages this package may use
}

// table is the full dependency table from docs/design.md section 10 and the shared contracts,
// including packages later plans add. Every package in the module must appear here.
var table = map[string]boundary{
	// pure core
	"internal/toolcall":    {kind: core},
	"internal/repopath":    {kind: core},
	"internal/bashcmd":     {kind: core, external: []string{"mvdan.cc/sh/v3/syntax"}},
	"internal/rules":       {kind: core, internal: []string{"bashcmd", "toolcall"}},
	"internal/redact":      {kind: core, internal: []string{"toolcall"}},
	"internal/denylist":    {kind: core, internal: []string{"rules"}, external: []string{"go.yaml.in/yaml/v3"}},
	"internal/learn":       {kind: core, internal: []string{"rules", "bashcmd", "toolcall", "denylist"}},
	"internal/replay":      {kind: core, internal: []string{"rules", "toolcall"}},
	"internal/export":      {kind: core, internal: []string{"rules", "learn", "replay", "denylist"}, external: []string{"github.com/aymanbagabas/go-udiff"}},
	"internal/clientsetup": {kind: core, internal: []string{"export"}},
	// shell
	"internal/config":  {kind: shell, external: []string{"go.yaml.in/yaml/v3"}},
	"internal/service": {kind: shell},
	"internal/store": {kind: shell, internal: []string{"toolcall", "learn", "rules"},
		external: []string{"modernc.org/sqlite", "github.com/pressly/goose/v3"},
		stdlib:   []string{"database/sql"}},
	"internal/ingest": {kind: shell, internal: []string{"config", "store", "redact", "repopath", "toolcall"},
		external: []string{"go.opentelemetry.io/proto/otlp/common/v1", "go.opentelemetry.io/proto/otlp/logs/v1",
			"go.opentelemetry.io/proto/otlp/resource/v1", "google.golang.org/protobuf"},
		stdlib: []string{"net/http"}},
	"internal/jobs": {kind: shell,
		internal: []string{"config", "store", "toolcall", "rules", "denylist", "learn", "replay", "export"},
		external: []string{"github.com/gofrs/flock"},
		stdlib:   []string{"os/exec"}},
	"cmd/dwarpal": {kind: shell,
		internal: []string{"config", "store", "ingest", "jobs", "service", "clientsetup", "toolcall", "rules", "learn", "replay", "export"},
		external: []string{"github.com/spf13/cobra"},
		stdlib:   []string{"net/http"}},
	// test-only
	"internal/archtest": {kind: testOnly},
}

// coreBannedStdlib lists standard-library packages that do I/O, read the clock source of
// truth, or produce randomness. Core packages receive these effects as values instead.
var coreBannedStdlib = []string{
	"os", "os/exec", "os/signal", "os/user", "io/ioutil", "path/filepath", "syscall",
	"net", "net/http", "net/rpc", "net/smtp", "crypto/rand", "math/rand", "math/rand/v2",
	"database/sql", "log", "log/slog", "plugin", "unsafe",
}

// restrictedStdlib packages may be imported only by packages that list them in boundary.stdlib.
var restrictedStdlib = map[string]string{
	"database/sql": "only internal/store talks to SQLite",
	"net/http":     "only internal/ingest and cmd/dwarpal serve HTTP",
	"os/exec":      "only internal/jobs runs git",
}

// bannedEverywhere is checked against production and test imports.
var bannedEverywhere = map[string]string{
	"mvdan.cc/sh/v3/interp":           "Dwarpal parses shell and never executes it (ADR 0008); use mvdan.cc/sh/v3/syntax",
	"mvdan.cc/sh/v3/expand":           "expansion evaluates the environment; Dwarpal only parses (ADR 0008)",
	"github.com/mattn/go-sqlite3":     "cgo SQLite is banned (ADRs 0004, 0005); use modernc.org/sqlite",
	"github.com/marcboeker/go-duckdb": "DuckDB needs cgo and an ADR (ADR 0005 upgrade triggers)",
}

type goPackage struct {
	ImportPath   string
	Standard     bool
	Imports      []string
	TestImports  []string
	XTestImports []string
}

func listPackages(t *testing.T) []goPackage {
	t.Helper()
	cmd := exec.Command("go", "list", "-json", module+"/...")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	var pkgs []goPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("decode go list output: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	if len(pkgs) == 0 {
		t.Fatal("go list returned no packages")
	}
	return pkgs
}

func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

func hasPrefixPath(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func TestEveryPackageIsDeclared(t *testing.T) {
	for _, p := range listPackages(t) {
		rel := strings.TrimPrefix(p.ImportPath, module+"/")
		if _, ok := table[rel]; !ok {
			t.Errorf("%s is not in the archtest table. Decide whether it is core (pure) or shell (effects), "+
				"then ask the owner to add it to internal/archtest/archtest_test.go; do not add it yourself.", rel)
		}
	}
}

func TestImportBoundaries(t *testing.T) {
	for _, p := range listPackages(t) {
		rel := strings.TrimPrefix(p.ImportPath, module+"/")
		b, ok := table[rel]
		if !ok {
			continue // reported by TestEveryPackageIsDeclared
		}
		for _, imp := range p.Imports {
			if msg := checkImport(rel, b, imp); msg != "" {
				t.Error(msg)
			}
		}
		for _, imp := range slices.Concat(p.Imports, p.TestImports, p.XTestImports) {
			for banned, why := range bannedEverywhere {
				if hasPrefixPath(imp, banned) {
					t.Errorf("%s imports %s: %s", rel, imp, why)
				}
			}
		}
	}
}

// checkImport returns a remediation message when rel may not import imp, or "".
func checkImport(rel string, b boundary, imp string) string {
	switch {
	case strings.HasPrefix(imp, module+"/internal/"):
		name := strings.TrimPrefix(imp, module+"/internal/")
		if !slices.Contains(b.internal, name) {
			if b.kind == core {
				return rel + " may not import internal/" + name + ". Core packages depend only on the core packages in docs/design.md section 10; " +
					"pass data in as values (for history, an iter.Seq2 built by internal/jobs)."
			}
			return rel + " may not import internal/" + name + ". If the dependency is right, it needs a design.md section 10 change reviewed by the owner."
		}
	case isStdlib(imp):
		if b.kind == core && slices.Contains(coreBannedStdlib, imp) {
			return rel + " is a pure core package and may not import " + imp + ". Move the effect to a shell package " +
				"(config, store, ingest, jobs, cmd) and pass the value in."
		}
		if why, restricted := restrictedStdlib[imp]; restricted && !slices.Contains(b.stdlib, imp) {
			return rel + " may not import " + imp + ": " + why + "."
		}
	default:
		for _, allowed := range b.external {
			if hasPrefixPath(imp, allowed) {
				return ""
			}
		}
		return rel + " may not import " + imp + ". Third-party modules need an ADR and an owner-approved archtest table entry."
	}
	return ""
}

// TestADREnforcedByPathsExist checks that the first `code` reference of every bullet under an
// ADR's "## Enforced by" heading names a file or directory that exists.
func TestADREnforcedByPathsExist(t *testing.T) {
	root := filepath.Join("..", "..")
	adrs, err := filepath.Glob(filepath.Join(root, "docs", "adr", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(adrs) == 0 {
		t.Fatal("no ADRs found under docs/adr")
	}
	codeRef := regexp.MustCompile("`([^`]+)`")
	for _, adr := range adrs {
		f, err := os.Open(adr)
		if err != nil {
			t.Fatal(err)
		}
		inSection := false
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "## ") {
				inSection = strings.TrimSpace(line) == "## Enforced by"
				continue
			}
			if !inSection || !strings.HasPrefix(line, "- ") {
				continue
			}
			m := codeRef.FindStringSubmatch(line)
			if m == nil {
				t.Errorf("%s: Enforced-by bullet %q names no `path`", filepath.Base(adr), line)
				continue
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(m[1]))); err != nil {
				t.Errorf("%s: Enforced-by path %s does not exist; fix the ADR or restore the check", filepath.Base(adr), m[1])
			}
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
}
