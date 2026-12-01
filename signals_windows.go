//go:build windows

package main

import "os"

// stopSignals are the signals that ask the program to finish its current
// write and exit; Windows delivers only the interrupt.
var stopSignals = []os.Signal{os.Interrupt}

// signalExitCode is the exit code of a process stopped by the interrupt.
func signalExitCode(os.Signal) int { return 130 }
