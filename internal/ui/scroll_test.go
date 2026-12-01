package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func plain(s string) string { return ansi.Strip(s) }

func TestScrollBordersNothingHidden(t *testing.T) {
	t.Parallel()
	bs := newPalette(true).muted
	for _, w := range []int{4, 10, 30, 80} {
		top := plain(topBorder(w, " Title ", scrollInfo{}, bs, roundBorder))
		bot := plain(bottomBorder(w, scrollInfo{}, bs, roundBorder))
		if strings.ContainsAny(top+bot, "▲▼") {
			t.Errorf("w=%d: indicator without hidden rows: %q %q", w, top, bot)
		}
		if ansi.StringWidth(bot) != w+2 || bot != "╰"+strings.Repeat("─", w)+"╯" {
			t.Errorf("w=%d: bottom border %q", w, bot)
		}
	}
}

func TestScrollBordersTopBottomBoth(t *testing.T) {
	t.Parallel()
	bs := newPalette(true).muted
	top := plain(topBorder(40, " Title ", scrollInfo{above: 7}, bs, roundBorder))
	if !strings.Contains(top, " ▲ 7 ─╮") || !strings.HasPrefix(top, "╭─ Title ") {
		t.Errorf("top only: %q", top)
	}
	if strings.Contains(plain(bottomBorder(40, scrollInfo{above: 7}, bs, roundBorder)), "▼") {
		t.Error("bottom indicator without rows below")
	}
	bot := plain(bottomBorder(40, scrollInfo{below: 12, showPct: true, pct: 45}, bs, roundBorder))
	if !strings.Contains(bot, " ▼ 12 · 45% ─╯") || !strings.HasPrefix(bot, "╰─") {
		t.Errorf("bottom only: %q", bot)
	}
	both := scrollInfo{above: 3, below: 4}
	if !strings.Contains(plain(topBorder(40, " T ", both, bs, roundBorder)), "▲ 3") || !strings.Contains(plain(bottomBorder(40, both, bs, roundBorder)), "▼ 4") {
		t.Error("both indicators expected")
	}
}

func TestScrollBordersOlder(t *testing.T) {
	t.Parallel()
	bs := newPalette(true).muted
	got := plain(topBorder(50, " T ", scrollInfo{above: 30, older: 80}, bs, roundBorder))
	if !strings.Contains(got, "▲ 30 · +80 older") {
		t.Errorf("older: %q", got)
	}
	got = plain(topBorder(50, " T ", scrollInfo{older: 80}, bs, roundBorder))
	if !strings.Contains(got, "▲ +80 older") {
		t.Errorf("older at the top: %q", got)
	}
}

func TestScrollBordersWidthPreserved(t *testing.T) {
	t.Parallel()
	bs := newPalette(true).muted
	titles := []string{"", " Sessions · sort: date ", " a very long title that never fits in a narrow pane ", " 日本語のタイトル "}
	infos := []scrollInfo{
		{above: 5}, {above: 1234, older: 80}, {older: 9}, {above: 3, older: 80, below: 4, showPct: true, pct: 99},
		{below: 12, showPct: true, pct: 45}, {below: 123456, showPct: true, pct: 1},
	}
	for w := 1; w <= 120; w++ {
		for _, title := range titles {
			for _, sc := range infos {
				top, bot := plain(topBorder(w, title, sc, bs, roundBorder)), plain(bottomBorder(w, sc, bs, roundBorder))
				wantTop := w + 2
				if w < 1 {
					wantTop = 3
				}
				if got := ansi.StringWidth(top); got != wantTop && w >= 3 {
					t.Fatalf("w=%d title=%q sc=%+v: top width %d: %q", w, title, sc, got, top)
				}
				if got := ansi.StringWidth(bot); got != w+2 {
					t.Fatalf("w=%d sc=%+v: bottom width %d: %q", w, sc, got, bot)
				}
			}
		}
	}
}

func TestScrollBordersShrinkToGlyph(t *testing.T) {
	t.Parallel()
	bs := newPalette(true).muted
	sc := scrollInfo{above: 1234, below: 1234, showPct: true, pct: 50}
	// " ▲ ─" is the bare form: 4 cells besides the title cell.
	top := plain(topBorder(6, " T ", sc, bs, roundBorder))
	if !strings.Contains(top, "▲") || strings.Contains(top, "1234") {
		t.Errorf("narrow top: %q", top)
	}
	bot := plain(bottomBorder(5, sc, bs, roundBorder))
	if !strings.Contains(bot, "▼") || strings.Contains(bot, "1234") {
		t.Errorf("narrow bottom: %q", bot)
	}
	if strings.Contains(plain(bottomBorder(3, sc, bs, roundBorder)), "▼") {
		t.Error("indicator must disappear when not even the glyph fits")
	}
	mid := plain(bottomBorder(14, sc, bs, roundBorder))
	if !strings.Contains(mid, "▼ 1234") || strings.Contains(mid, "%") {
		t.Errorf("mid-width bottom drops only the percentage: %q", mid)
	}
}

