package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cc-resume/internal/store"
)

// useLock points the CLI at a lock file in a temp dir for one test.
func useLock(t *testing.T) string {
	t.Helper()
	old := lockPath
	lockPath = filepath.Join(t.TempDir(), "write.lock")
	t.Cleanup(func() { lockPath = old })
	return lockPath
}

// stopped is a context whose stop request has already arrived.
func stopped(t *testing.T) context.Context {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errStopSignal)
	return ctx
}

func TestCLIWritesNeedTheWriteLock(t *testing.T) {
	path := useLock(t)
	held, err := store.TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	dir, key := cliDir(t)
	s := scanDir(t, dir)
	if err := redactCLI(t.Context(), dir, s, []string{cliSession}, "", false, true, "", ""); !errors.Is(err, store.ErrLocked) {
		t.Errorf("redact: err = %v", err)
	}
	if err := deleteCLI(t.Context(), dir, s, []string{cliSession}, "", false, true); !errors.Is(err, store.ErrLocked) {
		t.Errorf("delete: err = %v", err)
	}
	if !mainHolds(t, dir, key) {
		t.Error("a file changed without the lock")
	}
	// A dry run writes nothing and so needs no lock.
	if err := redactCLI(t.Context(), dir, s, []string{cliSession}, "", true, false, "", ""); err != nil {
		t.Errorf("dry run: %v", err)
	}
	held.Release()
	if err := redactCLI(t.Context(), dir, s, []string{cliSession}, "", false, true, "", ""); err != nil {
		t.Fatalf("after release: %v", err)
	}
	l, err := store.TryLock(path)
	if err != nil {
		t.Fatalf("the CLI kept the lock: %v", err)
	}
	l.Release()
}

func TestRedactCLIStopsAfterTheCurrentFileOnAStopRequest(t *testing.T) {
	dir, key := cliDir(t)
	err := redactCLI(stopped(t), dir, scanDir(t, dir), []string{cliSession}, "", false, true, "", "")
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Errorf("err = %v", err)
	}
	if !mainHolds(t, dir, key) {
		t.Error("a file was rewritten after the stop request")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*", "*", ".cc-resume-redact-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestDeleteCLIStopsBetweenSessionsOnAStopRequest(t *testing.T) {
	dir, _ := cliDir(t)
	err := deleteCLI(stopped(t), dir, scanDir(t, dir), []string{cliSession}, "", false, true)
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl")); err != nil {
		t.Error("the session was deleted after the stop request")
	}
}
