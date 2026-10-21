//go:build !windows

package main

import (
	"os"
	"syscall"
)

// stopSignals are the signals that ask the program to finish its current
// write and exit.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
