package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"cc-resume/internal/store"
)

// pagingKey builds the key press for a navigation key name.
func pagingKey(k string) tea.KeyPressMsg {
	switch k {
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+d":
		return tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	}
	return keyMsg(k)
}

// writeMemories adds n memory files to one project of dir.
func writeMemories(t *testing.T, dir string, n int) {
	t.Helper()
	md := filepath.Join(dir, "projects", "-tmp-pagemem", "memory")
	if err := os.MkdirAll(md, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		body := fmt.Sprintf("---\nname: note-%03d\ndescription: \"note %d\"\ntype: feedback\n---\n\nbody %d\n", i, i, i)
		if err := os.WriteFile(filepath.Join(md, fmt.Sprintf("note_%03d.md", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// writeOrphans adds n orphaned file-history directories to dir.
func writeOrphans(t *testing.T, dir string, n int) {
	t.Helper()
	for i := range n {
		d := filepath.Join(dir, "file-history", fmt.Sprintf("bbbbbbbb-0000-4000-8000-%012d", i))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// pagingList is the paged state of the list shown by the active tab or picker.
type pagingList struct {
	cursor, top, n, rows int
}

func (h *harness) pagingState(picker bool) pagingList {
	m := h.model()
	if picker {
		return pagingList{m.picker.cursor, m.picker.top, m.picker.len(), m.pickerRows()}
	}
	if ls, n := m.otherList(); ls != nil {
		return pagingList{ls.cursor, ls.top, n, m.listRows()}
	}
	return pagingList{m.cursor, m.top, len(m.view), m.listRows()}
}

// checkPaging asserts the cursor is a valid row inside the visible window and
// that the rendered screen agrees: one cursor row, and indicators counting the
// hidden rows.
func (h *harness) checkPaging(picker bool, step string) {
	h.t.Helper()
	s := h.pagingState(picker)
	if s.n == 0 {
		return
	}
	if s.cursor < 0 || s.cursor >= s.n {
		h.t.Fatalf("%s: cursor %d outside [0,%d)", step, s.cursor, s.n)
	}
	if s.cursor < s.top || s.cursor >= s.top+s.rows {
		h.t.Fatalf("%s: cursor %d outside window [%d,%d)", step, s.cursor, s.top, s.top+s.rows)
	}
	if s.top < 0 || s.top > max(s.n-s.rows, 0) {
		h.t.Fatalf("%s: top %d outside [0,%d]", step, s.top, max(s.n-s.rows, 0))
	}
	scr := h.screen()
	lines := strings.Split(scr, "\n")
	if len(lines) > h.model().height || (!picker && len(lines) != h.model().height) {
		h.t.Fatalf("%s: screen has %d lines, want %d", step, len(lines), h.model().height)
	}
	above, below := s.top, max(s.n-s.top-s.rows, 0)
	var up, down string
	if picker {
		for _, l := range lines {
			switch t := strings.TrimSpace(l); {
			case strings.HasPrefix(t, "▲"):
				up = t
			case strings.HasPrefix(t, "▼"):
				down = t
			}
		}
	} else {
		list, _ := h.model().paneRects()
		cut := func(y int) string { return string([]rune(lines[y])[list.x : list.x+list.w]) }
		up, down = cut(list.y), cut(list.y+list.h-1)
	}
	if above > 0 != strings.Contains(up, "▲") || (above > 0 && !strings.Contains(up, "▲ "+fmt.Sprint(above))) {
		h.t.Fatalf("%s: upper indicator %q, want ▲ %d:\n%s", step, up, above, scr)
	}
	if below > 0 != strings.Contains(down, "▼") || (below > 0 && !strings.Contains(down, "▼ "+fmt.Sprint(below))) {
		h.t.Fatalf("%s: lower indicator %q, want ▼ %d:\n%s", step, down, below, scr)
	}
	if picker {
		cur := 0
		for _, l := range lines {
			if strings.HasPrefix(l, "> ") {
				cur++
			}
		}
		if cur != 1 {
			h.t.Fatalf("%s: %d cursor rows on screen:\n%s", step, cur, scr)
		}
	}
}

func (h *harness) pageKey(k string) { h.send(pagingKey(k)) }

// pageThrough pages to the end and back with every paging key and checks the
// invariants after each press.
func (h *harness) pageThrough(picker bool, name string) {
	h.t.Helper()
	for _, pair := range [][2]string{{"pgdown", "pgup"}, {"ctrl+d", "ctrl+u"}} {
		s0 := h.pagingState(picker)
		for i := 0; i < s0.n+3; i++ {
			h.pageKey(pair[0])
			h.checkPaging(picker, fmt.Sprintf("%s %s #%d", name, pair[0], i))
		}
		if s := h.pagingState(picker); s.cursor != s.n-1 {
			h.t.Fatalf("%s: %s did not reach the last row: %+v", name, pair[0], s)
		}
		for i := 0; i < s0.n+3; i++ {
			h.pageKey(pair[1])
			h.checkPaging(picker, fmt.Sprintf("%s %s #%d", name, pair[1], i))
		}
		if s := h.pagingState(picker); s.cursor != 0 || s.top != 0 {
			h.t.Fatalf("%s: %s did not return to the top: %+v", name, pair[1], s)
		}
	}
	for _, k := range []string{"end", "home", "G", "g"} {
		h.pageKey(k)
		h.checkPaging(picker, name+" "+k)
	}
}

func TestPagingLists(t *testing.T) {
	t.Parallel()
	sizes := []struct{ sess, mem, orph int }{{3, 0, 0}, {60, 45, 40}, {0, 12, 12}}
	for _, sz := range sizes {
		for _, dim := range [][2]int{{160, 45}, {100, 30}, {100, 14}, {60, 40}} {
			name := fmt.Sprintf("s%d_m%d_o%d_%dx%d", sz.sess, sz.mem, sz.orph, dim[0], dim[1])
			t.Run(name, func(t *testing.T) {
				dir := copyFixtures(t)
				writeMany(t, dir, sz.sess)
				writeMemories(t, dir, sz.mem)
				writeOrphans(t, dir, sz.orph)
				fixedMtimes(t, dir)
				h := newHarness(t, dir, dim[0], dim[1])
				h.pageThrough(false, "sessions")
				h.press("2")
				h.pageThrough(false, "memories")
				h.press("3")
				h.pageThrough(false, "orphans")
			})
		}
	}
}

// TestPagingExactPage sizes the list to exactly one page and one row more.
func TestPagingExactPage(t *testing.T) {
	t.Parallel()
	rows := newHarness(t, copyFixtures(t), 120, 30).model().listRows()
	for _, extra := range []int{-1, 0, 1} {
		dir := copyFixtures(t)
		writeMemories(t, dir, 1)
		h := newHarness(t, dir, 120, 30)
		h.press("2")
		have := len(h.model().mem.view)
		dir = copyFixtures(t)
		writeMemories(t, dir, 1+max(rows+extra-have, 0))
		fixedMtimes(t, dir)
		h = newHarness(t, dir, 120, 30)
		h.press("2")
		h.pageThrough(false, fmt.Sprintf("memories extra=%d", extra))
	}
}

func TestPagingPickers(t *testing.T) {
	t.Parallel()
	for _, dim := range [][2]int{{160, 45}, {100, 30}, {100, 12}} {
		for _, n := range []int{2, 9, 40} {
			name := fmt.Sprintf("n%d_%dx%d", n, dim[0], dim[1])
			t.Run(name, func(t *testing.T) {
				h := newHarness(t, copyFixtures(t), dim[0], dim[1])
				m := h.model()
				links := make([]store.Link, n)
				agents := make([]store.Subagent, n)
				projects := make([]store.GroupStat, n)
				for i := range links {
					links[i] = store.Link{Kind: store.LinkContinuedIn, ID: fmt.Sprintf("%08d-0000", i), Found: true}
					agents[i] = store.Subagent{ID: fmt.Sprintf("agent-%04d", i), Size: 100}
					projects[i] = store.GroupStat{Key: fmt.Sprintf("/tmp/p%03d", i), Sessions: 1}
				}
				for _, pk := range []pickerState{
					{kind: pickLinks, links: links},
					{kind: pickAgents, agents: agents},
					{kind: pickProjects, projects: projects, filterable: true},
				} {
					m.picker = pk
					m.picker.refilter()
					m.mode = modePicker
					h.m = *m
					h.pageThrough(true, fmt.Sprintf("picker kind %d", pk.kind))
					h.press("esc")
					m = h.model()
				}
			})
		}
	}
}

func TestPagingStats(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeMany(t, dir, 60)
	fixedMtimes(t, dir)
	for _, dim := range [][2]int{{160, 45}, {100, 14}} {
		h := newHarness(t, dir, dim[0], dim[1])
		h.press("4")
		for range 80 {
			h.pageKey("pgdown")
			m := h.model()
			n, rows := len(m.statRows()), m.statsPaneRows()
			if m.stats.top < 0 || m.stats.top > max(n-rows, 0) {
				t.Fatalf("stats top %d outside [0,%d]", m.stats.top, max(n-rows, 0))
			}
		}
		for range 80 {
			h.pageKey("pgup")
		}
		if h.model().stats.top != 0 {
			t.Fatalf("stats did not return to the top")
		}
	}
}

func TestPagingHelp(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 100, 14)
	h.press("?")
	for range 40 {
		h.pageKey("pgdown")
		m := h.model()
		n := len(m.helpLines(newPalette(true)))
		if m.helpTop < 0 || m.helpTop > n-m.dialogRows(n) {
			t.Fatalf("help top %d outside range", m.helpTop)
		}
		if got := len(strings.Split(h.screen(), "\n")); got != 14 {
			t.Fatalf("help changed screen height to %d", got)
		}
	}
	for range 40 {
		h.pageKey("pgup")
	}
	if h.model().helpTop != 0 {
		t.Fatal("help did not return to the top")
	}
}

// TestPagingMouseAgreesWithWindow clicks every visible row after paging and
// expects the cursor on that row.
func TestPagingMouseAgreesWithWindow(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeMany(t, dir, 60)
	writeMemories(t, dir, 45)
	writeOrphans(t, dir, 40)
	fixedMtimes(t, dir)
	for _, dim := range [][2]int{{160, 45}, {100, 30}} {
		h := newHarness(t, dir, dim[0], dim[1])
		for _, tb := range []string{"1", "2", "3"} {
			h.press(tb)
			for range 3 {
				h.pageKey("pgdown")
			}
			list, _ := h.model().paneRects()
			s := h.pagingState(false)
			for r := 0; r < min(s.rows, s.n-s.top); r++ {
				h.click(list.x+3, list.y+2+r)
				if got := h.pagingState(false).cursor; got != s.top+r {
					t.Fatalf("tab %s click row %d: cursor %d, want %d", tb, r, got, s.top+r)
				}
				if got := h.pagingState(false).top; got != s.top {
					t.Fatalf("click scrolled the list")
				}
			}
			h.wheel(list.x+3, list.y+3, false)
			h.checkPaging(false, "wheel down "+tb)
			h.wheel(list.x+3, list.y+3, true)
			h.checkPaging(false, "wheel up "+tb)
		}
	}
}
