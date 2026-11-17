package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestHelpPartAtWideChars(t *testing.T) {
	t.Parallel()
	// 日本 is four cells wide; every part starts at the sum of the widths and
	// separators before it, never at a byte or rune offset.
	h := "日本 foo · o tmux · テスト x"
	cases := []struct {
		x    int
		want string
		ok   bool
	}{
		{0, "日本 foo", true}, {3, "日本 foo", true}, {7, "日本 foo", true},
		{8, "", false}, {9, "", false}, {10, "", false},
		{11, "o tmux", true}, {16, "o tmux", true},
		{17, "", false},
		{20, "テスト x", true}, {27, "テスト x", true},
		{28, "", false}, {200, "", false},
	}
	for _, c := range cases {
		got, ok := helpPartAt(h, c.x)
		if got != c.want || ok != c.ok {
			t.Errorf("x=%d: %q %v, want %q %v", c.x, got, ok, c.want, c.ok)
		}
	}
}

func TestHelpClickKeyMapping(t *testing.T) {
	t.Parallel()
	h := "⏎ resume · o tmux · ↑↓/jk move · n/N finding · space select · 1-4 tabs · y delete · ? help"
	want := map[string]string{
		"⏎ resume": "enter", "o tmux": "o", "space select": "space", "? help": "?",
		"↑↓/jk move": "", "n/N finding": "", "1-4 tabs": "", "y delete": "",
	}
	col := 0
	for _, part := range strings.Split(h, helpSep) {
		w := ansi.StringWidth(part)
		for _, x := range []int{col, col + w - 1} {
			key, ok := helpClickKey(h, x)
			if want[part] == "" && ok {
				t.Errorf("%q at %d sends %q", part, x, key)
			}
			if want[part] != "" && (!ok || key != want[part]) {
				t.Errorf("%q at %d = %q %v, want %q", part, x, key, ok, want[part])
			}
		}
		col += w + ansi.StringWidth(helpSep)
	}
	if _, ok := helpClickKey(h, col+50); ok {
		t.Error("a click past the line sent a key")
	}
}

// Every part of the real help line, at several widths, maps to the key its
// text names, so a part dropped by fitHelp shifts the others correctly.
func TestHelpClickFollowsFittedLine(t *testing.T) {
	t.Parallel()
	for _, w := range []int{60, 80, 100, 140} {
		h := newHarness(t, copyFixtures(t), w, 30)
		line := h.model().tabHelp()
		col := 0
		for _, part := range strings.Split(line, helpSep) {
			token, _, _ := strings.Cut(part, " ")
			want, listed := clickableKeys[token]
			key, ok := helpClickKey(line, col+ansi.StringWidth(part)/2)
			if ok != listed || key != want {
				t.Errorf("width %d: %q gives %q %v, want %q %v", w, part, key, ok, want, listed)
			}
			col += ansi.StringWidth(part) + ansi.StringWidth(helpSep)
		}
	}
}

func partCol(line, part string) int {
	col := 0
	for _, p := range strings.Split(line, helpSep) {
		if p == part {
			return col
		}
		col += ansi.StringWidth(p) + ansi.StringWidth(helpSep)
	}
	return -1
}

func TestHelpClickSendsKey(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 30)
	y := 29
	col := partCol(h.model().tabHelp(), "space select")
	if col < 0 {
		t.Fatalf("no space part in %q", h.model().tabHelp())
	}
	h.send(tea.MouseClickMsg{X: col + 2, Y: y, Button: tea.MouseLeft})
	if n := len(h.model().selected); n != 1 {
		t.Fatalf("click on space select selected %d rows", n)
	}
	// d opens the planning of the delete dialog, which still asks to confirm.
	col = partCol(h.model().tabHelp(), "d delete")
	next, cmd := h.m.Update(tea.MouseClickMsg{X: col, Y: y, Button: tea.MouseLeft})
	h.m = next
	if !h.model().planning {
		t.Fatal("click on d delete did not start planning")
	}
	for _, msg := range cmdMsgsWithin(cmd, jobMsgWait) {
		h.send(msg)
	}
	if h.model().mode != modeConfirm {
		t.Fatalf("mode = %v, want the confirmation", h.model().mode)
	}
	// In a dialog the last row is not clickable.
	n := len(h.model().selected)
	h.send(tea.MouseClickMsg{X: 0, Y: y, Button: tea.MouseLeft})
	if h.model().mode != modeConfirm || len(h.model().selected) != n {
		t.Error("a click on the dialog's help row acted")
	}
}

