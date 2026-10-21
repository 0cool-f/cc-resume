package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cc-resume/internal/store"
)

func fakeAWSKey() string { return "AKIA" + "QWERTYUIOPASDFGH" }

func TestRenameUnderDryRunWritesNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.setDryRun()
	s := *h.model().current()
	before, _ := os.ReadFile(s.JSONLPath)
	h.press("R")
	h.typeText("zzz new title")
	h.press("enter")
	after, _ := os.ReadFile(s.JSONLPath)
	if string(after) != string(before) {
		t.Errorf("a dry run appended %d bytes to the transcript", len(after)-len(before))
	}
	if m := h.model(); !strings.Contains(m.message, "dry run: would rename to") || m.job != nil {
		t.Errorf("message %q", m.message)
	}
}

func TestMemoryTextIsMaskedOnScreen(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	mem := filepath.Join(dir, "projects", "-tmp-demo", "memory", "user_role.md")
	os.WriteFile(mem, []byte("---\nname: role\ndescription: key "+fakeAWSKey()+"\ntype: user\n---\nthe key is "+fakeAWSKey()+"\n"), 0o644)
	h := newHarness(t, dir, 160, 50)
	h.press("2")
	for i := range 8 {
		if strings.Contains(h.screen(), fakeAWSKey()) {
			t.Fatalf("a memory shows the key (cursor row %d)", i)
		}
		h.press("j")
	}
}

func TestSubagentLineIsMasked(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sub := filepath.Join(dir, "projects", "-tmp-demo", "dddddddd-0000-4000-8000-000000000004", "subagents")
	os.WriteFile(filepath.Join(sub, "agent-1.meta.json"), []byte(`{"agentType":"Explore","description":"use `+fakeAWSKey()+`"}`), 0o644)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	seen := 0
	for _, s := range sessions {
		for _, a := range store.ListSubagents(s) {
			seen++
			if strings.Contains(agentLine(a), fakeAWSKey()) {
				t.Errorf("agent line shows the key: %s", agentLine(a))
			}
		}
	}
	if seen == 0 {
		t.Fatal("no subagent listed")
	}
}

func TestResumeCommandQuotesTheIDAndEveryQuoteCharacter(t *testing.T) {
	t.Parallel()
	s := &store.Session{ID: "abcdefgh;touch${IFS}/tmp/pwn;#", Cwd: "/tmp/x"}
	if got := resumeCommand(s, "linux", ""); !strings.HasSuffix(got, "--resume 'abcdefgh;touch${IFS}/tmp/pwn;#'") {
		t.Errorf("posix: %s", got)
	}
	if got := resumeCommand(s, "windows", ""); !strings.HasSuffix(got, "--resume 'abcdefgh;touch${IFS}/tmp/pwn;#'") {
		t.Errorf("powershell: %s", got)
	}
	w := &store.Session{ID: "abcdefgh", Cwd: "C:\\x\u2018\u2019\u201a\u201b'; calc; "}
	got := resumeCommand(w, "windows", "")
	for _, q := range []string{"\u2018\u2018", "\u2019\u2019", "\u201a\u201a", "\u201b\u201b", "''"} {
		if !strings.Contains(got, q) {
			t.Errorf("quote %q is not doubled: %s", q, got)
		}
	}
	if got := resumeCommand(&store.Session{ID: "abcdef12-0000-4000-8000-000000000001"}, "linux", ""); got != "claude --resume abcdef12-0000-4000-8000-000000000001" {
		t.Errorf("a plain id is quoted: %s", got)
	}
}

func TestUnusualSessionIDIsNeverCopiedOrResumed(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	m := h.model()
	m.all[m.view[m.cursor]].ID = "abcdefgh;touch /tmp/pwn"
	h.m = *m
	var copied string
	m = h.model()
	m.cfg.ClipRun = func(_, stdin string, _ ...string) error { copied = stdin; return nil }
	h.m = *m
	h.press("c")
	if copied != "" || !strings.Contains(h.model().message, "unusual characters") {
		t.Errorf("copied %q, message %q", copied, h.model().message)
	}
	h.press("enter")
	if h.model().Resume != nil {
		t.Error("an unusual id was resumed")
	}
}

