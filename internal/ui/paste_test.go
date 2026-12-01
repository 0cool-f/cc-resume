package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPasteIntoSessionSearch(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("/")
	h.send(tea.PasteMsg{Content: "zzz-no-such-title"})
	m := h.model()
	if m.input.Value() != "zzz-no-such-title" || m.query != "zzz-no-such-title" || len(m.view) != 0 {
		t.Errorf("input %q, query %q, %d rows", m.input.Value(), m.query, len(m.view))
	}
}

func TestPasteIsSingleLineAndFreeOfControlCharacters(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("/")
	h.send(tea.PasteMsg{Content: "a\r\nb\tc\x1b[31m\x07d\u202ee\n"})
	got := h.model().input.Value()
	if strings.ContainsAny(got, "\r\n\t\x1b\x07\u202e") {
		t.Errorf("value %q holds control characters", got)
	}
	if !strings.HasPrefix(got, "a b c") {
		t.Errorf("value %q", got)
	}
}

func TestPasteIntoTextDepthSearchWaitsForEnter(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("/", "tab")
	h.send(tea.PasteMsg{Content: "hello"})
	m := h.model()
	if m.input.Value() != "hello" || m.query != "" {
		t.Errorf("input %q, query %q", m.input.Value(), m.query)
	}
}

func TestPasteIntoMemoriesFilter(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2", "/")
	h.send(tea.PasteMsg{Content: "senior engineer who"})
	if len(h.model().mem.view) != 1 || h.memFile() != "-tmp-demo/user_role.md" {
		t.Errorf("filter after paste: %d rows, cursor %s", len(h.model().mem.view), h.memFile())
	}
}

func TestPasteIntoOrphansFilter(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("3", "/")
	h.send(tea.PasteMsg{Content: "no-such-orphan-xyz"})
	m := h.model()
	if m.input.Value() != "no-such-orphan-xyz" || m.orph.list.query != "no-such-orphan-xyz" {
		t.Errorf("input %q, query %q", m.input.Value(), m.orph.list.query)
	}
}

func TestPasteIntoRename(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("R")
	if h.model().mode != modeRename {
		t.Fatal("rename prompt did not open")
	}
	h.send(tea.PasteMsg{Content: "new\ntitle"})
	if got := h.model().input.Value(); !strings.HasSuffix(got, "new title") {
		t.Errorf("rename input %q", got)
	}
}

func TestPasteOutsideAnInputIsIgnored(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	before := h.model()
	for _, tabKey := range []string{"1", "2", "3", "4"} {
		h.press(tabKey)
		h.send(tea.PasteMsg{Content: "dqx?/\n2q"})
		m := h.model()
		if m.mode != modeNormal || h.quit || m.input.Value() != "" || len(m.selected) != 0 {
			t.Errorf("tab key %s: a paste acted: mode %v, input %q", tabKey, m.mode, m.input.Value())
		}
	}
	h.press("1")
	if len(h.model().view) != len(before.view) {
		t.Error("a paste changed the list")
	}
	for _, keys := range [][]string{{"?"}, {"d"}, {"e"}} {
		h.press("1")
		h.press(keys...)
		mode := h.model().mode
		h.send(tea.PasteMsg{Content: "y\nq"})
		if h.model().mode != mode || h.quit {
			t.Errorf("keys %v: a paste changed the dialog", keys)
		}
		h.press("esc")
	}
}
