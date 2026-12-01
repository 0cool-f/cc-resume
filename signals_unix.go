//go:build !windows

package main

import (
	"os"
	"syscall"
)

// stopSignals are the signals that ask the program to finish its current
// write and exit.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// signalExitCode is the conventional shell exit code of a process stopped by
// sig: 128 plus the signal number.
func signalExitCode(sig os.Signal) int {
	switch sig {
	case syscall.SIGTERM:
		return 143
	case syscall.SIGHUP:
		return 129
	}
	return 130
}