func TestPartialDeleteFailureDropsTheRowWhoseTranscriptIsGone(t *testing.T) {
	t.Parallel()
	skipOnWindows(t)
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	var s store.Session
	for _, x := range h.model().all {
		if strings.HasPrefix(x.ID, "dddddddd") {
			s = x
		}
	}
	fh := filepath.Join(dir, "file-history", s.ID)
	os.MkdirAll(filepath.Join(fh, "sub"), 0o755)
	os.WriteFile(filepath.Join(fh, "sub", "f"), []byte("x"), 0o644)
	os.Chmod(filepath.Join(fh, "sub"), 0o555)
	defer os.Chmod(filepath.Join(fh, "sub"), 0o755)
	h.goTo(s.ID)
	h.press("d", "y")
	if _, err := os.Stat(s.JSONLPath); err == nil {
		t.Fatal("the transcript was not deleted")
	}
	for _, x := range h.model().all {
		if x.ID == s.ID {
			t.Errorf("the deleted session is still listed: %q", h.model().message)
		}
	}
}

func TestDeleteAndRenameAreRefusedWhileRescanning(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	m := *h.model()
	m, _ = step(m, keyMsg("ctrl+r")) // the rescan starts and its result has not arrived
	if !m.rescanning {
		t.Fatal("no rescan running")
	}
	s := *m.current()
	for _, key := range []string{"d", "R", "x"} {
		next, _ := step(m, keyMsg(key))
		if next.mode != modeNormal || !strings.Contains(next.message, "rescan is running") {
			t.Errorf("%s: mode %v, message %q", key, next.mode, next.message)
		}
	}
	if _, err := os.Stat(s.JSONLPath); err != nil {
		t.Error("the transcript is gone")
	}
}

func TestRescanThatStartedBeforeAWriteIsRunAgain(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	m := *h.model()
	m, cmd := step(m, keyMsg("ctrl+r"))
	stale := cmd().(rescanMsg)
	m.writeGen++ // a write ended after the rescan started
	next, again := step(m, stale)
	if again == nil || !next.rescanning {
		t.Fatalf("the stale rescan was applied: rescanning %v", next.rescanning)
	}
}

func TestDeletedRowDoesNotComeBackFromARescan(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	s := *h.model().current()
	h.press("d", "y")
	h.press("ctrl+r")
	for _, x := range h.model().all {
		if x.ID == s.ID {
			t.Errorf("deleted session %s is listed after a rescan", s.ID)
		}
	}
}

func TestRedactDialogIgnoresRulesThisBuildDoesNotKnow(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newRedactHarness(t, nil)
	m := h.model()
	s := m.current()
	rep := m.sec.reports[s.Key()]
	for i := range rep.Findings {
		rep.Findings[i].Rule = "rule-from-an-older-version"
	}
	for i := range rep.Files {
		rep.Files[i].Rules = map[string]int{"rule-from-an-older-version": 1}
	}
	m.sec.reports[s.Key()] = rep
	h.m = *m
	h.press("x", "space", "j", "k", "y")
	if h.model().mode == modeRedact {
		t.Error("a dialog with nothing to redact stayed open")
	}
}

func TestRedactDialogKeysWithoutRulesDoNotPanic(t *testing.T) {
	t.Parallel()
	var m Model
	m.mode = modeRedact
	for _, k := range []string{"space", "j", "k", "down", "up"} {
		next, _ := m.redactKey(k)
		m = next.(Model)
	}
}

