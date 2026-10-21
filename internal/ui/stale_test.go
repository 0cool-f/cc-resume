package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"
)

func TestKeysOnAVanishedSessionDropTheRowAndOpenNothing(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"d", "x", "R", "e", "c", "enter", "o", "A", "L"} {
		t.Run(key, func(t *testing.T) {
			dir := copyFixtures(t)
			h := newHarness(t, dir, 120, 40)
			before := len(h.model().all)
			cur := *h.model().current()
			if err := os.Remove(cur.JSONLPath); err != nil {
				t.Fatal(err)
			}
			h.press(key)
			m := h.model()
			if m.message != "session no longer exists" || m.notice != noticeInfo {
				t.Errorf("message %q notice %v", m.message, m.notice)
			}
			if m.mode != modeNormal || m.Resume != nil || m.job != nil {
				t.Errorf("mode %v, resume %v, job %v", m.mode, m.Resume, m.job)
			}
			if len(m.all) != before-1 || m.sessionByKey(cur.Key()) != nil {
				t.Errorf("row not dropped: %d sessions", len(m.all))
			}
		})
	}
}

func TestMultiSelectionDropsTheVanishedAndContinues(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	h.press("space", "space", "space")
	var picked []store.Session
	for _, s := range h.model().all {
		if h.model().selected[s.Key()] {
			picked = append(picked, s)
		}
	}
	if len(picked) != 3 {
		t.Fatalf("selected %d", len(picked))
	}
	os.Remove(picked[0].JSONLPath)
	h.press("d")
	m := h.model()
	if m.mode != modeConfirm || len(m.plans) != 2 || !strings.Contains(m.message, "1 no longer existed") {
		t.Fatalf("mode %v, plans %d, message %q", m.mode, len(m.plans), m.message)
	}
	if m.selected[picked[0].Key()] || len(m.selected) != 2 {
		t.Errorf("selection: %v", m.selected)
	}
	h.press("n")
	// every selected session gone: nothing to act on
	for _, s := range picked[1:] {
		os.Remove(s.JSONLPath)
	}
	h.press("d")
	m = h.model()
	if m.mode != modeNormal || m.message != "2 sessions no longer exist" {
		t.Errorf("mode %v, message %q", m.mode, m.message)
	}
}

func TestDeleteResultCountsWhatAnotherProcessRemovedFirst(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	before := len(h.model().all)
	h.press("space", "space")
	var picked []store.Session
	for _, s := range h.model().all {
		if h.model().selected[s.Key()] {
			picked = append(picked, s)
		}
	}
	h.press("d")
	if h.model().mode != modeConfirm {
		t.Fatal("no dialog")
	}
	// another instance deletes one of them while the dialog is open
	plan, err := store.PlanDelete(dir, picked[0], h.model().all)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.DeleteChecked(dir, plan)
	if err != nil || other.Freed <= 0 {
		t.Fatalf("other instance: %+v %v", other, err)
	}
	h.press("y")
	m := h.model()
	if !strings.Contains(m.message, "deleted 1 session, freed ") || !strings.Contains(m.message, "; 1 was already gone") || m.notice != noticeOK {
		t.Errorf("message %q notice %v", m.message, m.notice)
	}
	if len(m.all) != before-2 {
		t.Errorf("%d sessions left of %d", len(m.all), before)
	}
}

func TestMemoryDeleteOfAGoneFileIsAlreadyGoneNotAFailure(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/user_role.md")
	h.press("d")
	if h.model().mode != modeConfirm {
		t.Fatal("no dialog")
	}
	if err := os.Remove(filepath.Join(dir, "projects/-tmp-demo/memory/user_role.md")); err != nil {
		t.Fatal(err)
	}
	h.press("y")
	m := h.model()
	if m.notice != noticeOK || strings.Contains(m.message, "lstat") || strings.Contains(m.message, "failed") ||
		!strings.Contains(m.message, "deleted 0 memory entries") || !strings.Contains(m.message, "1 was already gone") {
		t.Errorf("message %q notice %v", m.message, m.notice)
	}
}

func TestOrphanDeleteOfAGoneEntryIsAlreadyGone(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("3")
	h.orphGo("tasks", "session-ffffffff")
	h.press("d")
	if err := os.RemoveAll(filepath.Join(dir, "tasks/session-ffffffff")); err != nil {
		t.Fatal(err)
	}
	h.press("y")
	m := h.model()
	if m.notice != noticeOK || !strings.Contains(m.message, "deleted 0 orphans, freed 0 B") || !strings.Contains(m.message, "1 was already gone") {
		t.Errorf("message %q notice %v", m.message, m.notice)
	}
}

func TestOrphansTabListsLeftoverRedactTemps(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	tmp := filepath.Join(dir, "projects/-tmp-demo/.cc-resume-redact-123456")
	if err := os.WriteFile(tmp, []byte("partly redacted"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(tmp, old, old)
	h := newHarness(t, dir, 140, 40)
	h.press("3")
	h.orphGo("temp", ".cc-resume-redact-123456")
	if !strings.Contains(h.screen(), "may contain cleartext secrets") {
		t.Errorf("no warning in the preview:\n%s", h.screen())
	}
	h.press("d")
	if h.model().mode != modeConfirm || !strings.Contains(h.screen(), "may contain cleartext secrets") {
		t.Errorf("dialog:\n%s", h.screen())
	}
	h.press("y")
	if exists(tmp) || !strings.Contains(h.model().message, "removed 1 leftover temp file") {
		t.Errorf("temp still exists or message %q", h.model().message)
	}
}

func TestLockSweepIsReportedInTheResultMessage(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	tmp := filepath.Join(dir, "projects/-tmp-demo/.cc-resume-redact-777")
	os.WriteFile(tmp, []byte("partly redacted"), 0o600)
	h := newHarness(t, dir, 120, 40)
	h.press("R")
	h.typeText("zz")
	h.press("enter")
	m := h.model()
	if exists(tmp) || !strings.Contains(m.message, "removed 1 leftover temp file") {
		t.Errorf("temp exists %v, message %q", exists(tmp), m.message)
	}
}

func TestFriendlyErrorForARenameWhoseTranscriptVanished(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	h.press("R")
	cur := *h.model().current()
	os.Remove(cur.JSONLPath)
	h.typeText("zz")
	h.press("enter")
	m := h.model()
	if strings.Contains(m.message, dir) || strings.Contains(m.message, "lstat") {
		t.Errorf("raw error in the message: %q", m.message)
	}
}

func TestSortOrderIsStableOnEqualKeys(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	mk := func(proj, id string) store.Session {
		return store.Session{ProjectDir: proj, ID: id, Cwd: "/same", Bytes: 100, LastActive: now}
	}
	in := [][]store.Session{
		{mk("-b", "2"), mk("-a", "9"), mk("-a", "1"), mk("-b", "1")},
		{mk("-a", "1"), mk("-b", "1"), mk("-b", "2"), mk("-a", "9")},
	}
	want := []string{"-a/1", "-a/9", "-b/1", "-b/2"}
	for _, mode := range []sortMode{sortDate, sortSize, sortProject} {
		for _, rev := range []bool{false, true} {
			for _, sessions := range in {
				m := New(Config{StaticCursor: true, NoAnim: true}, sessions)
				m.sort, m.sortRev = mode, rev
				m.recompute()
				var got []string
				for _, i := range m.view {
					got = append(got, m.all[i].ProjectDir+"/"+m.all[i].ID)
				}
				if strings.Join(got, ",") != strings.Join(want, ",") {
					t.Errorf("sort %v rev %v: %v", mode, rev, got)
				}
			}
		}
	}
}
