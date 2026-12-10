package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestAskYesNo(t *testing.T) {
	for answer, want := range map[string]error{"y\n": nil, "YES\n": nil, "n\n": errNotConfirmed, "\n": errNotConfirmed, "": errNotConfirmed, "yep\n": errNotConfirmed} {
		if err := askYesNo(strings.NewReader(answer), io.Discard, "Write?"); !errors.Is(err, want) {
			t.Errorf("answer %q: err = %v, want %v", answer, err, want)
		}
	}
}

func TestConfirmNeedsYesWithoutTerminal(t *testing.T) {
	if err := confirm(strings.NewReader("y\n"), io.Discard, false, "Write?"); !errors.Is(err, errConfirmationRequired) {
		t.Fatalf("non-terminal stdin: err = %v, want errConfirmationRequired", err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	if isTerminal(r) {
		t.Fatal("a pipe is not a terminal")
	}
	if err := confirm(r, io.Discard, true, "Write?"); err != nil {
		t.Fatalf("--yes: %v", err)
	}
}
