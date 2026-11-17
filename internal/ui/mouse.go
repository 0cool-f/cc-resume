package ui

import (
	tea "charm.land/bubbletea/v2"
)

// wheelRowStep is the number of rows a wheel notch moves a cursor list.
const wheelRowStep = 1

// wheelLineStep is the number of lines a wheel notch scrolls a preview or the Stats page.
const wheelLineStep = 3

// bodyTop is the screen row of the first pane row; the tab bar and the status
// line are above it.
const bodyTop = 2

type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

// paneRects returns the screen rectangles of the list and preview panes,
// borders included, matching what View draws.
func (m *Model) paneRects() (list, prev rect) {
	lw, lh, pw, ph := m.layout()
	if m.width >= sideBySideMin {
		return rect{0, bodyTop, lw, lh}, rect{lw, bodyTop, pw, ph}
	}
	return rect{0, bodyTop, lw, lh}, rect{0, bodyTop + lh, pw, ph}
}

// mouseClick switches tabs on a tab bar click, focuses the pane under a left
// click and, inside the list, moves the cursor to the clicked row.
func (m Model) mouseClick(ev tea.Mouse) (tea.Model, tea.Cmd) {
	if ev.Button != tea.MouseLeft {
		return m, nil
	}
	if m.mode != modeNormal {
		return m.dialogClick(ev)
	}
	if ev.Y == m.height-1 {
		return m.helpClick(ev.X)
	}
	m.message = ""
	m.sel.clear()
	if ev.Y == tabBarRow {
		if t, ok := tabAt(ev.X); ok {
			return m.switchTab(t)
		}
		return m, nil
	}
	if m.tab == tabStats {
		return m.statsClick(ev)
	}
	list, prev := m.paneRects()
	switch {
	case prev.contains(ev.X, ev.Y):
		m.previewFocus = true
		return m.selectStart(ev)
	case list.contains(ev.X, ev.Y):
		m.previewFocus = false
		row := ev.Y - list.y - 2 // the first row below the border is the header
		inside := ev.X > list.x && ev.X < list.x+list.w-1 && row >= 0 && row < m.listRows()
		if row == -1 && ev.X > list.x && ev.X < list.x+list.w-1 {
			return m.headerClick(ev.X-list.x-1, list.w-2)
		}
		if ls, n := m.otherList(); ls != nil {
			if idx := ls.top + row; inside && idx < n && idx != ls.cursor {
				ls.cursor = idx
				return m.preview(false)
			}
			return m, nil
		}
		idx := m.top + row
		if inside && idx < len(m.view) && idx != m.cursor {
			m.cursor = idx
			m.exchanges = initialExchanges
			return m.preview(true)
		}
	}
	return m, nil
}

// mouseWheel scrolls the pane under the pointer without moving the focus.
func (m Model) mouseWheel(ev tea.Mouse) (tea.Model, tea.Cmd) {
	if ev.Button != tea.MouseWheelUp && ev.Button != tea.MouseWheelDown {
		return m, nil
	}
	dir := 1
	if ev.Button == tea.MouseWheelUp {
		dir = -1
	}
	if m.mode != modeNormal {
		return m.dialogWheel(dir)
	}
	if m.tab == tabStats {
		return m.statsWheel(dir * wheelLineStep)
	}
	list, prev := m.paneRects()
	switch {
	case prev.contains(ev.X, ev.Y):
		delta := dir * wheelLineStep
		if delta < 0 {
			if next, cmd, ok := m.loadMore(); ok {
				return next, cmd
			}
			m.vp.ScrollUp(-delta)
		} else {
			m.vp.ScrollDown(delta)
		}
		if m.sel.dragging {
			m.sel.px, m.sel.py = ev.X, ev.Y
			m.dragHead()
		}
	case list.contains(ev.X, ev.Y):
		delta := dir * wheelRowStep
		if ls, n := m.otherList(); ls != nil {
			before := ls.cursor
			ls.cursor += delta
			ls.clamp(n, m.listRows())
			if ls.cursor != before {
				return m.preview(false)
			}
			return m, nil
		}
		before := m.cursor
		m.cursor += delta
		m.clampScroll()
		if m.cursor != before {
			m.exchanges = initialExchanges
			return m.preview(true)
		}
	}
	return m, nil
}

// headerClick sorts the Sessions list by the column header at pane column x;
// the other lists have no sort order.
func (m Model) headerClick(x, w int) (tea.Model, tea.Cmd) {
	if m.tab != tabSessions {
		return m, nil
	}
	if s, ok := m.sessHeaderSort(x, w); ok {
		if s == m.sort {
			m.sortRev = !m.sortRev
		} else {
			m.sort, m.sortRev = s, false
		}
		m.recompute()
		return m.preview(true)
	}
	return m, nil
}
