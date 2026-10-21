package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTryLockExcludesASecondHolderUntilReleased(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cc-resume.lock")
	first, err := TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryLock(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock: err = %v", err)
	}
	if got := ErrLocked.Error(); got != "another cc-resume is writing; try again when it is done" {
		t.Errorf("message = %q", got)
	}
	first.Release()
	first.Release() // releasing twice is harmless
	second, err := TryLock(path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	second.Release()
}

func TestTryLockWithoutPathIsRefused(t *testing.T) {
	if _, err := TryLock(""); !errors.Is(err, ErrNoLock) {
		t.Errorf("err = %v", err)
	}
	if LockPath("") != "" {
		t.Error("an empty Claude directory has a lock path")
	}
}

func TestLockLivesInTheClaudeDirectoryWithPrivateMode(t *testing.T) {
	dir := t.TempDir()
	l, err := TryLock(LockPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	st, err := os.Stat(filepath.Join(dir, ".cc-resume.lock"))
	if err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no permission bits
		t.Errorf("lock file: %v %v", st, err)
	}
}

func TestTryLockFailsWhenTheDirectoryIsMissing(t *testing.T) {
	if _, err := TryLock(filepath.Join(t.TempDir(), "absent", ".cc-resume.lock")); !errors.Is(err, ErrNoLock) {
		t.Errorf("err = %v", err)
	}
}

// skipIfOpenFilesCannotBeRemoved skips a test that removes the lock file while
// it is open: Windows refuses that, so the replacement it simulates cannot
// happen there.
func skipIfOpenFilesCannotBeRemoved(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("an open file cannot be removed on Windows")
	}
}

func TestTryLockRetriesWhenTheLockFileIsReplacedBeforeLocking(t *testing.T) {
	skipIfOpenFilesCannotBeRemoved(t)
	p := filepath.Join(t.TempDir(), ".cc-resume.lock")
	calls := 0
	afterLockOpen = func() {
		calls++
		if calls == 1 {
			os.Remove(p) // the file the first attempt opened is no longer the one at the path
		}
	}
	defer func() { afterLockOpen = nil }()
	l, err := TryLock(p)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	defer l.Release()
	if calls != 2 {
		t.Errorf("attempts = %d, want 2", calls)
	}
	if _, err := TryLock(p); !errors.Is(err, ErrLocked) {
		t.Errorf("the lock does not cover the file at the path: %v", err)
	}
}

func TestTryLockGivesUpAfterThreeReplacements(t *testing.T) {
	skipIfOpenFilesCannotBeRemoved(t)
	p := filepath.Join(t.TempDir(), ".cc-resume.lock")
	calls := 0
	afterLockOpen = func() { calls++; os.Remove(p) }
	defer func() { afterLockOpen = nil }()
	if _, err := TryLock(p); !errors.Is(err, ErrNoLock) {
		t.Errorf("err = %v", err)
	}
	if calls != 3 {
		t.Errorf("attempts = %d, want 3", calls)
	}
}