func TestHelpClickIgnoresSeparatorsAndOtherButtons(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 30)
	line := h.model().tabHelp()
	col := partCol(line, "space select") + ansi.StringWidth("space select")
	before := len(h.model().selected)
	h.send(tea.MouseClickMsg{X: col + 1, Y: 29, Button: tea.MouseLeft})
	h.send(tea.MouseClickMsg{X: col - 3, Y: 29, Button: tea.MouseRight})
	if len(h.model().selected) != before {
		t.Error("a separator or right click acted")
	}
}

func TestPressedKeyRoundTrip(t *testing.T) {
	t.Parallel()
	for _, k := range []string{"enter", "esc", "tab", "space", "?", "/", "q", "R", "S", "o"} {
		if got := pressedKey(k).String(); got != k {
			t.Errorf("pressedKey(%q).String() = %q", k, got)
		}
	}
}

func TestPlanningProgressLabel(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 30)
	next, _ := h.m.Update(keyMsg("d"))
	h.m = next
	m := h.model()
	if !m.planning || !strings.Contains(h.screen(), "planning delete") {
		t.Fatalf("not planning: %v", m.planning)
	}
	ch := make(chan planMsg)
	next, cmd := h.m.Update(planMsg{gen: m.planGen, done: 2, total: 5, ch: ch})
	h.m = next
	if cmd == nil {
		t.Error("progress did not keep waiting for the plan")
	}
	if scr := h.screen(); !strings.Contains(scr, "planning 2/5") {
		t.Errorf("no progress in the bar: %q", strings.Split(scr, "\n")[1])
	}
	// Progress never moves backwards, and one of another request is ignored.
	next, _ = h.m.Update(planMsg{gen: m.planGen, done: 1, total: 5, ch: ch})
	h.m = next
	next, _ = h.m.Update(planMsg{gen: m.planGen - 1, done: 5, total: 5, ch: ch})
	h.m = next
	if scr := h.screen(); !strings.Contains(scr, "planning 2/5") {
		t.Errorf("stale reports changed the bar: %q", strings.Split(scr, "\n")[1])
	}
	// The outcome ends the label and opens the dialog.
	h.press("esc")
	if strings.Contains(h.screen(), "planning 2/5") {
		t.Error("esc left the progress label")
	}
}

func TestPlanningReportsThenFinishes(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 30)
	h.press("a")
	next, cmd := h.m.Update(keyMsg("d"))
	h.m = next
	sawFinal := false
	for cmd != nil && !sawFinal {
		msgs := cmdMsgsWithin(cmd, jobMsgWait)
		if len(msgs) != 1 {
			t.Fatalf("plan delivered %d messages", len(msgs))
		}
		pm, ok := msgs[0].(planMsg)
		if !ok {
			t.Fatalf("message %T", msgs[0])
		}
		sawFinal = pm.final != nil
		if !sawFinal && (pm.total != 4 || pm.done < 1 || pm.done > 4) {
			t.Errorf("progress %d/%d", pm.done, pm.total)
		}
		next, cmd = h.m.Update(pm)
		h.m = next
	}
	if !sawFinal || h.model().mode != modeConfirm || len(h.model().plans) != 4 {
		t.Errorf("final %v mode %v plans %d", sawFinal, h.model().mode, len(h.model().plans))
	}
}
