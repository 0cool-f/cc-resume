package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type tab int

const (
	tabSessions tab = iota
	tabMemories
	tabOrphans
	tabStats
	tabCount
)

var tabNames = [tabCount]string{"Sessions", "Memories", "Orphans", "Stats"}

// tabBarRow is the screen row of the tab bar.
const tabBarRow = 0

// listState is the cursor, scroll, search query and selection of a list view.
type listState struct {
	window
	query    string
	selected map[string]bool
	sort     listSort // row order of Memories and Orphans; Sessions keeps its own
}

func newListState() listState { return listState{selected: map[string]bool{}} }

// listSort is the row order of the Memories and Orphans lists; the zero value
// is the order the scan produced.
type listSort int

const (
	sortScan listSort = iota
	sortName
	sortOtherSize
	sortOtherDate
	listSortCount
)

// label names the order in the pane title; the scan order is project for
// memories and size for orphans, which are grouped by kind first.
func (s listSort) label(t tab) string {
	switch s {
	case sortName:
		return "name"
	case sortOtherSize:
		return "size"
	case sortOtherDate:
		return "date"
	}
	if t == tabMemories {
		return "project"
	}
	return "size"
}

// tabSpans returns the [start, end) screen columns of each tab label.
func tabSpans() [tabCount][2]int {
	var spans [tabCount][2]int
	x := 0
	for i := range spans {
		w := ansi.StringWidth(tabLabel(tab(i)))
		spans[i] = [2]int{x, x + w}
		x += w + 1
	}
	return spans
}

func tabLabel(t tab) string { return " " + strconv.Itoa(int(t)+1) + " " + tabNames[t] + " " }

func (m Model) tabBar(p palette) string {
	parts := make([]string, 0, tabCount)
	for i := range tabCount {
		if i == m.tab {
			parts = append(parts, p.curBg.Render(tabLabel(i)))
		} else {
			parts = append(parts, p.muted.Render(tabLabel(i)))
		}
	}
	bar := strings.Join(parts, " ")
	if m.cfg.DryRun {
		badge := p.yellow.Bold(true).Render(dryRunBadge)
		if pad := m.width - ansi.StringWidth(bar) - ansi.StringWidth(dryRunBadge) - 1; pad > 0 {
			bar += strings.Repeat(" ", pad) + badge
		}
	}
	return ansi.Truncate(bar, m.width, "")
}

// dryRunBadge is shown at the right end of the tab bar under --dry-run.
const dryRunBadge = "DRY RUN"

// tabAt returns the tab under screen column x on the tab bar.
func tabAt(x int) (tab, bool) {
	for i, s := range tabSpans() {
		if x >= s[0] && x < s[1] {
			return tab(i), true
		}
	}
	return 0, false
}

// switchTab activates t, loading its data on first use.
func (m Model) switchTab(t tab) (tea.Model, tea.Cmd) {
	if t == m.tab {
		return m, nil
	}
	m.tab = t
	m.sel.clear()
	m.previewFocus = false
	m.hidden, m.loading, m.loadingMore = 0, false, false
	m.resizeViewport()
	if ls, n := m.otherList(); ls != nil {
		ls.clamp(n, m.listRows())
	}
	var cmd tea.Cmd
	switch t {
	case tabMemories:
		if !m.mem.loaded && !m.mem.loading {
			cmd = m.loadMemories()
		}
	case tabOrphans:
		if !m.orph.loaded && !m.orph.loading {
			cmd = m.loadOrphans()
		}
	case tabStats:
		if !m.stats.loading {
			cmd = m.loadStats()
		}
	}
	next, pc := m.preview(false)
	return next, tea.Batch(cmd, pc)
}

// otherList returns the list state and row count of the memories or orphans
// view, or nil on the other tabs.
func (m *Model) otherList() (*listState, int) {
	switch m.tab {
	case tabMemories:
		return &m.mem.list, len(m.mem.view)
	case tabOrphans:
		return &m.orph.list, len(m.orph.view)
	}
	return nil, 0
}

