package ui

import (
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	"github.com/charmbracelet/x/ansi"
)

func TestFindingKeysFollowSecretScan(t *testing.T) {
	t.Parallel()
	for _, secrets := range []bool{false, true} {
		dir := copyFixtures(t)
		sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
		m := New(Config{ClaudeDir: dir, Secrets: secrets, StaticCursor: true, NoAnim: true}, sessions)
		m.tab = tabSessions
		m.previewFocus = true
		lines := map[string]string{"preview": m.previewHelp()}
		m.sub = &subState{}
		m.previewFocus = false
		lines["subagent"] = m.tabHelp()
		for name, h := range lines {
			if got := strings.Contains(h, "n/N finding"); got != secrets {
				t.Errorf("secrets=%v %s help=%q", secrets, name, h)
			}
		}
		m.sub = nil
		if !strings.Contains(m.tabHelp(), "e export") {
			t.Errorf("sessions help lacks e export: %q", m.tabHelp())
		}
	}
}

func TestSessionsHelpDropsExportAndRenameFirst(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, StaticCursor: true, NoAnim: true}, sessions)
	m.width = 120
	full := m.tabHelp()
	m.width = 90
	short := m.tabHelp()
	if !strings.Contains(full, "R rename") || strings.Contains(short, "R rename") || strings.Contains(short, "e export") {
		t.Errorf("full=%q short=%q", full, short)
	}
	if !strings.Contains(short, "⏎ resume") || !strings.Contains(short, "? help") {
		t.Errorf("short help lost essential keys: %q", short)
	}
}

func TestHelpOverlayListsNavigationKeys(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, Secrets: true, StaticCursor: true, NoAnim: true}, sessions)
	for tb := range tabCount {
		m.tab = tb
		_, entries := m.helpSections()
		var all strings.Builder
		for _, e := range entries {
			all.WriteString(e.keys + "\n")
		}
		for _, want := range []string{"ctrl+u/d", "F1"} {
			if !strings.Contains(all.String(), want) {
				t.Errorf("tab %d overlay lacks %q", tb, want)
			}
		}
		if tb != tabStats && !strings.Contains(all.String(), "shift+tab") {
			t.Errorf("tab %d overlay lacks shift+tab", tb)
		}
		if n := strings.Count(all.String(), "g / Home"); n > 1 {
			t.Errorf("tab %d lists g / Home %d times", tb, n)
		}
	}
	m.mode, m.width = modeHelp, 100
	if got := ansi.Strip(m.helpLine(newPalette(true))); !strings.Contains(got, "F1") {
		t.Errorf("help close line lacks F1: %q", got)
	}
}

func TestMemoriesSortCycle(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2")
	order := func() string {
		m := h.model()
		var keys []string
		for _, i := range m.mem.view {
			keys = append(keys, m.mem.items[i].Key())
		}
		return strings.Join(keys, "|")
	}
	scan := order()
	cur := h.model().memCurrent().Key()
	for i, want := range []struct {
		sort listSort
		ok   func(a, b store.Memory) bool
	}{
		{sortName, func(a, b store.Memory) bool { return strings.ToLower(a.Name) <= strings.ToLower(b.Name) }},
		{sortOtherSize, func(a, b store.Memory) bool { return a.Size >= b.Size }},
		{sortOtherDate, func(a, b store.Memory) bool { return !a.ModTime.Before(b.ModTime) }},
	} {
		h.press("s")
		m := h.model()
		if m.mem.list.sort != want.sort {
			t.Fatalf("step %d: sort=%d", i, m.mem.list.sort)
		}
		if !strings.Contains(m.tabListTitle(), "sort: "+want.sort.label(tabMemories)) {
			t.Errorf("title %q", m.tabListTitle())
		}
		for j := 1; j < len(m.mem.view); j++ {
			if a, b := m.mem.items[m.mem.view[j-1]], m.mem.items[m.mem.view[j]]; !want.ok(a, b) {
				t.Errorf("step %d: rows %d,%d out of order", i, j-1, j)
			}
		}
		if got := m.memCurrent().Key(); got != cur {
			t.Errorf("step %d: cursor moved off %q to %q", i, cur, got)
		}
	}
	h.press("s")
	if order() != scan {
		t.Errorf("the fourth press does not restore the scan order")
	}
	if strings.Contains(h.screen(), "not available") {
		t.Errorf("s answered not available on Memories")
	}
}

func TestOrphanBeforeGroupsByKindAndTiesOnPath(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := store.Orphan{Kind: store.OrphanTeams, Path: "/b", Name: "b", Size: 5, ModTime: t0}
	b := store.Orphan{Kind: store.OrphanTeams, Path: "/a", Name: "b", Size: 5, ModTime: t0}
	c := store.Orphan{Kind: store.OrphanTasks, Path: "/z", Name: "z", Size: 1, ModTime: t0.Add(-time.Hour)}
	for _, mode := range []listSort{sortScan, sortName, sortOtherSize, sortOtherDate} {
		if !orphBefore(mode, b, a) || orphBefore(mode, a, b) {
			t.Errorf("mode %d: equal rows are not ordered by path", mode)
		}
		if orphBefore(mode, a, c) || !orphBefore(mode, c, a) {
			t.Errorf("mode %d: kind grouping broken", mode)
		}
	}
}

func TestOrphansSortCycleSkipsSize(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("3")
	for _, want := range []listSort{sortName, sortOtherDate, sortScan} {
		h.press("s")
		if got := h.model().orph.list.sort; got != want {
			t.Fatalf("sort=%d, want %d", got, want)
		}
	}
}
