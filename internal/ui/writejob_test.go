package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// startRedactJob opens the redaction dialog on the secret session and
// confirms it; the returned model has the write job running, and the command
// delivers the job's messages.
func startRedactJob(t *testing.T, mod func(*Config)) (Model, tea.Cmd, string) {
	t.Helper()
	h, _, _, dir := newRedactHarness(t, mod)
	m := *h.model()
	m, _ = step(m, keyMsg("x"))
	m, cmd := step(m, keyMsg("y"))
	if m.mode != modeNormal || !m.redRun.running || m.job == nil {
		t.Fatalf("the redaction did not start: mode %v, message %q", m.mode, m.message)
	}
	return m, cmd, dir
}

// finishJob delivers the messages of a started redaction until it ends and
// reports whether the program asked to quit.
func finishJob(t *testing.T, m Model, cmd tea.Cmd) (Model, bool) {
	t.Helper()
	quit := false
	for range 10000 {
		var rm *redactMsg
		for _, msg := range cmdMsgsWithin(cmd, jobMsgWait) {
			switch msg := msg.(type) {
			case tea.QuitMsg:
				quit = true
			case redactMsg:
				rm = &msg
			}
		}
		if rm == nil {
			return m, quit
		}
		m, cmd = step(m, *rm)
		if rm.final != nil {
			for _, msg := range cmdMsgs(cmd) {
				if _, ok := msg.(tea.QuitMsg); ok {
					quit = true
				}
			}
			return m, quit
		}
	}
	t.Fatal("the redaction never finished")
	return m, quit
}

func quits(c tea.Cmd) bool { return hasMsg[tea.QuitMsg](cmdMsgs(c)) }

func TestQuitAndResumeKeysWaitForARunningWrite(t *testing.T) {
	t.Parallel()
	m, cmd, _ := startRedactJob(t, nil)
	for _, k := range []string{"q", "enter", "o", "ctrl+c"} {
		n, c := step(m, keyMsg(k))
		if n.quit || n.Resume != nil || quits(c) {
			t.Errorf("%s ended the program during a write", k)
		}
		if n.message != writeBusy || n.notice != noticeInfo {
			t.Errorf("%s: message %q", k, n.message)
		}
	}
	finishJob(t, m, cmd)
}

func TestSecondCtrlCAbortsAfterTheCurrentFileAndQuits(t *testing.T) {
	t.Parallel()
	m, cmd, dir := startRedactJob(t, nil)
	m, _ = step(m, keyMsg("ctrl+c"))
	if m.job.ctx.Err() != nil {
		t.Fatal("the first ctrl+c cancelled the job")
	}
	m, c := step(m, keyMsg("ctrl+c"))
	if !(m.job.ctx.Err() != nil) || !m.quitAfter || quits(c) {
		t.Fatalf("second ctrl+c: cancel %v, quitAfter %v", (m.job.ctx.Err() != nil), m.quitAfter)
	}
	m, quit := finishJob(t, m, cmd)
	if !quit || m.job != nil {
		t.Errorf("after the job: quit %v, job %v", quit, m.job)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "projects", "*", "*", "*", ".cc-resume-redact-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestCtrlCConfirmationExpiresAfterTwoSeconds(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	m, cmd, _ := startRedactJob(t, func(c *Config) { c.Now = func() time.Time { return now } })
	m, _ = step(m, keyMsg("ctrl+c"))
	now = now.Add(3 * time.Second)
	m, _ = step(m, keyMsg("ctrl+c"))
	if m.job.ctx.Err() != nil {
		t.Fatal("a ctrl+c after the window cancelled the job")
	}
	now = now.Add(time.Second)
	m, _ = step(m, keyMsg("ctrl+c"))
	if !(m.job.ctx.Err() != nil) {
		t.Error("two ctrl+c within the window did not cancel")
	}
	finishJob(t, m, cmd)
}

func TestWriteKeysAreRefusedWhileAWriteRuns(t *testing.T) {
	t.Parallel()
	m, cmd, _ := startRedactJob(t, nil)
	for _, k := range []string{"d", "x", "R", "e", "ctrl+r"} {
		n, _ := step(m, keyMsg(k))
		if n.mode != modeNormal || n.message != writeBusy || n.rescanning {
			t.Errorf("%s: mode %v, message %q", k, n.mode, n.message)
		}
	}
	n, _ := step(m, keyMsg("2"))
	n, _ = step(n, keyMsg("d"))
	if n.mode != modeNormal || n.message != writeBusy {
		t.Errorf("memory delete: mode %v, message %q", n.mode, n.message)
	}
	n, _ = step(m, keyMsg("3"))
	n, _ = step(n, keyMsg("d"))
	if n.mode != modeNormal || n.message != writeBusy {
		t.Errorf("orphan delete: mode %v, message %q", n.mode, n.message)
	}
	m, _ = finishJob(t, m, cmd)
	if m.job != nil {
		t.Error("the job slot was not released")
	}
	if n, _ := step(m, keyMsg("e")); n.mode != modeExport {
		t.Errorf("export refused after the job: %q", n.message)
	}
}

func TestSignalCancelsTheJobAndQuitsWhenItEnds(t *testing.T) {
	t.Parallel()
	m, cmd, _ := startRedactJob(t, nil)
	m, c := step(m, signalMsg{})
	if !(m.job.ctx.Err() != nil) || !m.quitAfter || quits(c) {
		t.Fatalf("signal during a write: cancel %v, quitAfter %v", (m.job.ctx.Err() != nil), m.quitAfter)
	}
	_, quit := finishJob(t, m, cmd)
	if !quit {
		t.Error("the program did not quit once the job ended")
	}
	idle := newHarness(t, copyFixtures(t), 120, 40).model()
	if _, c := step(*idle, signalMsg{}); !quits(c) {
		t.Error("a signal with no write running must quit at once")
	}
}

func TestRedactRefusedWhileRescanning(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newRedactHarness(t, nil)
	m := *h.model()
	m.rescanning = true
	m, _ = step(m, keyMsg("x"))
	if m.mode != modeNormal || !strings.Contains(m.message, "rescan is running") {
		t.Errorf("mode %v, message %q", m.mode, m.message)
	}
}

func holdLock(t *testing.T, path string) *store.Lock {
	t.Helper()
	l, err := store.TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Release)
	return l
}

