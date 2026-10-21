//go:build !windows

package secrets

import (
	"os/signal"
	"syscall"
	"testing"
)

type fsizeLimit struct {
	t   *testing.T
	old syscall.Rlimit
	max uint64
}

// limitFileSize prepares an RLIMIT_FSIZE of max bytes that apply sets and
// undo lifts; SIGXFSZ is ignored so an oversized write fails with EFBIG.
func limitFileSize(t *testing.T, max uint64) *fsizeLimit {
	t.Helper()
	l := &fsizeLimit{t: t, max: max}
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &l.old); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	t.Cleanup(func() {
		l.undo()
		signal.Reset(syscall.SIGXFSZ)
	})
	return l
}

func (l *fsizeLimit) apply() {
	lim := l.old
	lim.Cur = l.max
	syscall.Setrlimit(syscall.RLIMIT_FSIZE, &lim)
}

func (l *fsizeLimit) undo() { syscall.Setrlimit(syscall.RLIMIT_FSIZE, &l.old) }