func TestDestructiveActionsNeedAWritableLockFile(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	m := h.model()
	m.cfg.LockFile = filepath.Join(dir, "no-such-directory", ".cc-resume.lock")
	h.m = *m
	s := *h.model().current()
	h.press("d", "y")
	if _, err := os.Stat(s.JSONLPath); err != nil || !strings.Contains(h.model().message, "cannot create the write lock") {
		t.Errorf("message %q", h.model().message)
	}
}

func TestDeleteDialogMentionsFutureTimestampsAndUnreadableDirectories(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 140, 40)
	m := h.model()
	m.delFuture = 3
	m.mode = modeConfirm
	m.plans = []store.Plan{{Session: *m.current(), SharedKept: true, Unreadable: 2}}
	h.m = *m
	scr := h.screen()
	for _, want := range []string{"3 files have a timestamp in the future", "2 project directories could not be read"} {
		if !strings.Contains(scr, want) {
			t.Errorf("dialog lacks %q:\n%s", want, scr)
		}
	}
}

func TestContextBarCountsUnreadableProjectDirectories(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 140, 40)
	m := h.model()
	m.unreadable = 2
	h.m = *m
	if !strings.Contains(h.ctx(), "2 project dirs unreadable") {
		t.Errorf("context bar: %q", h.ctx())
	}
}

func TestPreviewCachesAreKeyedByProjectAndID(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	other := filepath.Join(dir, "projects", "-tmp-other")
	os.MkdirAll(other, 0o755)
	src, _ := os.ReadFile(filepath.Join(dir, "projects", "-tmp-demo", "dddddddd-0000-4000-8000-000000000004.jsonl"))
	os.WriteFile(filepath.Join(other, "dddddddd-0000-4000-8000-000000000004.jsonl"), src, 0o644)
	h := newHarness(t, dir, 120, 40)
	var keys []string
	for _, x := range h.model().all {
		if strings.HasPrefix(x.ID, "dddddddd") {
			keys = append(keys, x.Key())
		}
	}
	if len(keys) != 2 {
		t.Fatalf("copies = %v", keys)
	}
	m := h.model()
	var cks []string
	for i := range m.all {
		if strings.HasPrefix(m.all[i].ID, "dddddddd") {
			cks = append(cks, m.cacheKey(&m.all[i]))
		}
	}
	if len(cks) != 2 || cks[0] == cks[1] {
		t.Errorf("both copies share a preview cache key: %v", cks)
	}
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs unix permissions")
	}
}

func TestDryRunDeleteCreatesNothingInTheClaudeDirectory(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	h.setDryRun()
	before := len(h.model().all)
	h.press("d", "y")
	if _, err := os.Lstat(filepath.Join(dir, ".cc-resume.lock")); err == nil {
		t.Error("a dry run created the lock file")
	}
	if len(h.model().all) != before || !strings.Contains(h.model().message, "dry run") {
		t.Errorf("message %q", h.model().message)
	}
}

func TestDeleteTakesTheLockInTheClaudeDirectory(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	held, err := store.TryLock(store.LockPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	h := newHarness(t, dir, 120, 40)
	s := *h.model().current()
	h.press("d")
	if h.model().message != store.ErrLocked.Error() || h.model().mode != modeNormal {
		t.Errorf("message %q", h.model().message)
	}
	if _, err := os.Stat(s.JSONLPath); err != nil {
		t.Error("the session was deleted while the lock was held elsewhere")
	}
}

func TestOrphanDialogWarnsWhenNoSessionsExist(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 140, 40)
	m := h.model()
	m.tab = tabOrphans
	m.orph.noSessions = true
	m.orph.picked = []store.Orphan{{Kind: store.OrphanFileHistory, Name: "x", Path: filepath.Join(dir, "file-history", "x"), Size: 1}}
	m.mode = modeConfirm
	h.m = *m
	if !strings.Contains(h.screen(), "no sessions exist; every entry is shown as orphan") {
		t.Errorf("dialog:\n%s", h.screen())
	}
}
