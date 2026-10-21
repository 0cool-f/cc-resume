package ui

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type clipCall struct {
	name, stdin string
	args        []string
}

// selEnv is a harness with an injected clock and clipboard runner.
type selEnv struct {
	*harness
	mu    sync.Mutex
	calls []clipCall
	now   time.Time
}

// newSelHarness builds a 120x40 model whose environment offers the named
// clipboard tools under the given $DISPLAY.
func newSelHarness(t *testing.T, display string, tools ...string) *selEnv {
	t.Helper()
	return newSelEnv(t, "linux", map[string]string{"DISPLAY": display}, tools...)
}

// newSelEnv is newSelHarness for another operating system and environment.
func newSelEnv(t *testing.T, goos string, env map[string]string, tools ...string) *selEnv {
	t.Helper()
	dir := copyFixtures(t)
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	e := &selEnv{now: time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)}
	have := map[string]bool{}
	for _, n := range tools {
		have[n] = true
	}
	cfg := Config{
		ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true,
		Now:    func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) },
		Clock:  func() time.Time { return e.now },
		GOOS:   goos,
		Getenv: func(k string) string { return env[k] },
		LookPath: func(n string) (string, error) {
			if have[n] {
				return "/usr/bin/" + n, nil
			}
			return "", errors.New("not found")
		},
		ClipRun: func(name, stdin string, args ...string) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.calls = append(e.calls, clipCall{name, stdin, args})
			return nil
		},
	}
	e.harness = &harness{t: t, m: New(cfg, sessions)}
	e.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	return e
}

func (e *selEnv) clipCalls() []clipCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]clipCall(nil), e.calls...)
}

// setPreview replaces the preview content and scrolls to its top.
func (e *selEnv) setPreview(content string) {
	m := e.m.(Model)
	m.setContent(content)
	m.vp.GotoTop()
	e.m = m
}

func (e *selEnv) at(col, line int) (x, y int) {
	cr := e.model().contentRect()
	return cr.x + col, cr.y + line
}

