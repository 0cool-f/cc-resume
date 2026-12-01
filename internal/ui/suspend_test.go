package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func ctrlZ() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl} }

// suspends reports whether cmd produces the suspend message.
func suspends(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.SuspendMsg)
	return ok
}

func TestCtrlZSuspendsOnUnix(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin"} {
		base, _ := newViewsHarness(t)
		m := base.model()
		m.cfg.GOOS = goos
		_, cmd := m.Update(ctrlZ())
		if !suspends(cmd) {
			t.Errorf("%s: ctrl+z did not suspend", goos)
		}
	}
}

func TestCtrlZRefusedOnWindows(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	m := base.model()
	m.cfg.GOOS = "windows"
	next, cmd := m.Update(ctrlZ())
	if suspends(cmd) {
		t.Error("ctrl+z suspended on windows")
	}
	if !strings.Contains(next.(Model).message, "not available on Windows") {
		t.Errorf("message = %q", next.(Model).message)
	}
}

func TestCtrlZRefusedDuringWriteJob(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	m := base.model()
	m.cfg.GOOS = "linux"
	if !m.beginWrite(false) {
		t.Fatal("no write job")
	}
	next, cmd := m.Update(ctrlZ())
	if suspends(cmd) {
		t.Error("ctrl+z suspended during a write job")
	}
	if got := next.(Model).message; got != writeBusy {
		t.Errorf("message = %q", got)
	}
	m.endWrite()
}

func TestCtrlZKeepsTypedText(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	m := base.model()
	m.cfg.GOOS = "linux"
	h := &harness{t: t, m: *m}
	h.press("/")
	h.typeText("abc")
	next, cmd := h.m.Update(ctrlZ())
	if !suspends(cmd) {
		t.Error("ctrl+z did not suspend with the search prompt open")
	}
	if got := next.(Model).input.Value(); got != "abc" || next.(Model).mode != modeSearch {
		t.Errorf("input %q, mode %v after ctrl+z", got, next.(Model).mode)
	}
}

func TestResumeRedraws(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	_, cmd := base.m.Update(tea.ResumeMsg{})
	if cmd == nil {
		t.Fatal("no command after resume")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("resume command = %T", cmd())
	}
}
