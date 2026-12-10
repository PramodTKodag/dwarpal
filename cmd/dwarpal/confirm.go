package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

var (
	errConfirmationRequired = errors.New("stdin is not a terminal; re-run with --yes to write without a prompt")
	errNotConfirmed         = errors.New("not confirmed; nothing written")
)

// confirm returns nil when the user agreed: --yes, or "y"/"yes" typed on a terminal. Without a
// terminal and without --yes it refuses, so a script never writes by accident.
func confirm(in io.Reader, prompt io.Writer, yes bool, question string) error {
	if yes {
		return nil
	}
	if !isTerminal(in) {
		return errConfirmationRequired
	}
	return askYesNo(in, prompt, question)
}

func askYesNo(in io.Reader, prompt io.Writer, question string) error {
	fmt.Fprintf(prompt, "%s [y/N] ", question)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read answer: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	default:
		return errNotConfirmed
	}
}

// isTerminal reports whether r is a character device such as a terminal.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
