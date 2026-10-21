package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"cc-resume/internal/safeio"
)

// ErrLocked is returned by TryLock while another cc-resume holds the write
// lock.
var ErrLocked = errors.New("another cc-resume is writing; try again when it is done")

// ErrNoLock is returned by TryLock when there is no lock file to take, or the
// file cannot be created or kept in place.
var ErrNoLock = errors.New("cannot create the write lock")

// lockName is the lock file inside the Claude directory; it is tiny, empty and
// shared by every process that writes to that directory.
const lockName = ".cc-resume.lock"

// maxLockTries bounds the retries when the lock file is replaced between
// opening and locking it.
const maxLockTries = 3

// LockPath is the lock file of a Claude directory, or "" for an empty
// directory name.
func LockPath(claudeDir string) string {
	if claudeDir == "" {
		return ""
	}
	return filepath.Join(claudeDir, lockName)
}

// Lock is the advisory lock that every destructive action holds: deleting
// sessions, memories or orphans, redacting and renaming. The operating system
// drops it when the process ends.
type Lock struct {
	f     *os.File
	swept int // leftover redaction temporaries removed when the lock was taken
}

// TryLock takes the lock on path (created with mode 0600) without waiting and
// returns ErrLocked when another process holds it. An empty path is
// ErrNoLock: a destructive action never runs unlocked. After locking, the
// file must still be the one at path, so a lock file that was deleted or
// replaced meanwhile is retried and finally refused. The holder of the lock
// file of a Claude directory removes the abandoned redaction temporaries first
// (Lock.Swept).
func TryLock(path string) (*Lock, error) { return tryLock(path, true) }

// tryLock is TryLock; with sweep set, the holder of a fresh lock first removes
// the temporary files an interrupted redaction left in the Claude directory.
func tryLock(path string, sweep bool) (*Lock, error) {
	if path == "" {
		return nil, ErrNoLock
	}
	for range maxLockTries {
		f, err := openLockFile(path)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoLock, err)
		}
		if afterLockOpen != nil {
			afterLockOpen()
		}
		if err := lockFile(f); err != nil {
			f.Close()
			if errors.Is(err, errWouldBlock) {
				return nil, ErrLocked
			}
			return nil, fmt.Errorf("%w: %w", ErrNoLock, err)
		}
		held, herr := f.Stat()
		cur, cerr := os.Stat(path)
		if herr == nil && cerr == nil && os.SameFile(held, cur) {
			l := &Lock{f: f}
			if sweep {
				l.swept = sweepOnLock(path)
			}
			return l, nil
		}
		unlockFile(f)
		f.Close()
	}
	return nil, fmt.Errorf("%w: the lock file keeps being replaced", ErrNoLock)
}

// openLockFile opens the lock file, creating it with mode 0600 when it is
// missing; an existing one must be a regular file, never a symlink or a FIFO.
func openLockFile(path string) (*os.File, error) {
	f, err := safeio.OpenRegularFile(path, os.O_RDWR)
	if errors.Is(err, fs.ErrNotExist) {
		f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			return safeio.OpenRegularFile(path, os.O_RDWR)
		}
	}
	return f, err
}

// Release drops the lock; it may be called on a nil Lock and more than once.
func (l *Lock) Release() {
	if l == nil || l.f == nil {
		return
	}
	unlockFile(l.f)
	l.f.Close()
	l.f = nil
}

// afterLockOpen, when set, runs after the lock file was opened and before it is
// locked; tests use it to replace the file at that point.
var afterLockOpen func()

var errWouldBlock = errors.New("lock is held")
