package ui

import (
	"regexp"
	"strings"
	"testing"

	"cc-resume/internal/store"

	"github.com/charmbracelet/x/ansi"
)

// runeCol returns the cell column of the first occurrence of sub in line.
func runeCol(line, sub string) int {
	before, _, ok := strings.Cut(line, sub)
	if !ok {
		return -1
	}
	return ansi.StringWidth(before)
}

// listLines returns the screen lines of the first list row and the header.
func listLines(h *harness) (header, row string) {
	lines := strings.Split(h.screen(), "\n")
	for i, l := range lines {
		if strings.Contains(l, "DATE") && strings.Contains(l, "TITLE") {
			return l, lines[i+1]
		}
	}
	h.t.Fatalf("no header row:\n%s", h.screen())
	return "", ""
}

func TestSessionsHeaderAlignsWithRows(t *testing.T) {
	t.Parallel()
	dateRe := regexp.MustCompile(`\d\d/\d\d (\d\d:\d\d|\d{4})`)
	borderRe := regexp.MustCompile("[│┃]")
	for _, w := range []int{140, 120, 80, 60} {
		h := newHarness(t, copyFixtures(t), w, 40)
		hdr, row := listLines(h)
		loc := dateRe.FindStringIndex(row)
		if loc == nil {
			t.Fatalf("w=%d: no date in row %q", w, row)
		}
		if got, want := runeCol(hdr, "DATE"), ansi.StringWidth(row[:loc[0]]); got != want {
			t.Errorf("w=%d: DATE at %d, date column at %d\n%s\n%s", w, got, want, hdr, row)
		}
		if got, want := ansi.StringWidth(strings.TrimRight(borderRe.Split(hdr, -1)[1], " ")), ansi.StringWidth(strings.TrimRight(borderRe.Split(row, -1)[1], " ")); got != want {
			t.Errorf("w=%d: SIZE ends at %d, size column at %d\n%s\n%s", w, got, want, hdr, row)
		}
	}
}

func TestSessionColumnsDropProjectWhenNarrow(t *testing.T) {
	t.Parallel()
	m := New(Config{}, nil)
	if c := m.sessCols(120); c.proj == 0 || c.title < sessMinProj {
		t.Errorf("wide cols = %+v", c)
	}
	if c := m.sessCols(36); c.proj != 0 || c.title < 8 {
		t.Errorf("narrow cols = %+v", c)
	}
	m.sec.ch = make(chan store.SecretEvent)
	if c := m.sessCols(120); c.sec != sessSecW {
		t.Errorf("secret column = %d", c.sec)
	}
}

func TestHeaderClickSortsAndNeverMovesCursor(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	list, _ := h.model().paneRects()
	before := h.curID()
	y := list.y + 1
	cols := h.model().sessCols(list.w - 2)
	projX := list.x + 1 + sessPrefixW + cols.sec + sessDateW + 1
	h.click(projX+1, y)
	if h.model().sort != sortProject {
		t.Errorf("PROJECT click: sort = %v", h.model().sort)
	}
	h.click(list.x+list.w-3, y)
	if h.model().sort != sortSize {
		t.Errorf("SIZE click: sort = %v", h.model().sort)
	}
	h.click(list.x+1+sessPrefixW+1, y)
	if h.model().sort != sortDate {
		t.Errorf("DATE click: sort = %v", h.model().sort)
	}
	h.click(list.x+1+sessPrefixW+cols.sec+sessDateW+1+cols.proj+3, y) // TITLE
	if h.model().sort != sortDate || h.curID() != before {
		t.Errorf("TITLE click changed sort or cursor")
	}
}

func TestOtherListsHaveHeaders(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2")
	for _, want := range []string{"PROJECT", "NAME", "TYPE", "IDX", "MODIFIED", "DESCRIPTION"} {
		if !strings.Contains(h.screen(), want) {
			t.Errorf("memories header lacks %q", want)
		}
	}
	h.press("3")
	for _, want := range []string{"KIND", "NAME", "FILES", "SIZE", "MODIFIED"} {
		if !strings.Contains(h.screen(), want) {
			t.Errorf("orphans header lacks %q", want)
		}
	}
	h.press("4")
	for _, want := range []string{"category", "project", "month"} {
		if !strings.Contains(h.screen(), want) {
			t.Errorf("stats header lacks %q", want)
		}
	}
}

func TestSecretMarkerHasSpaces(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	scr := h.screen()
	if !regexp.MustCompile(`⚠ \d+ `).MatchString(scr) {
		t.Errorf("marker lacks spacing:\n%s", scr)
	}
	for _, n := range []int{0, 4, 42, 100} {
		if w := ansi.StringWidth(secretMark(n)); w != sessSecW {
			t.Errorf("secretMark(%d) is %d cells, want %d", n, w, sessSecW)
		}
	}
	if !strings.HasPrefix(glyphSlot("●"), "● ") {
		t.Error("glyph slot lacks the trailing space")
	}
}

func TestPreviewTopLoadsEveryExchange(t *testing.T) {
	t.Parallel()
	for _, top := range []string{"g", "home"} {
		dir := copyFixtures(t)
		id := writeLong(t, dir, 120)
		h := newHarness(t, dir, 120, 30)
		h.press("/")
		h.typeText("question")
		h.press("enter")
		if h.curID() != id || h.model().hidden == 0 {
			t.Fatalf("expected a long session with hidden exchanges, hidden=%d", h.model().hidden)
		}
		h.press("tab", top)
		m := h.model()
		if m.hidden != 0 || !m.vp.AtTop() || m.toTop {
			t.Errorf("%s: hidden=%d atTop=%v toTop=%v", top, m.hidden, m.vp.AtTop(), m.toTop)
		}
		if !strings.Contains(h.screen(), "question number 0") {
			t.Errorf("%s: first exchange not visible", top)
		}
		for _, bottom := range []string{"G", "end"} {
			h.press(bottom)
			if !h.model().vp.AtBottom() || !strings.Contains(h.screen(), "answer number 119") {
				t.Errorf("%s did not reach the end", bottom)
			}
			h.press(top)
			if !h.model().vp.AtTop() {
				t.Errorf("%s again did not return to the top", top)
			}
		}
	}
}

func TestPreviewTopInAgentView(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("A", "enter")
	if p.model().sub == nil {
		t.Fatal("agent view not open")
	}
	p.press("G")
	if !p.model().vp.AtBottom() {
		t.Error("G did not reach the bottom of the agent view")
	}
	p.press("home")
	if !p.model().vp.AtTop() {
		t.Error("Home did not reach the top of the agent view")
	}
}

func TestPreviewHelpLineFits(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, Secrets: true, StaticCursor: true, NoAnim: true}, sessions)
	m.previewFocus = true
	check := func(label string) {
		h := m.tabHelp()
		if w := len([]rune(h)); w > 120 {
			t.Errorf("%s: preview help is %d cells", label, w)
		}
		if !strings.Contains(h, "g/Home top") || !strings.Contains(h, "G/End bottom") {
			t.Errorf("%s: preview help lacks the jump keys: %q", label, h)
		}
	}
	check("sessions")
	m.sub = &subState{}
	check("agent view")
	m.sub = nil
	for _, tb := range []tab{tabMemories, tabOrphans} {
		m.tab = tb
		check(tabNames[tb])
	}
}
