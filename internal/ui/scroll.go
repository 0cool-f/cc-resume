package ui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// scrollInfo describes the content hidden around a scrolled area: above and
// below count rows or lines, older counts exchanges not yet loaded, and pct is
// the scroll position shown next to the lower indicator when showPct is set.
type scrollInfo struct {
	above, below, older int
	pct                 int
	showPct             bool
}

// listScroll is the scrollInfo of a list that shows rows entries from top out
// of n.
func listScroll(top, rows, n int) scrollInfo {
	return scrollInfo{above: max(top, 0), below: max(n-max(top, 0)-rows, 0)}
}

// upCandidates returns the texts of the upper indicator from the most to the
// least detailed one; none when nothing is hidden above.
func (s scrollInfo) upCandidates() []string {
	switch {
	case s.above > 0 && s.older > 0:
		return []string{fmt.Sprintf("▲ %d · +%d older", s.above, s.older), fmt.Sprintf("▲ %d", s.above), "▲"}
	case s.above > 0:
		return []string{fmt.Sprintf("▲ %d", s.above), "▲"}
	case s.older > 0:
		return []string{fmt.Sprintf("▲ +%d older", s.older), "▲"}
	}
	return nil
}

// downCandidates is upCandidates for the lower indicator.
func (s scrollInfo) downCandidates() []string {
	if s.below <= 0 {
		return nil
	}
	if s.showPct {
		return []string{fmt.Sprintf("▼ %d · %d%%", s.below, s.pct), fmt.Sprintf("▼ %d", s.below), "▼"}
	}
	return []string{fmt.Sprintf("▼ %d", s.below), "▼"}
}

// indicatorExtra is the border cells an indicator uses besides its text: a
// space on each side and one closing border cell.
const indicatorExtra = 3

// minTitleKeep is the title width a detailed indicator must leave intact
// before it shrinks to a shorter form.
const minTitleKeep = 8

// pickIndicator returns the most detailed candidate that fits in room cells
// together with the first keep cells of the title, or the bare glyph when it
// fits alone; "" when nothing fits.
func pickIndicator(cands []string, room, keep int) string {
	for i, c := range cands {
		left := room - ansi.StringWidth(c) - indicatorExtra
		if left >= keep || (i == len(cands)-1 && left >= 0) {
			return c
		}
	}
	return ""
}

// borderSet holds the glyphs of one border style: the focused pane uses the
// heavy set, so focus shows by shape and not only by color.
type borderSet struct{ tl, tr, bl, br, h, v string }

var (
	roundBorder = borderSet{"╭", "╮", "╰", "╯", "─", "│"}
	heavyBorder = borderSet{"┏", "┓", "┗", "┛", "━", "┃"}
)

// topBorder is the top border line of a pane iw cells wide inside the corners:
// the title on the left and the upper indicator on the right, the title
// shortened to make room.
func topBorder(iw int, title string, sc scrollInfo, bs lipgloss.Style, bd borderSet) string {
	room := max(iw-1, 0)
	ind := pickIndicator(sc.upCandidates(), room, min(ansi.StringWidth(title), minTitleKeep))
	titleMax := room
	tail := ""
	if ind != "" {
		titleMax = room - ansi.StringWidth(ind) - indicatorExtra
		tail = bs.Render(" " + ind + " " + bd.h)
	}
	title = ansi.Truncate(title, max(titleMax, 0), "…")
	fill := max(titleMax-ansi.StringWidth(title), 0)
	return bs.Render(bd.tl+bd.h) + bs.Bold(true).Render(title) + bs.Render(strings.Repeat(bd.h, fill)) + tail + bs.Render(bd.tr)
}

// bottomBorder is the bottom border line of a pane iw cells wide inside the
// corners, with the lower indicator on the right.
func bottomBorder(iw int, sc scrollInfo, bs lipgloss.Style, bd borderSet) string {
	ind := pickIndicator(sc.downCandidates(), iw, 0)
	if ind == "" {
		return bs.Render(bd.bl + strings.Repeat(bd.h, iw) + bd.br)
	}
	fill := iw - ansi.StringWidth(ind) - indicatorExtra
	return bs.Render(bd.bl+strings.Repeat(bd.h, fill)+" "+ind+" "+bd.h) + bs.Render(bd.br)
}

