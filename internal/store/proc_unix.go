//go:build !windows

package store

import (
	"errors"
	"syscall"
)

// pidAlive reports whether a process with pid exists. A pid out of range is
// never alive: kill(0) and kill(-n) would address process groups instead.
func pidAlive(pid int) bool {
	if !pidInRange(pid) {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
