//go:build !windows

package main

import (
	"os"
	"syscall"
)

// execClaude replaces the process with `claude --resume <id>` started in cwd.
func execClaude(bin, cwd, id string) error {
	if err := os.Chdir(cwd); err != nil {
		return err
	}
	return syscall.Exec(bin, []string{"claude", "--resume", id}, os.Environ())
}
