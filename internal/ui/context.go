package ui

import (
	"fmt"
	"strings"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// barSeg is one part of the context bar. prio orders what is dropped when the
// bar is too narrow: 0 is never dropped, 1 is the selection, 2 the message
// (shortened before it is dropped), 3 the job label, 4 its progress bar and 5
// the row hint.
type barSeg struct {
	text string
	prio int
}

const (
	prioCore = iota
	prioSelection
	prioMessage
	prioProgress
	prioBar
	prioHint
)

const barSep = "   "

// minMessageCells is the width below which a message is dropped instead of
// shortened.
const minMessageCells = 12

// joinBar lays the segments out left to right in w cells, dropping the least
// important ones first and never the core segments.
func joinBar(w int, segs []barSeg) string {
	build := func(s []barSeg) string {
		parts := make([]string, 0, len(s))
		for _, g := range s {
			if g.text != "" {
				parts = append(parts, g.text)
			}
		}
		return strings.Join(parts, barSep)
	}
	without := func(s []barSeg, prio int) []barSeg {
		out := make([]barSeg, 0, len(s))
		for _, g := range s {
			if g.prio != prio {
				out = append(out, g)
			}
		}
		return out
	}
	for _, prio := range []int{prioHint, prioBar, prioProgress} {
		if ansi.StringWidth(build(segs)) <= w {
			break
		}
		segs = without(segs, prio)
	}
	if ansi.StringWidth(build(segs)) > w {
		for i, g := range segs {
			if g.prio != prioMessage {
				continue
			}
			rest := without(segs, prioMessage)
			room := w - ansi.StringWidth(build(rest)) - len(barSep)
			if room < minMessageCells {
				segs = rest
				break
			}
			segs = append([]barSeg(nil), segs...)
			segs[i].text = ansi.Truncate(g.text, room, "…")
			break
		}
	}
	return ansi.Truncate(build(segs), w, "…")
}

// statusLine is the context bar under the tab bar.
func (m Model) statusLine(p palette) string {
	switch m.mode {
	case modeRename:
		return ansi.Truncate(p.accent.Render("rename: ")+m.input.View(), m.width, "…")
	case modeSearch:
		return joinBar(m.width, append(m.searchBarSegs(p), m.jobSegs(p)...))
	}
	var segs []barSeg
	switch m.tab {
	case tabMemories:
		segs = m.memBar(p)
	case tabOrphans:
		segs = m.orphBar(p)
	case tabStats:
		segs = []barSeg{{m.statsStatus(p), prioCore}}
	default:
		segs = m.sessBar(p)
	}
	segs = append(segs, m.jobSegs(p)...)
	segs = append(segs, m.noticeSeg(p))
	return joinBar(m.width, segs)
}

// noticeSeg is the message, colored by its kind.
func (m Model) noticeSeg(p palette) barSeg {
	if m.message == "" {
		return barSeg{}
	}
	st := p.yellow
	switch m.notice {
	case noticeOK:
		st = p.green
		if m.anim.flash.active {
			st = flashStyle(m.cfg.Dark, m.anim.flash.frame)
		}
	case noticeErr:
		st = p.red
	}
	return barSeg{st.Render(m.message), prioMessage}
}

// countsText is the "N of M · size" part of the bar.
func countsText(shown, total int, bytes int64) string {
	return fmt.Sprintf("%d of %d · %s", shown, total, HumanSize(bytes))
}

// selectionText is the "✓ N selected (size), K hidden" part of the bar, empty
// when nothing is selected.
func selectionText(p palette, n int, bytes int64, hidden int) string {
	if n == 0 {
		return ""
	}
	s := p.green.Render(fmt.Sprintf("✓ %d selected (%s)", n, HumanSize(bytes)))
	if hidden > 0 {
		s += p.yellow.Render(fmt.Sprintf(", %d hidden", hidden))
	}
	return s
}

// chipsText renders scope chips joined with a separator.
func chipsText(p palette, chips []string) string {
	styled := make([]string, len(chips))
	for i, c := range chips {
		styled[i] = p.yellow.Render(c)
	}
	return strings.Join(styled, p.muted.Render(" · "))
}

// scopeNames lists the active criteria of the Sessions list in a fixed order:
// search, project, secrets, filter.
func (m *Model) scopeNames() []string {
	var out []string
	switch {
	case m.query != "":
		out = append(out, fmt.Sprintf("search %q", strings.TrimSpace(m.query)))
	case m.searchQuery != "":
		out = append(out, fmt.Sprintf("text %q", m.searchQuery))
	}
	if m.projectOnly {
		out = append(out, m.projectChip())
	}
	if m.sec.only {
		out = append(out, "secrets")
	}
	if m.applied.Enabled() {
		out = append(out, ruleChip(m.applied))
	}
	return out
}

// ruleChip describes the criteria of a Filter dialog rule.
func ruleChip(r store.Rule) string {
	var parts []string
	if r.Empty {
		parts = append(parts, "empty")
	}
	if r.Older {
		parts = append(parts, fmt.Sprintf(">%dd", r.OlderDays))
	}
	if r.Fewer {
		parts = append(parts, fmt.Sprintf("<%d msgs", r.FewerMsgs))
	}
	if r.InProject {
		parts = append(parts, "in "+TildePath(r.Project))
	}
	if r.Larger {
		parts = append(parts, fmt.Sprintf(">%d MiB", r.LargerMiB))
	}
	if r.Continued {
		parts = append(parts, "continued")
	}
	if r.HasSecrets {
		parts = append(parts, "has secrets")
	}
	return strings.Join(parts, ", ")
}

// clearScope drops every criterion of the Sessions list at once and says which
// ones; the selection is untouched.
func (m Model) clearScope() (tea.Model, tea.Cmd) {
	names := m.scopeNames()
	if len(names) == 0 && !m.searching {
		return m, nil
	}
	m.query, m.searchQuery, m.searchHits, m.searching = "", "", nil, false
	m.projectOnly, m.projFilter = false, ""
	m.sec.only = false
	m.applied = store.Rule{}
	m.recompute()
	m.info("cleared " + strings.Join(names, ", "))
	return m.preview(false)
}

// sessParts is the row count and the selection text of the Sessions tab.
func (m Model) sessParts(p palette) (counts, selection string) {
	var shownBytes int64
	shown := make(map[string]bool, len(m.view))
	for _, i := range m.view {
		shownBytes += m.all[i].Bytes
		shown[m.all[i].Key()] = true
	}
	var sel, hidden int
	var selBytes int64
	for _, a := range m.all {
		if m.selected[a.Key()] {
			sel++
			selBytes += a.Bytes
			if !shown[a.Key()] {
				hidden++
			}
		}
	}
	return countsText(len(m.view), len(m.all), shownBytes), selectionText(p, sel, selBytes, hidden)
}

// sessBar is the context bar of the Sessions tab.
func (m Model) sessBar(p palette) []barSeg {
	lead := chipsText(p, m.scopeNames())
	counts, selection := m.sessParts(p)
	segs := []barSeg{{lead, prioCore}, {counts, prioCore}, {selection, prioSelection}}
	if m.unreadable > 0 {
		segs = append(segs, barSeg{p.yellow.Render(fmt.Sprintf("%d project %s unreadable", m.unreadable, plural(m.unreadable, "dir", "dirs"))), prioSelection})
	}
	if cur := m.current(); cur != nil {
		segs = append(segs, barSeg{m.statusHint(p, cur), prioHint})
	}
	return segs
}

// searchHint names the fields the search prompt of the active tab matches.
func (m Model) searchHint() string {
	switch {
	case m.tab == tabMemories:
		return "name, description, body, file, project, type"
	case m.tab == tabOrphans:
		return "kind, name, path, lead session"
	case m.textDepth:
		return "full text of every transcript, runs on ⏎"
	}
	return "title, project, prompts, branch, id"
}

// searchBarSegs is the context bar while the search prompt is open: the prompt,
// the fields it matches, then the live row count and the selection.
func (m Model) searchBarSegs(p palette) []barSeg {
	var counts, selection string
	switch m.tab {
	case tabMemories:
		counts, selection = m.memParts(p)
	case tabOrphans:
		counts, selection = m.orphParts(p)
	default:
		counts, selection = m.sessParts(p)
	}
	label := "search: "
	if m.tab == tabSessions && m.textDepth {
		label = "text search: "
	}
	in := m.input
	in.SetWidth(min(max(ansi.StringWidth(in.Value())+1, 8), max(m.width-40, 10)))
	return []barSeg{{p.accent.Render(label) + in.View(), prioCore}, {p.muted.Render(m.searchHint()), prioHint},
		{counts, prioCore}, {selection, prioSelection}}
}

// plural picks the singular or plural noun for n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// deleteTitle is the first line of a delete dialog: it names the target (the
// selection, with the rows the list does not show, or the row under the
// cursor) and how much is removed.
func deleteTitle(m Model, one, many string, n int, size string) string {
	what := "this " + one
	if m.delSelection {
		what = fmt.Sprintf("%d selected %s", n, plural(n, one, many))
		if m.delHidden > 0 {
			what += fmt.Sprintf(" (%d not shown in the list)", m.delHidden)
		}
	}
	return fmt.Sprintf("Delete %s · %s · permanent", what, size)
}

// emptyText is the placeholder of a list without rows; scoped says whether
// search criteria are active.
func (m Model) emptyText(noun string, scoped bool) string {
	if scoped {
		return fmt.Sprintf(" no %s match · esc shows all", noun)
	}
	return " no " + noun
}
