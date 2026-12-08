// Command dwarpal learns least-privilege Claude Code permission rules from telemetry.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(code(run(context.Background(), os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr)))
}

// run executes one CLI invocation. It writes the error, if any, to stderr and returns it.
func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) error {
	root := newRootCmd(getenv, stdin, stdout, stderr)
	root.SetArgs(args)
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(stderr, "dwarpal: %v\n", err)
		return err
	}
	return nil
}

// code maps a run error to the process exit code.
func code(err error) int {
	if err != nil {
		return 1
	}
	return 0
}
