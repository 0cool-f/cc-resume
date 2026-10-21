package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// newClickP5 is a p5 harness whose clock the test controls.
func newClickP5(t *testing.T) (*p5, *time.Time) {
	t.Helper()
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	p := newP5(t, func(_ *p5, c *Config) { c.Clock = func() time.Time { return now } })
	return p, &now
}

func (h *harness) entryY(i int) int { return pickerEntryTop + i - h.model().picker.top }

func TestAgentPickerClickAndDoubleClick(t *testing.T) {
	t.Parallel()
	p, now := newClickP5(t)
	p.goTo(idP)
	p.press("A")
	if n := p.model().picker.len(); n < 2 {
		t.Fatalf("need two agents, have %d", n)
	}
	p.click(5, p.entryY(1))
	m := p.model()
	if m.mode != modePicker || m.picker.cursor != 1 || m.sub != nil {
		t.Fatalf("single click: mode=%v cursor=%d sub=%v", m.mode, m.picker.cursor, m.sub)
	}
	*now = now.Add(multiClickGap + time.Millisecond)
	p.click(5, p.entryY(1))
	if p.model().mode != modePicker {
		t.Fatal("a slow second click must not open")
	}
	*now = now.Add(multiClickGap / 2)
	p.click(5, p.entryY(0))
	if p.model().mode != modePicker || p.model().picker.cursor != 0 {
		t.Fatal("a click on another entry only moves the cursor")
	}
	*now = now.Add(multiClickGap / 2)
	p.click(5, p.entryY(0))
	m = p.model()
	if m.mode != modeNormal || m.sub == nil {
		t.Fatalf("double click: mode=%v sub=%v", m.mode, m.sub)
	}
}

func TestLinkPickerDoubleClickJumps(t *testing.T) {
	t.Parallel()
	p, _ := newClickP5(t)
	p.goTo(idP)
	p.press("L")
	p.click(5, p.entryY(0))
	if p.curID() != idP {
		t.Fatal("single click must not jump")
	}
	p.click(5, p.entryY(0))
	if p.model().mode != modeNormal || p.curID() == idP {
		t.Fatalf("double click did not jump: mode=%v cur=%s", p.model().mode, p.curID())
	}
}

func TestProjectPickerMouse(t *testing.T) {
	t.Parallel()
	p, _ := newClickP5(t)
	p.press("4", "p")
	pk := p.model().picker
	if pk.len() < 2 {
		t.Fatalf("need two projects, have %d", pk.len())
	}
	want := pk.projects[pk.at(1)].Key
	p.click(5, bodyTop+1) // the filter line
	m := p.model()
	if m.mode != modePicker || m.picker.cursor != 0 {
		t.Fatal("a click on the filter line must do nothing")
	}
	p.click(5, p.entryY(1))
	p.click(5, p.entryY(1))
	m = p.model()
	if m.mode != modeNormal || m.tab != tabSessions || !m.projectOnly || m.projectCwd() != want {
		t.Fatalf("mode=%v tab=%v projectOnly=%v project=%q want %q", m.mode, m.tab, m.projectOnly, m.projectCwd(), want)
	}
}

// pickerOf opens a picker of n entries on a 100x16 screen.
func pickerOf(t *testing.T, kind pickerKind, n int) *harness {
	t.Helper()
	h := newHarness(t, copyFixtures(t), 100, 16)
	m := h.model()
	switch kind {
	case pickLinks:
		links := make([]store.Link, n)
		for i := range links {
			links[i] = store.Link{Kind: store.LinkContinuedIn, ID: fmt.Sprintf("%08d-0000", i), Found: true}
		}
		m.picker = pickerState{kind: kind, links: links}
	case pickAgents:
		agents := make([]store.Subagent, n)
		for i := range agents {
			agents[i] = store.Subagent{ID: fmt.Sprintf("agent-%04d", i), Size: 100}
		}
		m.picker = pickerState{kind: kind, agents: agents}
	default:
		projects := make([]store.GroupStat, n)
		for i := range projects {
			projects[i] = store.GroupStat{Key: fmt.Sprintf("/tmp/p%03d", i), Sessions: 1}
		}
		m.picker = pickerState{kind: kind, projects: projects, filterable: true}
		m.picker.refilter()
	}
	m.mode = modePicker
	h.m = *m
	return h
}