func TestScrollTitleCollision(t *testing.T) {
	t.Parallel()
	bs := newPalette(true).muted
	title := " Sessions · sort: date "
	got := plain(topBorder(34, title, scrollInfo{above: 30, older: 80}, bs, roundBorder))
	if !strings.HasSuffix(got, "▲ 30 · +80 older ─╮") && !strings.Contains(got, "▲ 30 ─╮") {
		t.Errorf("indicator lost: %q", got)
	}
	if !strings.HasPrefix(got, "╭─ Sessions") {
		t.Errorf("title must keep its start: %q", got)
	}
	long := plain(topBorder(34, title, scrollInfo{above: 30}, bs, roundBorder))
	if !strings.Contains(long, "▲ 30") || !strings.HasPrefix(long, "╭─ Sessions") {
		t.Errorf("title and indicator collide: %q", long)
	}
	if ansi.StringWidth(got) != 36 || ansi.StringWidth(long) != 36 {
		t.Errorf("widths: %d %d", ansi.StringWidth(got), ansi.StringWidth(long))
	}
	short := plain(topBorder(30, " T ", scrollInfo{above: 3}, bs, roundBorder))
	if !strings.HasPrefix(short, "╭─ T ") || !strings.Contains(short, "▲ 3") {
		t.Errorf("short title is not truncated: %q", short)
	}
}

func TestScrollDimHint(t *testing.T) {
	t.Parallel()
	p := newPalette(true)
	got := plain(dimHint(p, 20, scrollInfo{below: 5}.downCandidates()))
	if ansi.StringWidth(got) != 20 || !strings.HasSuffix(got, "▼ 5 ") {
		t.Errorf("hint %q", got)
	}
	if dimHint(p, 20, nil) != "" {
		t.Error("no hint without hidden rows")
	}
}

