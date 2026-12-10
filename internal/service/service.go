// Package service writes the per-user unit that keeps `dwarpal serve` running: a macOS
// LaunchAgent or a Linux systemd --user unit. It never starts, stops or enables anything and runs
// no process; the user runs the printed command. Units hold no secrets.
package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Label is the launchd label of the LaunchAgent.
const Label = "io.github.pramodtkodag.dwarpal"

const systemdUnitName = "dwarpal.service"

var (
	ErrUnsupportedOS = errors.New("service install supports macOS and Linux only")
	ErrStillEnabled  = errors.New("the systemd user unit is still enabled; disable it first")
	ErrNotInstalled  = errors.New("no dwarpal service unit is installed")
	ErrNoHome        = errors.New("HOME is not an absolute path")
	ErrUnitSymlink   = errors.New("the unit path is a symlink; replace it with a regular file or remove it")
)

// Spec are the inputs of a unit. Paths are absolute.
type Spec struct {
	GOOS          string
	Home          string
	XDGConfigHome string
	UID           int
	Executable    string
	ConfigPath    string
}

// Unit is a per-user service definition and the commands that turn it on and off.
type Unit struct {
	Path           string
	Content        []byte
	EnableCommand  string
	DisableCommand string
	enabledLink    string // systemd: present while the unit is enabled
}

// New builds the unit for s.GOOS.
func New(s Spec) (Unit, error) {
	switch s.GOOS {
	case "darwin":
		if !filepath.IsAbs(s.Home) {
			return Unit{}, ErrNoHome
		}
		path := filepath.Join(s.Home, "Library", "LaunchAgents", Label+".plist")
		gui := "gui/" + strconv.Itoa(s.UID)
		return Unit{
			Path:           path,
			Content:        launchAgent(s),
			EnableCommand:  "launchctl bootstrap " + gui + " " + shellQuote(path),
			DisableCommand: "launchctl bootout " + gui + "/" + Label,
		}, nil
	case "linux":
		if !filepath.IsAbs(s.Home) {
			return Unit{}, ErrNoHome
		}
		base := filepath.Join(s.Home, ".config")
		if filepath.IsAbs(s.XDGConfigHome) {
			base = s.XDGConfigHome
		}
		dir := filepath.Join(base, "systemd", "user")
		return Unit{
			Path:           filepath.Join(dir, systemdUnitName),
			Content:        systemdUnit(s),
			EnableCommand:  "systemctl --user enable --now " + systemdUnitName,
			DisableCommand: "systemctl --user disable --now " + systemdUnitName,
			enabledLink:    filepath.Join(dir, "default.target.wants", systemdUnitName),
		}, nil
	default:
		return Unit{}, ErrUnsupportedOS
	}
}

func launchAgent(s Spec) []byte {
	var b bytes.Buffer
	str := func(v string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(v)) // writing to a bytes.Buffer cannot fail
		return "<string>" + e.String() + "</string>"
	}
	logPath := filepath.Join(s.Home, "Library", "Logs", "dwarpal.log")
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	%s
	<key>ProgramArguments</key>
	<array>
		%s
		%s
		%s
		%s
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ProcessType</key>
	%s
	<key>StandardErrorPath</key>
	%s
</dict>
</plist>
`, str(Label), str(s.Executable), str("serve"), str("--config"), str(s.ConfigPath), str("Background"), str(logPath))
	return b.Bytes()
}

func systemdUnit(s Spec) []byte {
	return fmt.Appendf(nil, `[Unit]
Description=Dwarpal telemetry receiver (loopback)
Documentation=https://github.com/PramodTKodag/dwarpal

[Service]
ExecStart=%s serve --config %s
Restart=on-failure

[Install]
WantedBy=default.target
`, systemdQuote(s.Executable), systemdQuote(s.ConfigPath))
}

// systemdQuote double-quotes a word for ExecStart. It escapes backslash and quote, specifiers (%)
// and variables ($), and writes every control byte as a C escape (\xHH), which systemd decodes
// inside quotes; so a newline in a path cannot end the ExecStart line.
func systemdQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\\' || c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '%':
			b.WriteString("%%")
		case c == '$':
			b.WriteString("$$")
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// unitFileError drops the path an *fs.PathError carries and keeps its cause, so errors never
// name a path (same pattern as jobs.exportError).
func unitFileError(op string, err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = fmt.Errorf("%s: %w", pathErr.Op, pathErr.Err)
	}
	return fmt.Errorf("%s: unit file: %w", op, err)
}

// Install writes the unit file (0644; it holds no secrets). It reports false when the file
// already has this content. A symlink at the unit path is refused: writing through it would
// change a file elsewhere, and replacing it would break the user's link.
func Install(u Unit) (changed bool, err error) {
	if info, err := os.Lstat(u.Path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return false, ErrUnitSymlink
	}
	if old, err := os.ReadFile(u.Path); err == nil && bytes.Equal(old, u.Content) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(u.Path), 0o700); err != nil {
		return false, unitFileError("service install", err)
	}
	if err := os.WriteFile(u.Path, u.Content, 0o644); err != nil { //nolint:gosec // G306: a unit file holds no secrets and the service manager reads it
		return false, unitFileError("service install", err)
	}
	return true, nil
}

// Uninstall removes the unit file. A systemd unit that is still enabled is refused, because
// systemctl cannot disable a unit whose file is gone.
func Uninstall(u Unit) error {
	if u.enabledLink != "" {
		if _, err := os.Lstat(u.enabledLink); err == nil {
			return ErrStillEnabled
		}
	}
	if err := os.Remove(u.Path); errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	} else if err != nil {
		return unitFileError("service uninstall", err)
	}
	return nil
}