// otherKeyAt returns the selection key of row i of the active other view.
func (m *Model) otherKeyAt(i int) string {
	if m.tab == tabMemories {
		return m.mem.items[m.mem.view[i]].Key()
	}
	return m.orph.items[m.orph.view[i]].Key()
}

func (m *Model) otherRecompute() {
	switch m.tab {
	case tabMemories:
		m.memRecompute()
	case tabOrphans:
		m.orphRecompute()
	}
}

// sessionsOnlyKeys act on sessions; the other lists answer them with a message.
const sessionsOnlyKeys = "enter o R e A L r p S t n N x"

// otherKey handles a key in normal mode on the memories and orphans tabs.
func (m Model) otherKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	ls, n := m.otherList()
	if ls == nil {
		return m, nil
	}
	switch key {
	case "esc":
		return m.clearOtherSearch()
	case "/":
		m.prevQuery = ls.query
		m.mode = modeSearch
		m.input.SetValue(ls.query)
		return m, m.input.Focus()
	case "d":
		return m.startOtherDelete()
	case "space":
		prev := ls.cursor
		m.toggleOther(ls, n)
		return m.afterOtherMove(prev)
	case "a":
		m.selectAll(ls)
		return m, nil
	case "u":
		m.clearSelection()
		return m, nil
	case "c":
		return m.copyCurrent()
	case "s":
		ls.sort = (ls.sort + 1) % listSortCount
		if m.tab == tabOrphans && ls.sort == sortOtherSize {
			// The scan order of orphans is already by size.
			ls.sort++
		}
		m.otherRecompute()
		return m.preview(false)
	}
	if strings.Contains(" "+sessionsOnlyKeys+" ", " "+key+" ") {
		m.info("not available on " + tabNames[m.tab])
		return m, nil
	}
	if m.previewFocus {
		switch key {
		case "g", "home":
			m.vp.GotoTop()
			return m, nil
		case "G", "end":
			m.vp.GotoBottom()
			return m, nil
		}
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	}
	prev := ls.cursor
	ls.navigate(key, n, m.listRows())
	return m.afterOtherMove(prev)
}

// afterOtherMove clamps the cursor of the memories or orphans list and
// refreshes the preview when the cursor left row prev; it works on its own
// copy of the model, so the list is looked up again instead of passed in.
func (m Model) afterOtherMove(prev int) (tea.Model, tea.Cmd) {
	ls, n := m.otherList()
	ls.clamp(n, m.listRows())
	if ls.cursor != prev {
		return m.preview(false)
	}
	return m, nil
}

// toggleOther selects or deselects the row under the cursor and moves down;
// the memory index is never selectable.
func (m *Model) toggleOther(ls *listState, n int) {
	if n == 0 {
		return
	}
	k := m.otherKeyAt(ls.cursor)
	if e := m.memCurrent(); m.tab == tabMemories && e != nil && e.IsIndex {
		// the index is never deleted, so it is not selectable
	} else if ls.selected[k] {
		delete(ls.selected, k)
	} else {
		ls.selected[k] = true
	}
	ls.cursor++
}

// clearOtherSearch drops the search of the memories or orphans list.
func (m Model) clearOtherSearch() (tea.Model, tea.Cmd) {
	ls, _ := m.otherList()
	if ls == nil || ls.query == "" {
		return m, nil
	}
	m.info(fmt.Sprintf("cleared search %q", ls.query))
	ls.query = ""
	m.otherRecompute()
	return m.preview(false)
}

// selectAll toggles the selection of every filtered row; on the orphans tab it
// covers the kind group of the row under the cursor.
func (m *Model) selectAll(ls *listState) {
	var keys []string
	switch m.tab {
	case tabMemories:
		for _, i := range m.mem.view {
			if !m.mem.items[i].IsIndex {
				keys = append(keys, m.mem.items[i].Key())
			}
		}
	case tabOrphans:
		if o := m.orphCurrent(); o != nil {
			for _, i := range m.orph.view {
				if m.orph.items[i].Kind == o.Kind {
					keys = append(keys, m.orph.items[i].Key())
				}
			}
		}
	}
	all := len(keys) > 0
	for _, k := range keys {
		all = all && ls.selected[k]
	}
	for _, k := range keys {
		if all {
			delete(ls.selected, k)
		} else {
			ls.selected[k] = true
		}
	}
}

