//go:build windows

package main

import (
	"os"
	"os/signal"
)

// execClaude runs `claude --resume <id>` in cwd as a child that shares the
// console and exits with its exit code, because Windows cannot replace a
// process image. Ctrl+C is left to the child, so cc-resume ignores it meanwhile.
func execClaude(bin, cwd, id string) error {
	signal.Ignore(os.Interrupt)
	code, err := runChild(bin, cwd, id, os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		return err
	}
	os.Exit(code)
	return nil
}
