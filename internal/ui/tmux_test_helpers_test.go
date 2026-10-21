package ui

import (
	"runtime"
	"testing"
)

// needTmux skips a test of the tmux resume on Windows, where `o` is turned off
// on purpose (TestTmuxUnavailableOnWindows covers that behaviour).
func needTmux(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("tmux resume is not offered on Windows")
	}
}