// dimHint is a right-aligned muted indicator line w cells wide for areas
// without a border; it is empty of text when cands is empty or nothing fits.
func dimHint(p palette, w int, cands []string) string {
	ind := pickIndicator(cands, w, 0)
	if ind == "" {
		return ""
	}
	pad := max(w-ansi.StringWidth(ind)-1, 0)
	return strings.Repeat(" ", pad) + p.muted.Render(ind) + " "
}

// dialogBudget is the number of body lines a dialog shows without scrolling.
func (m Model) dialogBudget() int { return max(m.height-4, 3) }

// dialogRows is the number of content lines a scrolling dialog shows between
// its two indicator lines, or len(lines) when it fits.
func (m Model) dialogRows(n int) int {
	if n <= m.dialogBudget() {
		return n
	}
	return m.dialogBudget() - 1
}

// clampDialogTop keeps a dialog scroll offset inside its content.
func (m Model) clampDialogTop(top, n int) int {
	return max(min(top, n-m.dialogRows(n)), 0)
}

// centerDialogTop is the scroll offset that keeps line focus in the middle of
// the visible window.
func (m Model) centerDialogTop(n, focus int) int {
	return m.clampDialogTop(focus-m.dialogRows(n)/2, n)
}

// scrollDialog renders the lines of a borderless dialog. A dialog that fits
// is written as is; a taller one shows a window starting at top between a
// top and a bottom indicator line, which together take the rows of the window
// the fitting dialog would leave empty.
func (m Model) scrollDialog(p palette, lines []string, top int) string {
	n := len(lines)
	if n <= m.dialogBudget() {
		return strings.Join(lines, "\n") + "\n"
	}
	rows := m.dialogRows(n)
	top = m.clampDialogTop(top, n)
	sc := scrollInfo{above: top, below: n - top - rows}
	out := make([]string, 0, rows+2)
	out = append(out, dimHint(p, m.width, sc.upCandidates()))
	out = append(out, lines[top:top+rows]...)
	out = append(out, dimHint(p, m.width, sc.downCandidates()))
	return strings.Join(out, "\n")
}

// previewScroll is the scrollInfo of the preview viewport.
func (m Model) previewScroll() scrollInfo {
	total, y, h := m.vp.TotalLineCount(), m.vp.YOffset(), m.vp.Height()
	sc := scrollInfo{above: y, below: max(total-y-h, 0)}
	sc.showPct, sc.pct = true, int(m.vp.ScrollPercent()*100+0.5)
	if sc.below > 0 {
		sc.pct = min(sc.pct, 99)
	}
	if m.tab == tabSessions && !m.loading {
		sc.older = m.hidden
	}
	return sc
}

// listScrollInfo is the scrollInfo of the list pane of the active tab.
func (m Model) listScrollInfo() scrollInfo {
	rows := m.listRows()
	if ls, n := m.otherList(); ls != nil {
		return listScroll(ls.top, rows, n)
	}
	return listScroll(m.top, rows, len(m.view))
}

// statsScroll is the scrollInfo of the stats page.
func (m Model) statsScroll() scrollInfo {
	return listScroll(m.stats.top, m.statsPaneRows(), len(m.statRows()))
}

// window is the cursor row and first visible row of a scrolled list, shared
// by every list and picker so they page identically; rows is always the number
// of entry rows the list actually renders.
type window struct{ cursor, top int }

// clamp keeps the cursor inside n rows and scrolls the least that shows it
// within a window of rows; the window never extends past the last row.
func (w *window) clamp(n, rows int) {
	rows = max(rows, 1)
	w.cursor = max(min(w.cursor, n-1), 0)
	if w.cursor < w.top {
		w.top = w.cursor
	}
	if w.cursor >= w.top+rows {
		w.top = w.cursor - rows + 1
	}
	w.top = max(min(w.top, n-rows), 0)
}

// navigate applies a list navigation key (one row, one page, first or last
// row), clamps the result and reports whether key was one.
func (w *window) navigate(key string, n, rows int) bool {
	switch key {
	case "up", "k":
		w.cursor--
	case "down", "j":
		w.cursor++
	case "pgup", "ctrl+u":
		w.cursor -= max(rows, 1)
	case "pgdown", "ctrl+d":
		w.cursor += max(rows, 1)
	case "home", "g":
		w.cursor = 0
	case "end", "G":
		w.cursor = n - 1
	default:
		return false
	}
	w.clamp(n, rows)
	return true
}