func TestRedactNeedsTheWriteLock(t *testing.T) {
	t.Parallel()
	lock := filepath.Join(t.TempDir(), "write.lock")
	other := holdLock(t, lock)
	h, v, _, dir := newRedactHarness(t, func(c *Config) { c.LockFile = lock })
	m := *h.model()
	m, _ = step(m, keyMsg("x"))
	if m.mode != modeNormal {
		t.Fatalf("the dialog opened while another process held the lock: mode %v", m.mode)
	}
	if m.redRun.running || m.job != nil || m.message != store.ErrLocked.Error() || m.notice != noticeInfo {
		t.Fatalf("running %v, message %q", m.redRun.running, m.message)
	}
	if !fileHas(t, filepath.Join(dir, "projects", "-tmp-demo", secretSession+".jsonl"), v.aws) {
		t.Error("the file changed without the lock")
	}
	other.Release()
	m, _ = step(m, keyMsg("x"))
	m, cmd := step(m, keyMsg("y"))
	if !m.redRun.running {
		t.Fatalf("the redaction did not start after the lock was released: %q", m.message)
	}
	// The lock is held for the whole job and given back at its end.
	if _, err := store.TryLock(lock); !errors.Is(err, store.ErrLocked) {
		t.Errorf("lock during the job: err = %v", err)
	}
	finishJob(t, m, cmd)
	l, err := store.TryLock(lock)
	if err != nil {
		t.Fatalf("lock after the job: %v", err)
	}
	l.Release()
}

func TestDryRunTakesNoLock(t *testing.T) {
	t.Parallel()
	lock := filepath.Join(t.TempDir(), "write.lock")
	holdLock(t, lock)
	h, _, _, _ := newRedactHarness(t, func(c *Config) { c.LockFile = lock; c.DryRun = true })
	m := *h.model()
	m, _ = step(m, keyMsg("x"))
	m, cmd := step(m, keyMsg("y"))
	if !m.redRun.running {
		t.Fatalf("a dry run was refused: %q", m.message)
	}
	finishJob(t, m, cmd)
}

func lockedHarness(t *testing.T, lock string) *harness {
	t.Helper()
	dir := copyFixtures(t)
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true, LockFile: lock,
		Now: func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) }}, sessions)
	h := &harness{t: t, m: m}
	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	return h
}

func TestDeleteAndRenameFailEarlyWhileTheLockIsHeld(t *testing.T) {
	t.Parallel()
	lock := filepath.Join(t.TempDir(), "write.lock")
	holdLock(t, lock)
	h := lockedHarness(t, lock)
	before := len(h.model().all)
	cur := h.model().current()
	path, title := cur.JSONLPath, cur.Title
	h.press("d")
	m := h.model()
	if m.message != store.ErrLocked.Error() || m.mode != modeNormal || len(m.all) != before || m.job != nil {
		t.Errorf("delete: message %q, mode %v, %d sessions", m.message, m.mode, len(m.all))
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("the session was deleted without the lock")
	}
	h.press("R")
	m = h.model()
	if m.message != store.ErrLocked.Error() || m.mode != modeNormal || m.current().Title != title {
		t.Errorf("rename: message %q, mode %v, title %q", m.message, m.mode, m.current().Title)
	}
}

func TestDeleteAndRenameTakeTheLockAtConfirm(t *testing.T) {
	t.Parallel()
	lock := filepath.Join(t.TempDir(), "write.lock")
	h := lockedHarness(t, lock)
	before := len(h.model().all)
	cur := h.model().current()
	path, title := cur.JSONLPath, cur.Title
	h.press("d")
	if h.model().mode != modeConfirm {
		t.Fatalf("the delete dialog did not open: %q", h.model().message)
	}
	other := holdLock(t, lock) // another process starts writing while the dialog is open
	h.press("y")
	m := h.model()
	if m.message != store.ErrLocked.Error() || len(m.all) != before || m.job != nil {
		t.Errorf("delete: message %q, %d sessions", m.message, len(m.all))
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("the session was deleted without the lock")
	}
	other.Release()
	h.press("R")
	h.typeText("zz")
	holdLock(t, lock)
	h.press("enter")
	m = h.model()
	if m.message != store.ErrLocked.Error() || m.current().Title != title {
		t.Errorf("rename: message %q, title %q", m.message, m.current().Title)
	}
}