func TestPickerWheel(t *testing.T) {
	t.Parallel()
	for _, kind := range []pickerKind{pickAgents, pickLinks, pickProjects} {
		h := pickerOf(t, kind, 30)
		rows := h.model().pickerRows()
		h.wheel(5, 6, true)
		if h.model().picker.cursor != 0 {
			t.Fatalf("kind %d: wheel up at the top moved the cursor", kind)
		}
		for i := 0; i < rows+2; i++ {
			h.wheel(5, 6, false)
		}
		pk := h.model().picker
		if pk.cursor != (rows+2)*wheelRowStep || pk.top == 0 {
			t.Fatalf("kind %d: cursor=%d top=%d", kind, pk.cursor, pk.top)
		}
		lines := strings.Split(h.screen(), "\n")
		if !strings.Contains(lines[bodyTop+2], "▲") || !strings.Contains(lines[len(lines)-2], "▼") {
			t.Errorf("kind %d: scrolled picker lacks indicators:\n%s", kind, h.screen())
		}
		for range 60 {
			h.wheel(5, 6, false)
		}
		pk = h.model().picker
		if pk.cursor != 29 || strings.Contains(h.screen(), "▼") {
			t.Errorf("kind %d: wheel did not clamp at the end: cursor=%d", kind, pk.cursor)
		}
		for range 60 {
			h.wheel(5, 6, true)
		}
		if pk = h.model().picker; pk.cursor != 0 || pk.top != 0 {
			t.Errorf("kind %d: wheel did not clamp at the start: %+v", kind, pk.window)
		}
	}
}

func TestClickOutsidePickerCloses(t *testing.T) {
	t.Parallel()
	for _, kind := range []pickerKind{pickAgents, pickLinks, pickProjects} {
		h := pickerOf(t, kind, 3)
		h.click(5, 5)
		if h.model().mode != modePicker {
			t.Fatalf("kind %d: a click inside closed the picker", kind)
		}
		h.click(5, 14) // below the three entries
		if h.model().mode != modeNormal {
			t.Errorf("kind %d: a click outside did not close the picker", kind)
		}
	}
}

func TestHelpMouse(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 100, 20)
	h.press("?")
	n := len(h.model().helpLines(newPalette(true)))
	h.click(5, 6)
	if h.model().mode != modeHelp || h.model().helpTop != 0 {
		t.Fatal("a click inside the help must do nothing")
	}
	h.wheel(5, 6, false)
	if got := h.model().helpTop; got != wheelLineStep {
		t.Fatalf("helpTop = %d, want %d", got, wheelLineStep)
	}
	if !strings.Contains(h.screen(), "▲ ") {
		t.Error("scrolled help lacks ▲")
	}
	for range n {
		h.wheel(5, 6, false)
	}
	m := h.model()
	if m.helpTop != n-m.dialogRows(n) || strings.Contains(h.screen(), "▼") {
		t.Errorf("wheel did not clamp at the end: helpTop=%d", m.helpTop)
	}
	for range n {
		h.wheel(5, 6, true)
	}
	if h.model().helpTop != 0 {
		t.Error("wheel did not clamp at the start")
	}
	h.click(5, 0)
	if h.model().mode != modeNormal {
		t.Error("a click outside the help did not close it")
	}

	h = newHarness(t, copyFixtures(t), 100, 60)
	h.press("?")
	h.wheel(5, 6, false)
	if h.model().helpTop != 0 {
		t.Error("a fitting help must not scroll")
	}
	h.click(5, 58)
	if h.model().mode != modeNormal {
		t.Error("a click below a fitting help did not close it")
	}
}

func TestFilterAndExportClickOutsideCloses(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"r", "e"} {
		h := newHarness(t, copyFixtures(t), 100, 40)
		h.press(key)
		mode := h.model().mode
		if mode != modeRules && mode != modeExport {
			t.Fatalf("%s opened mode %v", key, mode)
		}
		h.click(5, bodyTop+1)
		h.wheel(5, bodyTop+1, false)
		if h.model().mode != mode {
			t.Fatalf("%s: a click inside or the wheel closed the dialog", key)
		}
		h.click(5, 38)
		if h.model().mode != modeNormal {
			t.Errorf("%s: a click outside did not close the dialog", key)
		}
	}
}

func TestConfirmDialogsIgnoreMouse(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 100, 40)
	h.press("d")
	if h.model().mode != modeConfirm {
		t.Fatal("d did not open the confirm dialog")
	}
	for _, y := range []int{0, bodyTop, bodyTop + 2, 30, 39} {
		h.click(3, y)
		h.wheel(3, y, false)
		h.wheel(3, y, true)
		if h.model().mode != modeConfirm {
			t.Fatalf("mouse at row %d left the confirm dialog", y)
		}
	}
	h.send(tea.MouseClickMsg{X: 3, Y: bodyTop, Button: tea.MouseRight})
	if h.model().mode != modeConfirm {
		t.Fatal("right click left the confirm dialog")
	}

	p := newP5(t, nil)
	p.press("x")
	if p.model().mode != modeRedact {
		t.Skip("redact dialog not available for this selection")
	}
	p.click(3, 30)
	p.wheel(3, 30, false)
	if p.model().mode != modeRedact {
		t.Fatal("mouse left the redact dialog")
	}
}