// writeMany adds n one-exchange sessions to dir.
func writeMany(t *testing.T, dir string, n int) {
	t.Helper()
	proj := filepath.Join(dir, "projects", "-tmp-many")
	os.MkdirAll(proj, 0o755)
	for i := range n {
		id := fmt.Sprintf("ffffffff-0000-4000-8000-%012d", i)
		ts := time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05.000Z")
		u, _ := json.Marshal(map[string]any{"type": "user", "timestamp": ts, "cwd": "/tmp/many", "sessionId": id,
			"message": map[string]any{"role": "user", "content": fmt.Sprintf("many %d", i)}})
		a, _ := json.Marshal(map[string]any{"type": "assistant", "timestamp": ts, "cwd": "/tmp/many", "sessionId": id,
			"message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "ok"}}}})
		if err := os.WriteFile(filepath.Join(proj, id+".jsonl"), []byte(string(u)+"\n"+string(a)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScrollSessionsList(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeMany(t, dir, 40)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 160, 45)
	scr := h.screen()
	if !strings.Contains(scr, "▼ ") {
		t.Fatalf("list with hidden rows below lacks ▼:\n%s", scr)
	}
	if strings.Contains(strings.Split(scr, "\n")[bodyTop], "▲") {
		t.Errorf("no rows above at the top:\n%s", scr)
	}
	h.press("G")
	m := h.model()
	scr = h.screen()
	top := strings.Split(scr, "\n")[bodyTop]
	if want := fmt.Sprintf("▲ %d", m.top); !strings.Contains(top, want) {
		t.Errorf("list top border lacks %q: %q", want, top)
	}
	list, _ := m.paneRects()
	bottom := strings.Split(scr, "\n")[list.y+list.h-1]
	if strings.Contains(bottom, "▼") {
		t.Errorf("last row visible, no ▼ expected: %q", bottom)
	}
	if got := ansi.StringWidth(top); got != 160 {
		t.Errorf("top line width %d", got)
	}
}

func TestScrollPreviewOlder(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	id := writeLong(t, dir, 120)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 160, 45)
	for i := 0; h.curID() != id && i < 50; i++ {
		h.press("j")
	}
	if h.curID() != id {
		t.Fatal("long session not reachable")
	}
	scr := h.screen()
	_, prev := h.model().paneRects()
	top := strings.Split(scr, "\n")[prev.y]
	bottom := strings.Split(scr, "\n")[prev.y+prev.h-1]
	if !strings.Contains(top, "+80 older") || !strings.Contains(top, "▲") {
		t.Errorf("preview top border lacks the unloaded exchanges: %q", top)
	}
	if strings.Contains(bottom, "▼") {
		t.Errorf("preview opens at the bottom: %q", bottom)
	}
	h.press("tab", "G", "g")
	if h.model().hidden != 0 {
		t.Fatalf("g must load every exchange, hidden=%d", h.model().hidden)
	}
	scr = h.screen()
	top = strings.Split(scr, "\n")[prev.y]
	bottom = strings.Split(scr, "\n")[prev.y+prev.h-1]
	if strings.Contains(top, "▲") || strings.Contains(top, "older") {
		t.Errorf("at the very top nothing is above: %q", top)
	}
	if !strings.Contains(bottom, "▼") || !strings.Contains(bottom, "%") {
		t.Errorf("preview bottom lacks ▼ and the percentage: %q", bottom)
	}
	if got := ansi.StringWidth(bottom); got != prev.w+prev.x {
		t.Errorf("bottom line width %d", got)
	}
}

func TestScrollStatsOverflow(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeMany(t, dir, 3)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 100, 22)
	h.press("4")
	lines := strings.Split(h.screen(), "\n")
	r := h.model().statsRect()
	if !strings.Contains(lines[r.y+r.h-1], "▼") {
		t.Errorf("stats page taller than the pane lacks ▼:\n%s", h.screen())
	}
	h.press("G")
	lines = strings.Split(h.screen(), "\n")
	if !strings.Contains(lines[r.y], "▲") {
		t.Errorf("scrolled stats page lacks ▲:\n%s", h.screen())
	}
	if strings.Contains(lines[r.y+r.h-1], "▼") {
		t.Errorf("stats page at its end shows ▼:\n%s", h.screen())
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > 100 {
			t.Errorf("line too wide: %q", l)
		}
	}
}

func TestScrollStatsFitsHasNoIndicator(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 100, 60)
	h.press("4")
	if s := h.screen(); strings.ContainsAny(s, "▲▼") {
		t.Errorf("fitting stats page shows an indicator:\n%s", s)
	}
}

func TestScrollPicker(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 100, 16)
	m := h.model()
	links := make([]store.Link, 30)
	for i := range links {
		links[i] = store.Link{Kind: store.LinkContinuedIn, ID: fmt.Sprintf("%08d-0000", i), Found: true}
	}
	m.picker = pickerState{kind: pickLinks, links: links}
	m.mode = modePicker
	h.m = *m
	lines := strings.Split(h.screen(), "\n")
	n := len(lines)
	if !strings.Contains(lines[n-2], "▼ ") {
		t.Errorf("picker with hidden entries lacks ▼ above the help line:\n%s", h.screen())
	}
	if strings.Contains(lines[bodyTop+2], "▲") {
		t.Errorf("picker at the top shows ▲")
	}
	h.press("G")
	lines = strings.Split(h.screen(), "\n")
	if !strings.Contains(lines[bodyTop+2], "▲ ") {
		t.Errorf("scrolled picker lacks ▲:\n%s", h.screen())
	}
	if strings.Contains(lines[len(lines)-2], "▼") {
		t.Errorf("picker at the end shows ▼")
	}
	if len(lines) != 16 {
		t.Errorf("picker changed the screen height: %d", len(lines))
	}
}

func TestScrollHelpOverlay(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 100, 20)
	h.press("?")
	lines := strings.Split(h.screen(), "\n")
	if len(lines) != 20 {
		t.Fatalf("screen height %d", len(lines))
	}
	if !strings.Contains(lines[len(lines)-2], "▼ ") || strings.Contains(h.screen(), "▲") {
		t.Errorf("help overlay at the top:\n%s", h.screen())
	}
	h.press("G")
	if h.model().mode != modeHelp {
		t.Fatal("G must scroll, not close, an overflowing help")
	}
	scr := h.screen()
	if !strings.Contains(scr, "▲ ") || strings.Contains(scr, "▼") || !strings.Contains(scr, "quit") {
		t.Errorf("help overlay at the end:\n%s", scr)
	}
	h.press("x")
	if h.model().mode != modeHelp {
		t.Error("an unrelated key must not close the help")
	}
	h.press("q")
	if h.model().mode != modeNormal || h.quit {
		t.Error("q closes the help without quitting")
	}
}

func TestScrollHelpFitsIgnoresOtherKeys(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 100, 60)
	h.press("f1")
	if strings.ContainsAny(h.screen(), "▲▼") {
		t.Error("fitting help shows an indicator")
	}
	h.press("j")
	if h.model().mode != modeHelp {
		t.Error("a fitting help ignores other keys")
	}
	h.press("f1")
	if h.model().mode != modeNormal {
		t.Error("F1 closes the help")
	}
}

func TestScrollRulesDialogOverflow(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 100, 12)
	h.press("r")
	lines := strings.Split(h.screen(), "\n")
	if len(lines) != 12 {
		t.Fatalf("screen height %d", len(lines))
	}
	h.press("j", "j", "j", "j", "j", "j")
	scr := h.screen()
	if !strings.Contains(scr, "has secrets") || !strings.Contains(scr, "▲") {
		t.Errorf("cursor row must stay visible in a short rules dialog:\n%s", scr)
	}
}

func TestScrollMouseHitTestingUnchanged(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeMany(t, dir, 40)
	h := newHarness(t, dir, 160, 45)
	list, _ := h.model().paneRects()
	h.click(5, list.y+2+3)
	if h.model().cursor != 3 {
		t.Errorf("click on the fourth row moved the cursor to %d", h.model().cursor)
	}
	h.send(tea.MouseClickMsg{X: list.x + list.w - 3, Y: list.y, Button: tea.MouseLeft})
	if h.model().cursor != 3 {
		t.Error("a click on the top border indicator must not move the cursor")
	}
}