// otherInputKey handles the search prompt of the memories and orphans tabs.
func (m Model) otherInputKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	ls, _ := m.otherList()
	if ls == nil {
		m.mode = modeNormal
		return m, nil
	}
	switch key {
	case "esc":
		ls.query = m.prevQuery
		m.mode = modeNormal
		m.input.Blur()
		m.otherRecompute()
		return m.preview(false)
	case "enter":
		ls.query = strings.TrimSpace(m.input.Value())
		m.mode = modeNormal
		m.input.Blur()
		m.otherRecompute()
		return m.preview(false)
	case "tab":
		return m, nil
	}
	return m.otherEdit(msg)
}

// otherEdit feeds an edit of the memories or orphans prompt to the input and
// filters the list as the text changes.
func (m Model) otherEdit(msg tea.Msg) (tea.Model, tea.Cmd) {
	ls, _ := m.otherList()
	if ls == nil {
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	ls.query = m.input.Value()
	m.otherRecompute()
	next, pc := m.preview(false)
	return next, tea.Batch(cmd, pc)
}

func (m Model) startOtherDelete() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() {
		return m, nil
	}
	switch m.tab {
	case tabMemories:
		return m.startMemoryDelete()
	case tabOrphans:
		return m.startOrphanDelete()
	}
	return m, nil
}

// bodyView renders the two panes of the active tab.
func (m Model) bodyView(p palette) string {
	if m.tab == tabStats {
		r := m.statsRect()
		return box(m.statsLines(p, r.w-2, m.statsPaneRows()), r.w, r.h, fmt.Sprintf(" Stats · projects by %s ", m.stats.sort), true, m.statsScroll(), p)
	}
	lw, lh, pw, ph := m.layout()
	rows := append([]string{m.tabListHeader(p, lw-2)}, m.tabListLines(p, lw-2, lh-3)...)
	list := box(rows, lw, lh, m.tabListTitle(), !m.previewFocus, m.listScrollInfo(), p)
	prevRows := append(append([]string{}, m.hdr...), m.highlightView(strings.Split(m.vp.View(), "\n"))...)
	prev := box(prevRows, pw, ph, m.tabPreviewTitle(), m.previewFocus, m.previewScroll(), p)
	if m.width >= sideBySideMin {
		return lipgloss.JoinHorizontal(lipgloss.Top, list, prev)
	}
	return lipgloss.JoinVertical(lipgloss.Left, list, prev)
}

// tabListHeader is the fixed column header row of the active list.
func (m Model) tabListHeader(p palette, w int) string {
	switch m.tab {
	case tabMemories:
		return m.memHeaderRow(p, w)
	case tabOrphans:
		return m.orphHeaderRow(p, w)
	}
	return m.sessHeader(p, w)
}

func (m Model) tabListLines(p palette, w, h int) []string {
	switch m.tab {
	case tabMemories:
		return m.memLines(p, w, h)
	case tabOrphans:
		return m.orphLines(p, w, h)
	}
	return m.listLines(p, w, h)
}

func (m Model) tabListTitle() string {
	switch m.tab {
	case tabMemories:
		return " Memories · sort: " + m.mem.list.sort.label(tabMemories) + " "
	case tabOrphans:
		return " Orphans · sort: " + m.orph.list.sort.label(tabOrphans) + " "
	}
	return m.listTitle()
}

func (m Model) tabPreviewTitle() string {
	switch m.tab {
	case tabMemories:
		if e := m.memCurrent(); e != nil {
			return " " + e.File + " "
		}
		return " Preview "
	case tabOrphans:
		if o := m.orphCurrent(); o != nil {
			return " " + o.Kind.String() + "/" + o.Name + " "
		}
		return " Preview "
	}
	return m.previewTitle()
}
