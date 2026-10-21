package ui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// multiClickGap is the longest pause between two clicks on the same cell that
// still counts as a double or triple click.
const multiClickGap = 400 * time.Millisecond

// selTickEvery is the pause between two auto-scroll steps while the pointer
// is dragged outside the preview.
const selTickEvery = 50 * time.Millisecond

// wordExtra lists the punctuation that belongs to a word on a double click.
const wordExtra = "_-./~@:+=%"

// cellPos is a position in the preview content: a content line and a cell
// column inside it.
type cellPos struct{ line, col int }

// selState is the text selection of the preview and the click history that
// recognizes double and triple clicks. A selection indexes lines, a snapshot of
// the content taken when the button went down, so it stays anchored to the
// text while the preview scrolls; any change of the content clears it.
type selState struct {
	anchored bool // a press started a selection in the preview
	dragging bool // the button is still down
	moved    bool // the head left the anchor cell, so the selection is visible
	anchor   cellPos
	head     cellPos
	lines    []string

	px, py int // last pointer position while dragging
	auto   int // -1 scrolls up, 1 down, 0 not at all
	autoOn bool
	gen    int // drops the ticks of a drag that ended

	clickAt        time.Time
	clickX, clickY int
	clicks         int
}

// visible reports whether a selection is shown.
func (s *selState) visible() bool { return s.anchored && s.moved }

// clear drops the selection and stops its auto-scroll; the click history stays.
func (s *selState) clear() {
	s.anchored, s.dragging, s.moved = false, false, false
	s.lines, s.auto, s.autoOn = nil, 0, false
	s.gen++
}

// selTickMsg is one auto-scroll step of a drag.
type selTickMsg struct{ gen int }

func selTick(gen int) tea.Cmd {
	return tick(selTickEvery, func(time.Time) tea.Msg { return selTickMsg{gen} })
}

func (m *Model) clock() time.Time {
	if m.cfg.Clock != nil {
		return m.cfg.Clock()
	}
	return time.Now()
}

// setContent replaces the preview content; a selection on other content is
// dropped because its coordinates no longer match the text.
func (m *Model) setContent(s string) {
	if m.sel.anchored && s != m.vp.GetContent() {
		m.sel.clear()
	}
	m.vp.SetContent(s)
}

// contentRect is the screen rectangle of the preview viewport cells, below the
// pinned header.
func (m *Model) contentRect() rect {
	_, prev := m.paneRects()
	return rect{prev.x + 1, prev.y + 1 + len(m.hdr), m.vp.Width(), m.vp.Height()}
}

// pointerPos maps a screen position to a content position, clamped to the
// viewport rows and to the content: below the last line it is the end of that
// line.
func (m *Model) pointerPos(x, y int, lines []string) cellPos {
	cr := m.contentRect()
	row := max(min(y-cr.y, cr.h-1), 0)
	col := max(min(x-cr.x, cr.w-1), 0)
	line := m.vp.YOffset() + row
	if line >= len(lines) {
		return cellPos{len(lines) - 1, cr.w}
	}
	return cellPos{line, col}
}

// span is a grapheme and the cells [from, to) it covers.
type span struct {
	from, to int
	text     string
}

// graphemeSpans splits plain text into the cell spans of its graphemes.
func graphemeSpans(plain string) []span {
	var spans []span
	col, state := 0, byte(0)
	for s := plain; len(s) > 0; {
		seq, w, n, next := ansi.DecodeSequence(s, state, nil)
		state, s = next, s[n:]
		if w == 0 {
			continue
		}
		spans = append(spans, span{col, col + w, seq})
		col += w
	}
	return spans
}

// snapCells widens the cells [c0, c1) to whole graphemes.
func snapCells(spans []span, c0, c1 int) (int, int) {
	for _, sp := range spans {
		if c0 >= sp.from && c0 < sp.to {
			c0 = sp.from
		}
		if c1-1 >= sp.from && c1-1 < sp.to {
			c1 = sp.to
		}
	}
	return c0, c1
}

// bounds returns the selection ends in reading order.
func (s *selState) bounds() (lo, hi cellPos) {
	lo, hi = s.anchor, s.head
	if hi.line < lo.line || (hi.line == lo.line && hi.col < lo.col) {
		lo, hi = hi, lo
	}
	return lo, hi
}

