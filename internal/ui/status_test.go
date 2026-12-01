package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const (
	stLive   = "10000000-0000-4000-8000-000000000001" // live, continued: live wins
	stStub   = "72018e3b-2899-416f-85ea-18a314809296" // metadata records only
	stEmpty  = "30000000-0000-4000-8000-000000000003" // only an injected user record
	stCont   = "40000000-0000-4000-8000-000000000004" // continued in the stub
	stPlain  = "50000000-0000-4000-8000-000000000005" // continues in the live session
	stClean  = "60000000-0000-4000-8000-000000000006"
	stWindow = 180
)

// writeStatusTree builds a claude dir holding one session per status.
func writeStatusTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	proj := filepath.Join(dir, "projects", "-tmp-st")
	os.MkdirAll(proj, 0o755)
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	ts := func(h int) string {
		return time.Date(2026, 6, 1, h, 0, 0, 0, time.UTC).Format("2006-01-02T15:04:05.000Z")
	}
	rec := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }
	user := func(id string, h int, text string) string {
		return rec(map[string]any{"type": "user", "timestamp": ts(h), "cwd": "/tmp/st", "sessionId": id,
			"message": map[string]any{"role": "user", "content": text}})
	}
	title := func(id, text string) string {
		return rec(map[string]any{"type": "ai-title", "aiTitle": text, "sessionId": id})
	}
	cont := func(id, to string) string {
		return rec(map[string]any{"type": "continued-in", "sessionId": id, "continuedInSessionId": to})
	}
	write := func(id string, lines ...string) {
		if err := os.WriteFile(filepath.Join(proj, id+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(stLive, user(stLive, 9, "live prompt"), cont(stLive, stClean))
	write(stStub, title(stStub, "stub title"), rec(map[string]any{"type": "agent-name", "agentName": "worker", "sessionId": stStub}))
	write(stEmpty, user(stEmpty, 10, "<command-name>/clear</command-name>"), title(stEmpty, "empty title"))
	write(stCont, user(stCont, 11, "continued prompt"), cont(stCont, stStub))
	write(stPlain, user(stPlain, 12, "plain prompt"), cont(stPlain, stLive))
	write(stClean, user(stClean, 13, "clean prompt"))
	fixed := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	os.Chtimes(filepath.Join(proj, stStub+".jsonl"), fixed, fixed)
	fh := filepath.Join(dir, "file-history", stStub)
	os.MkdirAll(fh, 0o755)
	os.WriteFile(filepath.Join(fh, "f@v1"), make([]byte, 3000), 0o644)
	body := fmt.Sprintf(`{"sessionId":%q,"pid":%d}`, stLive, os.Getpid())
	os.WriteFile(filepath.Join(dir, "sessions", "1.json"), []byte(body), 0o644)
	return dir
}

func newStatusHarness(t *testing.T, w int) *harness {
	t.Helper()
	return newHarness(t, writeStatusTree(t), w, 45)
}

// rowOf returns the screen line of the list row whose title contains text.
func rowOf(t *testing.T, scr, text string) string {
	t.Helper()
	for l := range strings.SplitSeq(scr, "\n") {
		if !strings.HasPrefix(l, "╭") && !strings.HasPrefix(l, "┏") && strings.Contains(l, text) {
			return l
		}
	}
	t.Fatalf("no row with %q:\n%s", text, scr)
	return ""
}

func TestStatusMarkersAndPriority(t *testing.T) {
	t.Parallel()
	h := newStatusHarness(t, stWindow)
	h.goTo(stClean) // park the cursor on a plain row so every other row is unselected
	scr := h.screen()
	for _, c := range []struct{ title, glyph string }{
		{"live prompt", "●"}, // live beats continued
		{"stub title", "○"},
		{"empty title", "○"},
		{"continued prompt", "●"},
		{"plain prompt", "●"}, // continued: its target is the live session
		{"clean prompt", " "},
	} {
		row := rowOf(t, scr, c.title)
		if !strings.Contains(row, "┃  "+c.glyph+" ") && !strings.Contains(row, "│  "+c.glyph+" ") {
			t.Errorf("%s: row %q lacks glyph %q", c.title, row, c.glyph)
		}
	}
}

func TestStatusColors(t *testing.T) {
	t.Parallel()
	for _, dark := range []bool{true, false} {
		h := newStatusHarness(t, stWindow)
		m := h.model()
		m.cfg.Dark = dark
		h.m = *m
		h.goTo(stClean)
		raw := h.model().View().Content
		p := newPalette(dark)
		for _, c := range []struct {
			title string
			want  string
		}{
			{"live prompt", p.green.Render(glyphSlot("●"))},
			{"stub title", p.muted.Render(glyphSlot("○"))},
			{"empty title", p.muted.Render(glyphSlot("○"))},
			{"continued prompt", p.blue.Render(glyphSlot("●"))},
		} {
			if row := rowOf(t, raw, c.title); !strings.Contains(row, c.want) {
				t.Errorf("dark=%v %s: row lacks the styled glyph %q", dark, c.title, c.want)
			}
		}
		if p.blue.Render("●") == p.green.Render("●") || p.blue.Render("●") == p.muted.Render("●") {
			t.Errorf("dark=%v: blue is not distinct", dark)
		}
	}
}

func TestStatusHintInStatusBar(t *testing.T) {
	t.Parallel()
	h := newStatusHarness(t, stWindow)
	status := func() string { return strings.Split(h.screen(), "\n")[1] }
	for _, c := range []struct{ id, want string }{
		{stStub, "○ stub: metadata only"},
		{stEmpty, "○ empty session"},
		{stCont, "● continued in 72018e3b"},
		{stLive, ""},
		{stClean, ""},
	} {
		h.goTo(c.id)
		got := status()
		if c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: status %q lacks %q", c.id[:8], got, c.want)
		}
		if c.want == "" && (strings.Contains(got, "○") || strings.Contains(got, "continued in")) {
			t.Errorf("%s: unexpected hint in %q", c.id[:8], got)
		}
	}
}

func TestLinkPickerLabelsTargets(t *testing.T) {
	t.Parallel()
	h := newStatusHarness(t, stWindow)
	h.goTo(stCont)
	h.press("L")
	if scr := h.screen(); !strings.Contains(scr, "continued in 72018e3b ○ empty") {
		t.Errorf("stub target not marked:\n%s", scr)
	}
	h.press("esc")
	h.goTo(stPlain)
	h.press("L")
	if scr := h.screen(); !strings.Contains(scr, "continued in 10000000 ● live") {
		t.Errorf("live target not marked in the picker:\n%s", scr)
	}
}

func TestStubPreviewNotice(t *testing.T) {
	t.Parallel()
	h := newStatusHarness(t, stWindow)
	h.goTo(stStub)
	scr := h.screen()
	if hdr := h.previewHeader(); len(hdr) != 2 || strings.Contains(hdr[0], "no conversation") {
		t.Errorf("a stub keeps its first header line and the separator only: %q", hdr)
	}
	for _, want := range []string{
		"○ stub: metadata only",
		"This session has no conversation: only metadata records (ai-title, agent-name).",
		"Size comes from:",
		"file-history 2.9 KiB",
		"jsonl",
	} {
		if !strings.Contains(scr, want) {
			t.Errorf("stub preview lacks %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "(no conversation messages)") {
		t.Error("stub still shows the generic empty text")
	}
	h.goTo(stEmpty)
	scr = h.screen()
	if !strings.Contains(scr, "○ empty session") || strings.Contains(scr, "metadata only") {
		t.Errorf("empty preview:\n%s", scr)
	}
	h.goTo(stCont)
	if scr := h.screen(); !strings.Contains(scr, "● continued in 72018e3b") || strings.Contains(scr, "L to jump") {
		t.Errorf("continued preview:\n%s", scr)
	}
}

func TestRulesEmptyAndContinuedCriteria(t *testing.T) {
	t.Parallel()
	h := newStatusHarness(t, stWindow)
	h.press("r")
	if scr := h.screen(); !strings.Contains(scr, "continued elsewhere") || !strings.Contains(scr, "stubs included") {
		t.Fatalf("dialog lacks the criteria:\n%s", scr)
	}
	h.press("space", "enter")
	sel := idSet(h.viewIDs())
	if len(sel) != 2 || !sel[stStub] || !sel[stEmpty] {
		t.Errorf("empty rule shows %v", sel)
	}
	h.press("r")
	h.press("space") // empty off
	for range ruleContinued {
		h.press("j")
	}
	h.press("space", "enter")
	sel = idSet(h.viewIDs())
	// stPlain continues in the live session, which exists, so it matches too.
	if len(sel) != 2 || !sel[stCont] || !sel[stPlain] {
		t.Errorf("continued rule shows %v", sel)
	}
	if sel[stLive] {
		t.Error("the live session must stay excluded")
	}
}

func TestSortIndicatorAndReverse(t *testing.T) {
	t.Parallel()
	h := newStatusHarness(t, stWindow)
	hdr := func() string { header, _ := listLines(h); return header }
	if got := hdr(); !strings.Contains(got, "DATE ▼") || strings.Contains(got, "▲") {
		t.Errorf("default header %q", got)
	}
	raw := h.model().View().Content
	p := newPalette(true)
	for _, label := range []string{"PROJECT", "SIZE"} {
		if !strings.Contains(raw, p.muted.Bold(true).Underline(true).Render(label)) {
			t.Errorf("%s is not underlined as a sortable header", label)
		}
	}
	if strings.Contains(raw, p.muted.Bold(true).Underline(true).Render("TITLE")) {
		t.Error("TITLE must not look sortable")
	}
	list, _ := h.model().paneRects()
	y := list.y + 1
	dateX := list.x + 1 + sessPrefixW + 1
	sizeX := list.x + list.w - 3
	before := h.viewIDs()
	h.click(dateX, y)
	if got := hdr(); !strings.Contains(got, "DATE ▲") {
		t.Errorf("reversed header %q", got)
	}
	after := h.viewIDs()
	for i := range before {
		if after[i] != before[len(before)-1-i] {
			t.Fatalf("date reverse: %v vs %v", before, after)
		}
	}
	h.click(dateX, y)
	if got := h.viewIDs(); fmt.Sprint(got) != fmt.Sprint(before) || !strings.Contains(hdr(), "DATE ▼") {
		t.Errorf("second reverse did not restore the order: %v", got)
	}

	h.click(sizeX, y)
	if got := hdr(); !strings.Contains(got, "▼ SIZE") {
		t.Errorf("size header %q", got)
	}
	m := h.model()
	desc := h.viewIDs()
	for i := 1; i < len(desc); i++ {
		if m.sessionByID(desc[i-1]).Bytes < m.sessionByID(desc[i]).Bytes {
			t.Errorf("size not descending at %d", i)
		}
	}
	h.click(sizeX, y)
	asc := h.viewIDs()
	if !strings.Contains(hdr(), "▲ SIZE") {
		t.Errorf("size reversed header %q", hdr())
	}
	for i := 1; i < len(asc); i++ {
		if m.sessionByID(asc[i-1]).Bytes > m.sessionByID(asc[i]).Bytes {
			t.Errorf("size not ascending at %d", i)
		}
	}
	h.press("s") // project; the cycle drops the reversal
	if h.model().sortRev || !strings.Contains(hdr(), "PROJECT ▲") {
		t.Errorf("s must cycle with the default direction: rev=%v %q", h.model().sortRev, hdr())
	}
}

func TestSortIndicatorKeepsAlignment(t *testing.T) {
	t.Parallel()
	for _, w := range []int{180, 140, 120, 80, 60} {
		h := newStatusHarness(t, w)
		list, _ := h.model().paneRects()
		cols := h.model().sessCols(list.w - 2)
		clickX := []int{
			list.x + 1 + sessPrefixW + 1,
			list.x + list.w - 3,
			list.x + 1 + sessPrefixW + sessDateW + 2,
		}
		for mode := range 3 {
			if mode == int(sortProject) && cols.proj == 0 {
				continue
			}
			for rev := range 2 {
				hdr, row := listLines(h)
				hw := ansi.StringWidth(strings.TrimRight(regexp.MustCompile("[│┃]").Split(hdr, -1)[1], " "))
				rw := ansi.StringWidth(strings.TrimRight(regexp.MustCompile("[│┃]").Split(row, -1)[1], " "))
				if hw != rw || !strings.Contains(hdr, h.model().sortArrow(sortMode(mode))) {
					t.Errorf("w=%d mode=%d rev=%d: header ends at %d, rows at %d\n%s\n%s", w, mode, rev, hw, rw, hdr, row)
				}
				h.click(clickX[mode], list.y+1)
			}
			h.press("s")
		}
	}
}

func TestGoldenStatusMarkers(t *testing.T) {
	t.Parallel()
	dir := writeStatusTree(t)
	h := newHarness(t, dir, 140, 30)
	h.goTo(stStub)
	golden(t, "status_markers", normalize(h.screen(), dir))
}

// idSet turns an id list into a set.
func idSet(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}
