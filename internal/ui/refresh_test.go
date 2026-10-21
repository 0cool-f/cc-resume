package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// fastPoll makes the poll tick fire at once for the duration of a test.
func fastPoll(t *testing.T) {
	t.Helper()
	old := livePollInterval
	livePollInterval = time.Millisecond
	t.Cleanup(func() { livePollInterval = old })
}

func writeLiveFile(t *testing.T, dir, id string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": id})
	if err := os.WriteFile(filepath.Join(dir, "sessions", "poll.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLivePollSchedulesAndStops(t *testing.T) {
	fastPoll(t)
	h := newHarness(t, copyFixtures(t), 120, 40)
	m := h.model()
	if !hasMsg[livePollMsg](cmdMsgs(m.Init())) {
		t.Error("Init does not start the poll chain")
	}
	next, cmd := m.Update(livePollMsg{live: store.Liveness{}})
	if !hasMsg[livePollMsg](cmdMsgsWithin(cmd, jobMsgWait)) {
		t.Error("a poll result does not schedule the next poll")
	}
	// Quitting ends the chain.
	next, _ = next.Update(keyMsg("q"))
	_, cmd = next.Update(livePollMsg{live: store.Liveness{}})
	if cmd != nil {
		t.Error("a poll is scheduled after quit")
	}
}

func TestLivePollSchedulesUnderNoAnim(t *testing.T) {
	fastPoll(t)
	h := newHarness(t, copyFixtures(t), 120, 40)
	if !h.model().cfg.NoAnim {
		t.Fatal("harness must run with NoAnim")
	}
	_, cmd := h.m.Update(livePollMsg{live: store.Liveness{}})
	if !hasMsg[livePollMsg](cmdMsgsWithin(cmd, jobMsgWait)) {
		t.Error("no poll under NoAnim")
	}
}

func TestLivePollFlipUpdatesMarkerAndRefusals(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	id := h.curID()
	if h.model().current().Live {
		t.Fatal("fixture session must start idle")
	}
	y := h.model().vp.YOffset()
	writeLiveFile(t, dir, id)
	h.send(livePollMsg{live: store.LiveState(dir)})
	if !h.model().current().Live {
		t.Fatal("the poll did not mark the session live")
	}
	if len(h.model().hdr) == 0 || h.model().vp.YOffset() != y {
		t.Errorf("the refresh must keep the pinned header and the scroll position: hdr %d, offset %d, was %d", len(h.model().hdr), h.model().vp.YOffset(), y)
	}
	h.press("enter")
	if h.quit || h.model().Resume != nil || !strings.Contains(h.model().message, "live") {
		t.Errorf("resume of a session that turned live: quit=%v message=%q", h.quit, h.model().message)
	}
	h.press("d")
	if h.model().mode != modeNormal || !strings.Contains(h.model().message, "nothing to delete") {
		t.Errorf("delete of a session that turned live: mode=%v message=%q", h.model().mode, h.model().message)
	}
	os.Remove(filepath.Join(dir, "sessions", "poll.json"))
	h.send(livePollMsg{live: store.LiveState(dir)})
	if h.model().current().Live {
		t.Error("the poll did not clear the live mark")
	}
	h.press("d")
	if h.model().mode != modeConfirm {
		t.Errorf("delete is still refused after the session stopped: %q", h.model().message)
	}
}

func TestLivePollUnrelatedFlipKeepsPreview(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	cur := h.curID()
	other := ""
	for _, s := range h.model().all {
		if s.ID != cur {
			other = s.ID
			break
		}
	}
	before, token, key := h.model().vp.GetContent(), h.model().token, h.model().curKey
	next, cmd := h.m.Update(livePollMsg{live: store.Liveness{IDs: map[string]bool{other: true}}})
	m := next.(Model)
	if !m.sessionByID(other).Live {
		t.Fatal("the unrelated session was not marked live")
	}
	if m.vp.GetContent() != before || m.token != token || m.curKey != key || m.loading {
		t.Error("an unrelated live flip touched the preview")
	}
	for _, msg := range cmdMsgs(cmd) {
		switch msg.(type) {
		case livePollMsg, nil:
		default:
			t.Errorf("an unrelated live flip started work: %T", msg)
		}
	}
}

func TestLivePollHonoursFilterDialog(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	m := h.model()
	m.applied = store.Rule{Older: true, OlderDays: 1}
	h.m = *m
	h.m = func() tea.Model { m := h.m.(Model); m.recompute(); return m }()
	ids := h.viewIDs()
	if len(ids) == 0 {
		t.Skip("no session matches the filter")
	}
	h.send(livePollMsg{live: store.Liveness{IDs: map[string]bool{ids[0]: true}}})
	for _, id := range h.viewIDs() {
		if id == ids[0] {
			t.Error("a session that turned live is still listed under a filter")
		}
	}
}

func TestRescanPreservesCursorSelectionAndChips(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	h.press("p") // project chip: launch directory /tmp/demo
	if len(h.model().scopeNames()) != 1 {
		t.Fatalf("chips = %v", h.model().scopeNames())
	}
	ids := h.viewIDs()
	if len(ids) < 3 {
		t.Fatalf("view = %v", ids)
	}
	h.press("space", "space") // selects the first two rows, cursor on the third
	cur := h.curID()
	selected := map[string]bool{ids[0]: true, ids[1]: true}
	// The first selected row disappears, a new session appears in another project.
	if err := os.Remove(h.model().sessionByID(ids[0]).JSONLPath); err != nil {
		t.Fatal(err)
	}
	delete(selected, ids[0])
	writeLong(t, dir, 2)

	next, cmd := h.m.Update(keyMsg("ctrl+r"))
	h.m = next
	if !h.model().rescanning || !strings.Contains(h.screen(), "rescanning") {
		t.Errorf("no rescanning label while the rescan runs:\n%s", h.screen())
	}
	h.run(cmd)

	m := h.model()
	if m.rescanning {
		t.Error("still rescanning")
	}
	if h.curID() != cur {
		t.Errorf("cursor moved from %s to %s", cur, h.curID())
	}
	if len(m.selected) != len(selected) {
		t.Errorf("selected = %v, want %v", m.selected, selected)
	}
	for id := range selected {
		if !h.isSelected(id) {
			t.Errorf("selection lost %s", id)
		}
	}
	if h.isSelected(ids[0]) {
		t.Error("selection kept a removed session")
	}
	if got := m.scopeNames(); len(got) != 1 || !strings.HasPrefix(got[0], "project") {
		t.Errorf("chips = %v", got)
	}
	want := "rescanned: 4 sessions (+1 new, −1 gone)"
	if m.message != want || m.notice != noticeOK {
		t.Errorf("message = %q (%v), want %q", m.message, m.notice, want)
	}
	if m.sessionByID(ids[0]) != nil || m.sessionByID("eeeeeeee-0000-4000-8000-000000000005") == nil {
		t.Error("the list does not reflect the new and removed sessions")
	}
	// The new session is in another project, so the chip hides it.
	for _, id := range h.viewIDs() {
		if id == "eeeeeeee-0000-4000-8000-000000000005" {
			t.Error("the project chip lets another project through")
		}
	}
}

func TestRescanKeepsScrollWhenNothingChanged(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	before := h.model().vp.GetContent()
	h.press("ctrl+r")
	if h.model().vp.GetContent() != before {
		t.Error("an unchanged rescan altered the preview")
	}
	if want := "rescanned: 4 sessions (+0 new, −0 gone)"; h.model().message != want {
		t.Errorf("message = %q, want %q", h.model().message, want)
	}
}

func TestRescanReloadsLoadedTabs(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("2")
	if !h.model().mem.loaded {
		t.Fatal("memories not loaded")
	}
	next, cmd := h.m.Update(keyMsg("ctrl+r"))
	h.m = next
	h.run(cmd)
	if !strings.HasPrefix(h.model().message, "rescanned: 4 sessions") || h.model().tab != tabMemories {
		t.Errorf("message = %q tab = %v", h.model().message, h.model().tab)
	}
	if !h.model().mem.loaded || h.model().mem.loading {
		t.Error("memories were not reloaded")
	}
	if h.model().orph.loaded {
		t.Error("an unloaded tab was loaded")
	}
}

func TestRescanRefusedWhileRedacting(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	m := h.model()
	m.job = &writeJob{done: make(chan struct{})}
	h.m = *m
	_, cmd := h.m.Update(keyMsg("ctrl+r"))
	if cmd != nil || h.model().rescanning {
		t.Error("rescan started during a redaction")
	}
}

func TestRescanRestartsSecretScan(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	for i := 0; i < 50 && h.model().sec.running; i++ {
		time.Sleep(20 * time.Millisecond)
		h.run(waitSecrets(h.model().sec.ch))
	}
	h.gotoSecretSession()
	before := h.model().current().Secrets
	if before == 0 {
		t.Fatal("fixture has no findings")
	}
	h.press("ctrl+r")
	m := h.model()
	if m.sec.total != len(m.all) {
		t.Errorf("secret scan total = %d, sessions = %d", m.sec.total, len(m.all))
	}
	if got := m.sessionByID(secretSession).Secrets; got != before {
		t.Errorf("findings after rescan = %d, want %d", got, before)
	}
}