// segment is the half-open cell range [c0, c1) selected on a line of width w;
// both ends of the selection are inclusive, like in a terminal.
func (s *selState) segment(line, w int) (c0, c1 int, ok bool) {
	lo, hi := s.bounds()
	if line < lo.line || line > hi.line {
		return 0, 0, false
	}
	c0, c1 = 0, w
	if line == lo.line {
		c0 = lo.col
	}
	if line == hi.line {
		c1 = min(hi.col+1, w)
	}
	c0 = min(c0, w)
	return c0, c1, c1 > c0
}

// reverseRange renders the cells [c0, c1) of a styled line in reverse video
// and leaves every other cell and style as it was. Each style sequence inside
// the range is followed by the reverse attribute again, so a reset in the text
// does not end the highlight early.
func reverseRange(line string, c0, c1 int) string {
	mid := ansi.Cut(line, c0, c1)
	if c1 <= c0 || mid == "" {
		return line
	}
	var b strings.Builder
	for state, s := byte(0), mid; len(s) > 0; {
		seq, _, n, next := ansi.DecodeSequence(s, state, nil)
		state, s = next, s[n:]
		b.WriteString(seq)
		if strings.HasPrefix(seq, "\x1b[") && strings.HasSuffix(seq, "m") {
			b.WriteString("\x1b[7m")
		}
	}
	left := ""
	if c0 > 0 {
		left = ansi.Truncate(line, c0, "")
	}
	return left + "\x1b[7m" + b.String() + "\x1b[27m" + ansi.TruncateLeft(line, c1, "")
}

// highlightView draws the selection over the visible preview lines.
func (m Model) highlightView(rows []string) []string {
	if !m.sel.visible() {
		return rows
	}
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row
		line := m.vp.YOffset() + i
		if line >= len(m.sel.lines) {
			continue
		}
		plain := ansi.Strip(m.sel.lines[line])
		c0, c1, ok := m.sel.segment(line, ansi.StringWidth(plain))
		if !ok {
			continue
		}
		c0, c1 = snapCells(graphemeSpans(plain), c0, c1)
		out[i] = reverseRange(row, c0, c1)
	}
	return out
}

// selectedText is the plain text of the selection with the trailing blanks of
// every line trimmed, and its line count.
func (s *selState) selectedText() (string, int) {
	lo, hi := s.bounds()
	var out []string
	for l := lo.line; l <= hi.line && l < len(s.lines); l++ {
		plain := ansi.Strip(s.lines[l])
		line := ""
		if c0, c1, ok := s.segment(l, ansi.StringWidth(plain)); ok {
			c0, c1 = snapCells(graphemeSpans(plain), c0, c1)
			line = ansi.Cut(plain, c0, c1)
		}
		out = append(out, strings.TrimRight(line, " \t"))
	}
	return strings.Join(out, "\n"), len(out)
}

// wordClass groups graphemes for the double click: 0 word, 1 blank, 2 other.
func wordClass(g string) int {
	r, _ := utf8.DecodeRuneInString(g)
	switch {
	case unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(wordExtra, r):
		return 0
	case unicode.IsSpace(r):
		return 1
	}
	return 2
}

// wordAt returns the cells [from, to) of the run of same-class graphemes under
// col.
func wordAt(plain string, col int) (from, to int, ok bool) {
	spans := graphemeSpans(plain)
	at := -1
	for i, sp := range spans {
		if col >= sp.from && col < sp.to {
			at = i
		}
	}
	if at < 0 {
		return 0, 0, false
	}
	class := wordClass(spans[at].text)
	lo, hi := at, at
	for lo > 0 && wordClass(spans[lo-1].text) == class {
		lo--
	}
	for hi+1 < len(spans) && wordClass(spans[hi+1].text) == class {
		hi++
	}
	return spans[lo].from, spans[hi].to, true
}

