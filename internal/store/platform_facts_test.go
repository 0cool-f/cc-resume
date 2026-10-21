package store

import (
	"os"
	"runtime"
	"testing"
	"time"
)

// TestPlatformProcessFacts logs what this platform reports about processes,
// so a CI run on each OS shows the values the liveness checks rely on; it
// fails only when the current process cannot be described at all.
func TestPlatformProcessFacts(t *testing.T) {
	pid := os.Getpid()
	if !pidAlive(pid) {
		t.Fatalf("%s: pidAlive(self) is false", runtime.GOOS)
	}
	created, ok := procCreated(pid)
	start, sok := procStartOf(pid)
	t.Logf("%s/%s: created=%v (ok %v) procStart=%q (ok %v) pidNamespace=%q", runtime.GOOS, runtime.GOARCH,
		created.Format(time.RFC3339Nano), ok, start, sok, selfPIDNamespace())
	if ok {
		if d := time.Since(created); d < 0 || d > 24*time.Hour {
			t.Errorf("process creation time %v is not plausible", created)
		}
	} else if runtime.GOOS == "linux" || runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Errorf("%s: the creation time of the current process cannot be read", runtime.GOOS)
	}
	if pidAlive(1 << 30) {
		t.Errorf("an unused pid counts as alive")
	}
	// kill(0) and kill(-1) address process groups and every process; a pid
	// file holding such a value must not make a session live.
	for _, pid := range []int{0, -1, -2, 1 << 40} {
		if pidAlive(pid) {
			t.Errorf("pid %d counts as alive", pid)
		}
	}
}
