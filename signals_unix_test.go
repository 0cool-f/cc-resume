//go:build !windows

package main

import (
	"os"
	"syscall"
	"testing"
)

func TestSignalExitCode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		sig  os.Signal
		want int
	}{
		{os.Interrupt, 130},
		{syscall.SIGTERM, 143},
		{syscall.SIGHUP, 129},
	}
	for _, c := range cases {
		if got := signalExitCode(c.sig); got != c.want {
			t.Errorf("signalExitCode(%v) = %d, want %d", c.sig, got, c.want)
		}
	}
}