// selectStart handles a left press inside the preview: it anchors a selection
// and turns a quick second or third click on the same cell into a word or line
// selection that is copied at once.
func (m Model) selectStart(ev tea.Mouse) (tea.Model, tea.Cmd) {
	if !m.contentRect().contains(ev.X, ev.Y) {
		return m, nil
	}
	lines := strings.Split(m.vp.GetContent(), "\n")
	row := m.vp.YOffset() + ev.Y - m.contentRect().y
	if row >= len(lines) {
		return m, nil
	}
	pos := m.pointerPos(ev.X, ev.Y, lines)

	now := m.clock()
	s := &m.sel
	if s.clicks > 0 && s.clicks < 3 && ev.X == s.clickX && ev.Y == s.clickY && now.Sub(s.clickAt) <= multiClickGap {
		s.clicks++
	} else {
		s.clicks = 1
	}
	s.clickAt, s.clickX, s.clickY = now, ev.X, ev.Y

	s.lines, s.anchored, s.anchor, s.head = lines, true, pos, pos
	s.px, s.py = ev.X, ev.Y
	switch s.clicks {
	case 2:
		plain := ansi.Strip(lines[pos.line])
		from, to, ok := wordAt(plain, pos.col)
		if !ok {
			s.clear()
			return m, nil
		}
		s.anchor, s.head, s.moved = cellPos{pos.line, from}, cellPos{pos.line, to - 1}, true
		cmd := m.finishSelection()
		return m, cmd
	case 3:
		w := ansi.StringWidth(ansi.Strip(lines[pos.line]))
		s.anchor, s.head, s.moved = cellPos{pos.line, 0}, cellPos{pos.line, max(w-1, 0)}, true
		cmd := m.finishSelection()
		return m, cmd
	}
	s.dragging = true
	return m, nil
}

// finishSelection copies the selection; an empty one is dropped.
func (m *Model) finishSelection() tea.Cmd {
	m.sel.dragging, m.sel.auto, m.sel.autoOn = false, 0, false
	m.sel.gen++
	text, n := m.sel.selectedText()
	if text == "" {
		m.sel.clear()
		return nil
	}
	what := fmt.Sprintf("copied %d %s", n, plural(n, "line", "lines"))
	if n == 1 {
		c := utf8.RuneCountInString(text)
		what = fmt.Sprintf("copied %d %s", c, plural(c, "character", "characters"))
	}
	return m.copyToClipboard(text, what)
}

// mouseMotion extends the selection to the pointer while the button is held
// and starts the auto-scroll when the pointer leaves the viewport.
func (m Model) mouseMotion(ev tea.Mouse) (tea.Model, tea.Cmd) {
	if m.mode != modeNormal || !m.sel.dragging {
		return m, nil
	}
	m.sel.px, m.sel.py = ev.X, ev.Y
	m.dragHead()
	cr := m.contentRect()
	switch {
	case ev.Y < cr.y:
		m.sel.auto = -1
	case ev.Y >= cr.y+cr.h:
		m.sel.auto = 1
	default:
		m.sel.auto = 0
	}
	if m.sel.auto != 0 && !m.sel.autoOn {
		m.sel.autoOn = true
		return m, selTick(m.sel.gen)
	}
	return m, nil
}

// dragHead moves the selection head to the last pointer position.
func (m *Model) dragHead() {
	m.sel.head = m.pointerPos(m.sel.px, m.sel.py, m.sel.lines)
	if m.sel.head != m.sel.anchor {
		m.sel.moved = true
	}
}

// selectionTick scrolls the preview one line toward the pointer and keeps the
// head on the edge row; it stops when the drag ended, the pointer is back
// inside or the preview cannot scroll further.
func (m Model) selectionTick(msg selTickMsg) (tea.Model, tea.Cmd) {
	s := &m.sel
	if msg.gen != s.gen || !s.dragging || s.auto == 0 {
		s.autoOn = false
		return m, nil
	}
	before := m.vp.YOffset()
	if s.auto < 0 {
		m.vp.ScrollUp(1)
	} else {
		m.vp.ScrollDown(1)
	}
	m.dragHead()
	if m.vp.YOffset() == before {
		s.autoOn = false
		return m, nil
	}
	return m, selTick(s.gen)
}

// mouseRelease ends a drag: a drag that moved is copied, a plain click only
// clears.
func (m Model) mouseRelease(ev tea.Mouse) (tea.Model, tea.Cmd) {
	if m.mode != modeNormal || !m.sel.dragging {
		return m, nil
	}
	m.sel.px, m.sel.py = ev.X, ev.Y
	m.dragHead()
	if !m.sel.moved {
		m.sel.clear()
		return m, nil
	}
	cmd := m.finishSelection()
	return m, cmd
}
