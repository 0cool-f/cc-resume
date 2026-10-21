//go:build !windows

package store

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// within fails the test when f does not return in time; a goroutine stuck on
// a FIFO is abandoned.
func finishesIn(t *testing.T, what string, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %v", what, d)
	}
}

func TestScanSkipsFIFOTranscript(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("real"))
	fifo := filepath.Join(dir, "projects", "-p", idNext+".jsonl")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skip(err)
	}
	var list []Session
	finishesIn(t, "Scan", 5*time.Second, func() { list, _ = Scan(Options{ClaudeDir: dir}) })
	if len(list) != 1 || list[0].ID != idParent {
		t.Errorf("sessions = %+v", list)
	}
}

func TestReadLinesRefusesSpecialFiles(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "x.jsonl")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skip(err)
	}
	finishesIn(t, "ReadLines on a FIFO", 5*time.Second, func() {
		if err := ReadLines(fifo, func([]byte) bool { return true }); err == nil {
			t.Error("a FIFO was read")
		}
	})
	zero := filepath.Join(dir, "z.jsonl")
	if err := os.Symlink("/dev/zero", zero); err != nil {
		t.Skip(err)
	}
	finishesIn(t, "ReadLines on a link to /dev/zero", 5*time.Second, func() {
		if err := ReadLines(zero, func([]byte) bool { return true }); err == nil {
			t.Error("a symlink was followed")
		}
	})
}

func TestScanIgnoresSymlinkToDevZero(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("real"))
	if err := os.Symlink("/dev/zero", filepath.Join(dir, "projects", "-p", idNext+".jsonl")); err != nil {
		t.Skip(err)
	}
	var list []Session
	finishesIn(t, "Scan", 5*time.Second, func() { list, _ = Scan(Options{ClaudeDir: dir}) })
	if len(list) != 1 {
		t.Errorf("sessions = %+v", list)
	}
}

func TestSecretFilesSkipSpecialSubagentFiles(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("real"))
	sub := filepath.Join(filepath.Dir(path), idParent, "subagents")
	os.MkdirAll(sub, 0o755)
	if err := syscall.Mkfifo(filepath.Join(sub, "agent-f.jsonl"), 0o644); err != nil {
		t.Skip(err)
	}
	os.Symlink("/dev/zero", filepath.Join(sub, "agent-z.jsonl"))
	s := scan(t, dir)[idParent]
	for _, f := range listSecretFiles(s) {
		if filepath.Base(f.path) == "agent-f.jsonl" || filepath.Base(f.path) == "agent-z.jsonl" {
			t.Errorf("special file listed: %s", f.path)
		}
	}
	finishesIn(t, "ScanSecrets", 5*time.Second, func() {
		ScanSecrets(t.Context(), []Session{s}, SecretOptions{}, func(SecretEvent) {})
	})
	if _, err := Refresh(dir, s, []Session{s}); err != nil {
		t.Errorf("Refresh: %v", err)
	}
}

func mkfifo(t *testing.T, path string) {
	t.Helper()
	os.Remove(path)
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Skip(err)
	}
}

func TestScanDoesNotBlockOnFIFOTitleFile(t *testing.T) {
	dir := copyTree(t)
	mkfifo(t, filepath.Join(dir, "projects", "-tmp-demo", idD, "custom-title.json"))
	finishesIn(t, "Scan", 5*time.Second, func() { Scan(Options{ClaudeDir: dir}) })
}

func TestLiveSessionsDoNotBlockOnFIFO(t *testing.T) {
	dir := copyTree(t)
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	mkfifo(t, filepath.Join(dir, "sessions", "1.json"))
	finishesIn(t, "LiveSessions", 5*time.Second, func() { LiveSessions(dir) })
}

func TestListSubagentsDoesNotBlockOnFIFOMeta(t *testing.T) {
	dir := copyTree(t)
	all := scan(t, dir)
	mkfifo(t, filepath.Join(dir, "projects", "-tmp-demo", idD, "subagents", "agent-1.meta.json"))
	finishesIn(t, "ListSubagents", 5*time.Second, func() { ListSubagents(all[idD]) })
}

func TestPlanDeleteAndOrphansDoNotBlockOnFIFOTeamConfig(t *testing.T) {
	dir := copyTree(t)
	all := scan(t, dir)
	var list []Session
	for _, s := range all {
		list = append(list, s)
	}
	mkfifo(t, filepath.Join(dir, "teams", "session-dddddddd", "config.json"))
	finishesIn(t, "PlanDelete", 5*time.Second, func() { PlanDelete(dir, all[idD], list) })
	finishesIn(t, "ScanOrphans", 5*time.Second, func() { ScanOrphans(dir) })
}

func TestPlanMemoryDeleteDoesNotBlockOnFIFOIndex(t *testing.T) {
	dir := copyTree(t)
	m := scanMems(t, dir)
	mkfifo(t, filepath.Join(dir, "projects", "-tmp-demo", "memory", IndexFile))
	finishesIn(t, "PlanMemoryDelete", 5*time.Second, func() {
		PlanMemoryDelete(dir, []Memory{m["-tmp-demo/user_role.md"]})
	})
	finishesIn(t, "ScanMemories", 5*time.Second, func() { scanMems(t, dir) })
}

func TestTryLockRefusesAFIFOOrSymlinkInPlaceOfTheLockFile(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo.lock")
	mkfifo(t, fifo)
	finishesIn(t, "TryLock on a FIFO", 5*time.Second, func() {
		if l, err := TryLock(fifo); err == nil {
			l.Release()
			t.Error("a FIFO was taken as the lock file")
		}
	})
	target := filepath.Join(dir, "target")
	os.WriteFile(target, nil, 0o600)
	link := filepath.Join(dir, "link.lock")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if l, err := TryLock(link); err == nil {
		l.Release()
		t.Error("a symlink was followed as the lock file")
	}
}