func (e *selEnv) press(col, line int) {
	x, y := e.at(col, line)
	e.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func (e *selEnv) drag(col, line int) {
	x, y := e.at(col, line)
	e.send(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func (e *selEnv) release(col, line int) {
	x, y := e.at(col, line)
	e.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

// selectBetween presses at a, drags to b and releases there.
func (e *selEnv) selectBetween(ac, al, bc, bl int) {
	e.now = e.now.Add(time.Hour) // never a multi-click of the previous selection
	e.press(ac, al)
	e.drag(bc, bl)
	e.release(bc, bl)
}

const sampleText = "first line\nsecond line\nthird line"

func numbered(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("row %03d", i)
	}
	return strings.Join(lines, "\n")
}

func TestSelectionCoordinateMapping(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(numbered(100))
	m := e.model()
	cr := m.contentRect()
	_, prev := m.paneRects()
	hdr := len(m.hdr)
	if hdr == 0 {
		t.Fatal("a session preview has a pinned header")
	}
	if cr.x != prev.x+1 || cr.y != prev.y+1+hdr || cr.w != prev.w-2 || cr.h != prev.h-2-hdr {
		t.Fatalf("content rect %+v does not sit inside the borders of %+v", cr, prev)
	}
	e.press(4, 2)
	if s := e.model().sel; !s.anchored || s.anchor != (cellPos{2, 4}) {
		t.Errorf("anchor = %+v", e.model().sel.anchor)
	}
	e.release(4, 2)

	// A scrolled viewport maps rows onto content lines.
	mm := e.m.(Model)
	mm.vp.SetYOffset(30)
	e.m = mm
	e.press(1, 5)
	if got := e.model().sel.anchor; got != (cellPos{35, 1}) {
		t.Errorf("scrolled anchor = %+v", got)
	}
	e.drag(6, 7)
	if got := e.model().sel.head; got != (cellPos{37, 6}) {
		t.Errorf("scrolled head = %+v", got)
	}
	e.release(6, 7)
	if got := e.model().message; got != "copied 3 lines" {
		t.Errorf("message = %q", got)
	}
}

func TestSelectionBorderPressOnlyFocuses(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(sampleText)
	cr := e.model().contentRect()
	e.send(tea.MouseClickMsg{X: cr.x - 1, Y: cr.y + 1, Button: tea.MouseLeft})
	if m := e.model(); m.sel.anchored || !m.previewFocus {
		t.Errorf("border press: anchored=%v focus=%v", m.sel.anchored, m.previewFocus)
	}
	// Below the last content line there is no text to anchor on.
	e.press(0, 10)
	if e.model().sel.anchored {
		t.Error("press below the content anchored a selection")
	}
}

func TestSelectionWideCharacters(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview("日本語abc")
	// Cells 2 and 3 are the second glyph; pointing at either selects all of it.
	e.selectBetween(3, 0, 3, 0)
	if e.model().sel.visible() {
		t.Fatal("a click inside one cell must not select")
	}
	e.selectBetween(3, 0, 2, 0)
	if got := e.clipCalls(); len(got) == 0 || got[0].stdin != "本" {
		t.Errorf("wide selection copied %v", got)
	}
	e.selectBetween(5, 0, 6, 0)
	if got := e.clipCalls(); got[len(got)-1].stdin != "語a" {
		t.Errorf("wide to narrow copied %q", got[len(got)-1].stdin)
	}
}

func TestReverseRangePreservesStyles(t *testing.T) {
	t.Parallel()
	line := "\x1b[31mhello\x1b[0m \x1b[1mworld\x1b[0m"
	out := reverseRange(line, 3, 8)
	if ansi.Strip(out) != "hello world" {
		t.Fatalf("text changed: %q", ansi.Strip(out))
	}
	if !strings.HasPrefix(out, "\x1b[31mhel") || !strings.Contains(out, "\x1b[7m\x1b[31m") {
		t.Errorf("left part lost its style or the range does not restate it: %q", out)
	}
	if !strings.HasSuffix(out, ansi.TruncateLeft(line, 8, "")) || !strings.Contains(out, "\x1b[27m") {
		t.Errorf("right part lost its style or the highlight is not closed: %q", out)
	}
	// A reset inside the range must not end the highlight early.
	if !strings.Contains(out, "\x1b[0m\x1b[7m") {
		t.Errorf("reverse not restored after a reset: %q", out)
	}
	if reverseRange(line, 4, 4) != line {
		t.Error("an empty range must leave the line alone")
	}
}

func TestSelectionStreamAcrossLines(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(sampleText)
	e.selectBetween(6, 0, 4, 2)
	want := "line\nsecond line\nthird"
	calls := e.clipCalls()
	if len(calls) != 2 || calls[0].stdin != want {
		t.Fatalf("calls = %+v", calls)
	}
	if got := e.model().message; got != "copied 3 lines" {
		t.Errorf("message = %q", got)
	}
}

func TestSelectionReverseDrag(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(sampleText)
	e.selectBetween(4, 2, 6, 0)
	if got := e.clipCalls()[0].stdin; got != "line\nsecond line\nthird" {
		t.Errorf("reverse drag copied %q", got)
	}
}

func TestSelectionSingleLineMessage(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(sampleText)
	e.selectBetween(0, 1, 5, 1)
	if got := e.model().message; got != "copied 6 characters" {
		t.Errorf("message = %q", got)
	}
	if m := e.model(); m.notice != noticeOK {
		t.Errorf("notice = %v", m.notice)
	}
}

func TestSelectionHighlightGolden(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview("plain intro\n\x1b[31mred\x1b[0m and \x1b[1mbold text\x1b[0m here\nlast line")
	e.selectBetween(4, 0, 8, 1)
	view := e.model().View().Content
	if !strings.Contains(view, "\x1b[7m") {
		t.Fatal("the view carries no reverse video")
	}
	golden(t, "selection_highlight", markReverse(view))
}

// markReverse prints the reverse-video runs of a view as ⟦ ⟧ and drops every
// other escape sequence.
func markReverse(s string) string {
	var b strings.Builder
	in := false
	for state, rest := byte(0), s; len(rest) > 0; {
		seq, _, n, next := ansi.DecodeSequence(rest, state, nil)
		state, rest = next, rest[n:]
		switch {
		case seq == "\x1b[7m" && !in:
			b.WriteString("⟦")
			in = true
		case seq == "\x1b[27m" && in:
			b.WriteString("⟧")
			in = false
		case strings.HasPrefix(seq, "\x1b"):
		default:
			b.WriteString(seq)
		}
	}
	return b.String()
}

func TestSelectionAutoScrollStartsAndStops(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(numbered(200))
	m := e.model()
	cr := m.contentRect()
	x, y := e.at(2, 3)
	cur, _ := step(*m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})

	// Pointer below the viewport: one tick chain starts.
	below := tea.MouseMotionMsg{X: cr.x + 2, Y: cr.y + cr.h + 3, Button: tea.MouseLeft}
	cur, cmd := step(cur, below)
	if cur.sel.auto != 1 || !hasMsg[selTickMsg](cmdMsgsWithin(cmd, jobMsgWait)) {
		t.Fatalf("no tick after leaving below: auto=%d", cur.sel.auto)
	}
	if _, again := step(cur, below); again != nil {
		t.Error("a second motion event started a second tick chain")
	}
	tick := selTickMsg{cur.sel.gen}
	cur, cmd = step(cur, tick)
	if cur.vp.YOffset() != 1 || !hasMsg[selTickMsg](cmdMsgsWithin(cmd, jobMsgWait)) {
		t.Fatalf("tick did not scroll and re-arm: y=%d", cur.vp.YOffset())
	}
	if got := cur.sel.head.line; got != cur.vp.YOffset()+cr.h-1 {
		t.Errorf("head on line %d after scrolling down, want the last visible row", got)
	}

	// Back inside: the next tick ends the chain without scrolling.
	cur, _ = step(cur, tea.MouseMotionMsg{X: cr.x + 2, Y: cr.y + 4, Button: tea.MouseLeft})
	y0 := cur.vp.YOffset()
	cur, cmd = step(cur, tick)
	if cur.vp.YOffset() != y0 || cur.sel.autoOn || cmd != nil {
		t.Errorf("tick after returning inside: y=%d on=%v", cur.vp.YOffset(), cur.sel.autoOn)
	}

	// Above the viewport scrolls up; releasing stops it for good.
	cur, _ = step(cur, tea.MouseMotionMsg{X: cr.x + 2, Y: cr.y - 1, Button: tea.MouseLeft})
	if cur.sel.auto != -1 {
		t.Fatalf("auto = %d above the viewport", cur.sel.auto)
	}
	gen := cur.sel.gen
	cur, _ = step(cur, tea.MouseReleaseMsg{X: cr.x + 2, Y: cr.y - 1, Button: tea.MouseLeft})
	y1 := cur.vp.YOffset()
	cur, cmd = step(cur, selTickMsg{gen})
	if cur.vp.YOffset() != y1 || cmd != nil {
		t.Error("a tick after the release still scrolled")
	}
}

func TestSelectionAutoScrollStopsAtTheEnd(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(numbered(200))
	cr := e.model().contentRect()
	x, y := e.at(2, 3)
	cur, _ := step(*e.model(), tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	cur, _ = step(cur, tea.MouseMotionMsg{X: cr.x, Y: cr.y - 2, Button: tea.MouseLeft})
	cur, cmd := step(cur, selTickMsg{cur.sel.gen})
	if cur.vp.YOffset() != 0 || cmd != nil || cur.sel.autoOn {
		t.Errorf("tick at the top: y=%d on=%v", cur.vp.YOffset(), cur.sel.autoOn)
	}
	if cur.sel.head.line != 0 {
		t.Errorf("head line %d at the top edge", cur.sel.head.line)
	}
}

func TestSelectionStaysAnchoredToContentOnWheel(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(numbered(100))
	e.selectBetween(1, 2, 5, 3)
	x, y := e.at(0, 0)
	before := e.model().sel
	e.wheel(x, y, false)
	e.wheel(x, y, false)
	m := e.model()
	if m.vp.YOffset() != 2*wheelLineStep || !m.sel.visible() || m.sel.anchor != before.anchor || m.sel.head != before.head {
		t.Errorf("wheel moved the selection: y=%d %+v", m.vp.YOffset(), m.sel)
	}
	// The highlight follows the text, so it is now above the first row.
	if strings.Contains(m.View().Content, "\x1b[7m") {
		t.Error("the highlight stayed on screen although its text scrolled away")
	}

	// While the button is held the head follows the pointer onto new text.
	e.press(1, 0)
	e.drag(2, 1)
	e.wheel(x+3, y+4, false)
	if got := e.model().sel.head; got.line != 3*wheelLineStep+4 {
		t.Errorf("head line %d after the wheel during a drag", got.line)
	}
}

func TestSelectionDoubleAndTripleClick(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview("alpha beta_gamma  delta\nsecond")
	click := func(col int, gap time.Duration) {
		e.now = e.now.Add(gap)
		e.press(col, 0)
		e.release(col, 0)
	}
	click(8, time.Second)
	click(8, 300*time.Millisecond)
	calls := e.clipCalls()
	if len(calls) != 2 || calls[0].stdin != "beta_gamma" {
		t.Fatalf("double click copied %+v", calls)
	}
	if got := e.model().message; got != "copied 10 characters" {
		t.Errorf("message = %q", got)
	}
	click(8, 300*time.Millisecond)
	calls = e.clipCalls()
	if len(calls) != 4 || calls[2].stdin != "alpha beta_gamma  delta" {
		t.Fatalf("triple click copied %+v", calls)
	}

	// Too slow, or another cell, starts over with a plain click.
	n := len(calls)
	click(8, time.Second)
	click(8, 500*time.Millisecond)
	e.now = e.now.Add(100 * time.Millisecond)
	e.press(9, 0)
	e.release(9, 0)
	if len(e.clipCalls()) != n || e.model().sel.visible() {
		t.Errorf("slow or moved clicks selected: %+v", e.model().sel)
	}
}

func TestSelectionPlainClickClears(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(sampleText)
	e.selectBetween(0, 0, 4, 0)
	n := len(e.clipCalls())
	if !e.model().sel.visible() {
		t.Fatal("no selection to clear")
	}
	e.now = e.now.Add(time.Hour)
	e.press(2, 1)
	e.release(2, 1)
	if e.model().sel.visible() || e.model().sel.anchored {
		t.Error("a plain click left a selection")
	}
	if len(e.clipCalls()) != n {
		t.Error("a plain click copied")
	}
}

func TestSelectionEscLadder(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	s := e.model().current()
	m := e.m.(Model)
	m.sub = &subState{sessionKey: s.Key()}
	e.m = m
	e.setPreview(sampleText)
	e.selectBetween(0, 0, 4, 0)
	e.press(0, 0) // keeps focus on the preview but clears
	e.selectBetween(0, 0, 4, 0)
	e.now = e.now.Add(time.Hour)
	e.send(keyMsg("esc"))
	if m := e.model(); m.sel.visible() || m.sub == nil {
		t.Fatalf("first esc: selection=%v sub=%v", m.sel.visible(), m.sub != nil)
	}
	e.send(keyMsg("esc"))
	if e.model().sub != nil {
		t.Error("second esc did not close the subagent view")
	}
}

func TestSelectionClearedByContextChanges(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	sel := func() { e.setPreview(sampleText); e.selectBetween(0, 0, 4, 0) }

	sel()
	e.send(keyMsg("t")) // tools toggle re-renders the preview
	if e.model().sel.visible() {
		t.Error("tools toggle kept the selection")
	}
	sel()
	e.press(1, 0) // keep the model honest: a press elsewhere
	sel()
	e.send(keyMsg("2"))
	if e.model().sel.visible() {
		t.Error("tab switch kept the selection")
	}
	e.send(keyMsg("1"))
	sel()
	e.send(tea.WindowSizeMsg{Width: 130, Height: 40})
	if e.model().sel.visible() {
		t.Error("resize kept the selection")
	}
	sel()
	e.send(keyMsg("tab")) // focus to the list
	e.send(keyMsg("j"))   // session change
	if e.model().sel.visible() {
		t.Error("session change kept the selection")
	}
	// Re-applying identical content keeps it (a background refresh).
	e.setPreview(sampleText)
	e.selectBetween(0, 0, 4, 0)
	m := e.m.(Model)
	m.setContent(sampleText)
	if !m.sel.visible() {
		t.Error("identical content dropped the selection")
	}
}

func TestSelectionDragOutsidePreviewDoesNothing(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(sampleText)
	list, _ := e.model().paneRects()
	e.send(tea.MouseClickMsg{X: list.x + 5, Y: list.y + 3, Button: tea.MouseLeft})
	e.drag(3, 1)
	e.release(3, 1)
	if m := e.model(); m.sel.anchored || m.sel.visible() || len(e.clipCalls()) != 0 {
		t.Errorf("drag from the list selected: %+v", m.sel)
	}
}

func TestSelectionCopyPayload(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	// Styled text, trailing blanks, a blank line and a masked secret.
	e.setPreview("\x1b[31mred\x1b[0m   \x1b[1m  \x1b[0m\n\n  key AKIA…43E0   \nlast")
	e.selectBetween(0, 0, 30, 2)
	want := "red\n\n  key AKIA…43E0"
	got := e.clipCalls()
	if len(got) == 0 || got[0].stdin != want {
		t.Fatalf("payload = %q, want %q", got[0].stdin, want)
	}
	if strings.Contains(got[0].stdin, "\x1b") {
		t.Error("payload carries escape sequences")
	}
}

func TestClipboardRunnerInvocation(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip", "xsel")
	e.setPreview(sampleText)
	e.selectBetween(0, 0, 4, 0)
	want := []clipCall{
		{"xclip", "first", []string{"-selection", "clipboard"}},
		{"xclip", "first", []string{"-selection", "primary"}},
	}
	if got := e.clipCalls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %+v", got)
	}

	x := newSelHarness(t, ":0", "xsel")
	x.setPreview(sampleText)
	x.selectBetween(0, 0, 4, 0)
	want = []clipCall{
		{"xsel", "first", []string{"--clipboard", "--input"}},
		{"xsel", "first", []string{"--primary", "--input"}},
	}
	if got := x.clipCalls(); !reflect.DeepEqual(got, want) {
		t.Errorf("xsel calls = %+v", got)
	}
}

func TestClipboardToolPerPlatform(t *testing.T) {
	t.Parallel()
	ps := []string{"-NoProfile", "-Command", windowsSetClipboard}
	for _, c := range []struct {
		name  string
		goos  string
		env   map[string]string
		tools []string
		want  []clipCall
	}{
		{"wayland", "linux", map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"wl-copy", "xclip"},
			[]clipCall{{"wl-copy", "first", nil}, {"wl-copy", "first", []string{"--primary"}}}},
		{"wayland tool without session", "linux", map[string]string{"DISPLAY": ":0"}, []string{"wl-copy", "xsel"},
			[]clipCall{{"xsel", "first", []string{"--clipboard", "--input"}}, {"xsel", "first", []string{"--primary", "--input"}}}},
		{"freebsd", "freebsd", map[string]string{"DISPLAY": ":0"}, []string{"xclip"},
			[]clipCall{{"xclip", "first", []string{"-selection", "clipboard"}}, {"xclip", "first", []string{"-selection", "primary"}}}},
		{"darwin", "darwin", nil, []string{"pbcopy", "xclip"}, []clipCall{{"pbcopy", "first", nil}}},
		{"darwin without pbcopy", "darwin", map[string]string{"DISPLAY": ":0"}, []string{"xclip"}, nil},
		{"windows powershell", "windows", nil, []string{"powershell", "clip"}, []clipCall{{"powershell", "first", ps}}},
		{"windows clip", "windows", nil, []string{"clip"}, []clipCall{{"clip", "first", nil}}},
		{"windows none", "windows", nil, nil, nil},
	} {
		e := newSelEnv(t, c.goos, c.env, c.tools...)
		e.setPreview(sampleText)
		e.selectBetween(0, 0, 4, 0)
		if got := e.clipCalls(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: calls = %+v, want %+v", c.name, got, c.want)
		}
		want := noticeOK
		if c.want == nil {
			want = noticeInfo
		}
		if n := e.model().notice; n != want {
			t.Errorf("%s: notice = %v", c.name, n)
		}
	}
}

func TestResumeCommandPerShell(t *testing.T) {
	t.Parallel()
	s := &store.Session{ID: "abc", Cwd: `/tmp/it's here`}
	if got := resumeCommand(s, "linux", ""); got != `cd '/tmp/it'\''s here' && claude --resume abc` {
		t.Errorf("posix = %q", got)
	}
	if got := resumeCommand(s, "darwin", ""); got != `cd '/tmp/it'\''s here' && claude --resume abc` {
		t.Errorf("darwin = %q", got)
	}
	s.Cwd = `C:\Users\me\my project`
	if got := resumeCommand(s, "windows", ""); got != `Set-Location -LiteralPath 'C:\Users\me\my project'; claude --resume abc` {
		t.Errorf("windows = %q", got)
	}
	s.Cwd = `C:\Users\it's me`
	if got := resumeCommand(s, "windows", ""); got != `Set-Location -LiteralPath 'C:\Users\it''s me'; claude --resume abc` {
		t.Errorf("windows quote = %q", got)
	}
	s.Cwd = ""
	if got := resumeCommand(s, "linux", ""); got != "claude --resume abc" {
		t.Errorf("no cwd = %q", got)
	}
}

func TestResumeCommandClaudeBinOverride(t *testing.T) {
	t.Parallel()
	s := &store.Session{ID: "abc", Cwd: "/work"}
	if got := resumeCommand(s, "linux", "/opt/my claude/bin"); got != `cd /work && '/opt/my claude/bin' --resume abc` {
		t.Errorf("posix spaces = %q", got)
	}
	if got := resumeCommand(s, "darwin", "/usr/local/bin/claude"); got != `cd /work && /usr/local/bin/claude --resume abc` {
		t.Errorf("posix plain = %q", got)
	}
	s.Cwd = `C:\w`
	if got := resumeCommand(s, "windows", `C:\Program Files\it's\claude.exe`); got != `Set-Location -LiteralPath 'C:\w'; & 'C:\Program Files\it''s\claude.exe' --resume abc` {
		t.Errorf("windows = %q", got)
	}
}

func TestCopyUsesConfiguredClaudeBin(t *testing.T) {
	t.Parallel()
	bin := writeBin(t, "my claude", 0o755)
	m := claudeModel("", map[string]string{claudeBinEnv: bin}, "")
	m.cfg.GOOS = "linux"
	if got := m.configuredClaudeBin(); got != bin {
		t.Errorf("env override = %q, want %q", got, bin)
	}
	m.cfg.ClaudeBin = "/does/not/exist"
	if got := m.configuredClaudeBin(); got != "/does/not/exist" {
		t.Errorf("flag override = %q", got)
	}
	m = claudeModel("", nil, "")
	if got := m.configuredClaudeBin(); got != "" {
		t.Errorf("no override = %q", got)
	}
}

func TestClipboardNoneAvailable(t *testing.T) {
	t.Parallel()
	for name, e := range map[string]*selEnv{
		"no tool":    newSelHarness(t, ":0"),
		"no display": newSelHarness(t, "", "xclip"),
	} {
		e.setPreview(sampleText)
		e.selectBetween(0, 0, 4, 0)
		m := e.model()
		if len(e.clipCalls()) != 0 || m.message != "copied via terminal (OSC 52); paste to check" || m.notice != noticeInfo {
			t.Errorf("%s: calls=%v message=%q notice=%v", name, e.clipCalls(), m.message, m.notice)
		}
	}
}

func TestClipboardToolFailureIsReported(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	m := e.m.(Model)
	m.cfg.ClipRun = func(string, string, ...string) error { return errors.New("boom") }
	e.m = m
	e.setPreview(sampleText)
	e.selectBetween(0, 0, 4, 0)
	if got := e.model().message; got != "copy failed: boom" || e.model().notice != noticeErr {
		t.Errorf("message = %q", got)
	}
}

func TestClipboardSendsOSC52(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0")
	m := *e.model()
	cmd := m.copyToClipboard("héllo", "copied")
	var found bool
	for _, msg := range cmdMsgs(cmd) {
		if reflect.TypeOf(msg).String() == "tea.setClipboardMsg" && reflect.ValueOf(msg).String() == "héllo" {
			found = true
		}
	}
	if !found {
		t.Error("no OSC 52 clipboard message returned")
	}
}

func TestCopyKeyPayloads(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	m := e.m.(Model)
	cur := m.current()
	id := cur.ID
	m.all[m.view[m.cursor]].Cwd = "/tmp/demo"
	e.m = m
	e.send(keyMsg("c"))
	want := "cd /tmp/demo && claude --resume " + id
	if got := e.clipCalls(); len(got) == 0 || got[0].stdin != want {
		t.Fatalf("resume command = %+v", got)
	}
	if e.model().message != "copied resume command" || e.model().notice != noticeOK {
		t.Errorf("message = %q", e.model().message)
	}

	m = e.m.(Model)
	m.all[m.view[m.cursor]].Cwd = "/tmp/it's a dir"
	e.m = m
	e.send(keyMsg("c"))
	want = `cd '/tmp/it'\''s a dir' && claude --resume ` + id
	if got := e.clipCalls(); got[len(got)-1].stdin != want {
		t.Errorf("quoted resume command = %q", got[len(got)-1].stdin)
	}

	// The same key works with the preview focused, and not in the search prompt.
	n := len(e.clipCalls())
	e.send(keyMsg("tab"))
	e.send(keyMsg("c"))
	if len(e.clipCalls()) != n+2 {
		t.Error("c ignored with the preview focused")
	}
	e.send(keyMsg("/"))
	e.send(keyMsg("c"))
	if len(e.clipCalls()) != n+2 || e.model().input.Value() != "c" {
		t.Error("c copied inside the search prompt")
	}
}

func TestCopyKeyOnMemoriesAndOrphans(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.send(keyMsg("2"))
	mem := e.model().memCurrent()
	if mem == nil {
		t.Fatal("no memory loaded")
	}
	e.send(keyMsg("c"))
	if got := e.clipCalls(); len(got) == 0 || got[len(got)-1].stdin != mem.Path || e.model().message != "copied path" {
		t.Errorf("memory path copy: %+v %q", got, e.model().message)
	}
	e.send(keyMsg("3"))
	orph := e.model().orphCurrent()
	if orph == nil {
		t.Fatal("no orphan loaded")
	}
	e.send(keyMsg("c"))
	if got := e.clipCalls(); got[len(got)-1].stdin != orph.Path {
		t.Errorf("orphan path copy: %q", got[len(got)-1].stdin)
	}
}

func TestShellQuote(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"/home/a-b/c_d.e": "/home/a-b/c_d.e",
		"/tmp/a b":        "'/tmp/a b'",
		"/tmp/it's":       `'/tmp/it'\''s'`,
		"/tmp/$x":         "'/tmp/$x'",
		"~/x":             "'~/x'",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSelectionWorksOnMemoriesAndOrphans(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	for _, key := range []string{"2", "3"} {
		e.send(keyMsg(key))
		cr := e.model().contentRect()
		e.send(tea.MouseClickMsg{X: cr.x + 1, Y: cr.y, Button: tea.MouseLeft})
		e.send(tea.MouseMotionMsg{X: cr.x + 6, Y: cr.y, Button: tea.MouseLeft})
		e.send(tea.MouseReleaseMsg{X: cr.x + 6, Y: cr.y, Button: tea.MouseLeft})
		if !e.model().sel.visible() || !e.model().previewFocus {
			t.Errorf("tab %s: no selection in the preview", key)
		}
	}
}
