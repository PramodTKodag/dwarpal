package main

import (
	"fmt"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// Set at release time with:
// -ldflags "-X main.version=… -X main.commit=… -X main.date=…"
var (
	version = "dev"
	commit  = ""
	date    = ""
)

func newVersionCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the dwarpal version",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			info, ok := debug.ReadBuildInfo()
			fmt.Fprintln(g.stdout, versionLine(version, commit, date, info, ok))
			return nil
		},
	}
}

// versionLine renders "dwarpal <version> (<commit>, <date>)". Values set by -ldflags win;
// otherwise it falls back to the module version, vcs.revision and vcs.time from build info.
func versionLine(v, c, d string, info *debug.BuildInfo, ok bool) string {
	if ok && info != nil {
		if v == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision" && c == "":
				c = s.Value
			case s.Key == "vcs.time" && d == "":
				d = s.Value
			}
		}
	}
	if c == "" {
		c = "unknown"
	}
	if d == "" {
		d = "unknown"
	}
	return fmt.Sprintf("dwarpal %s (%s, %s)", v, c, d)
}
