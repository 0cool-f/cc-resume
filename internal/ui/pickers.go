package ui

import (
	"fmt"
	"strings"
	"time"

	"cc-resume/internal/store"
	"cc-resume/internal/textsafe"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type pickerKind int

const (
	pickAgents pickerKind = iota
	pickLinks
	pickProjects
)

// pickerState is the list dialog shared by the subagent, link and project
// pickers. A filterable picker takes typed text as a case-insensitive
// substring filter and lists only the entries in shown (indexes into the
// kind's list); the others list every entry.
type pickerState struct {
	kind     pickerKind
	agents   []store.Subagent
	links    []store.Link
	projects []store.GroupStat
	window

	filterable bool
	filter     string
	shown      []int

	// the last entry click, for double-click detection
	clicked  bool
	clickIdx int
	clickAt  time.Time
}

func (p *pickerState) total() int {
	switch p.kind {
	case pickAgents:
		return len(p.agents)
	case pickLinks:
		return len(p.links)
	}
	return len(p.projects)
}

// len is the number of entries listed now.
func (p *pickerState) len() int {
	if p.filterable {
		return len(p.shown)
	}
	return p.total()
}

// at is the index into the kind's list of the entry shown in row i.
func (p *pickerState) at(i int) int {
	if p.filterable {
		return p.shown[i]
	}
	return i
}

// haystack is the text the filter matches for entry i of the kind's list.
func (p *pickerState) haystack(i int) string {
	switch p.kind {
	case pickAgents:
		return agentLine(p.agents[i])
	case pickLinks:
		return linkLine(p.links[i])
	}
	k := p.projects[i].Key
	return k + "\n" + TildePath(k)
}

// refilter recomputes shown for the current filter and puts the cursor on the
// first entry.
func (p *pickerState) refilter() {
	q := strings.ToLower(p.filter)
	p.shown = nil
	for i := 0; i < p.total(); i++ {
		if strings.Contains(strings.ToLower(p.haystack(i)), q) {
			p.shown = append(p.shown, i)
		}
	}
	p.cursor, p.top = 0, 0
}

// subState is an open subagent transcript; the parent preview position is
// kept to restore it on return.
type subState struct {
	sessionKey string
	agent      store.Subagent
	savedY     int
	savedExch  int
}

// subagents returns the subagents of s, cached per transcript size.
func (m *Model) subagents(s *store.Session) []store.Subagent {
	if s.Subagents == 0 {
		return nil
	}
	key := s.Key() + "|" + fmt.Sprint(s.Bytes)
	if list, ok := m.subsCache.get(key); ok {
		return list
	}
	list := store.ListSubagents(*s)
	m.subsCache.put(key, list)
	return list
}

func agentLine(a store.Subagent) string {
	out := a.Label()
	if a.Description != "" && a.Description != out {
		out += " — " + oneLine(a.Description)
	}
	if a.IsFork {
		out += " (fork)"
	}
	return out
}

func oneLine(s string) string { return textsafe.OneLine(s) }

func linkLine(l store.Link) string {
	out := fmt.Sprintf("%s %s", l.Kind, l.ID[:min(len(l.ID), 8)])
	switch {
	case !l.Found:
		out += " (not in the list)"
	}
	switch l.Status {
	case store.StatusLive:
		out += " ● live"
	case store.StatusEmpty, store.StatusStub:
		out += " ○ empty"
	}
	if l.Found && l.Title != "" {
		out += "  " + oneLine(l.Title)
	}
	return out
}

// breadcrumb is the session title and, when open, the subagent name.
func (m *Model) breadcrumb(s *store.Session) string {
	t := oneLineTitle(s.Title)
	if m.sub != nil {
		t += " › " + m.sub.agent.Label()
	}
	return t
}

func (m Model) openAgentPicker() (tea.Model, tea.Cmd) {
	s := m.current()
	if s == nil {
		return m, nil
	}
	agents := m.subagents(s)
	if len(agents) == 0 {
		m.info("this session has no subagents")
		return m, nil
	}
	m.picker = pickerState{kind: pickAgents, agents: agents}
	if m.sub != nil {
		for i, a := range agents {
			if a.ID == m.sub.agent.ID {
				m.picker.cursor = i
			}
		}
	}
	m.mode = modePicker
	return m, nil
}

func (m Model) openLinkPicker() (tea.Model, tea.Cmd) {
	s := m.current()
	if s == nil {
		return m, nil
	}
	links := store.ChainLinks(m.all, *s)
	if len(links) == 0 {
		m.info("this session has no linked sessions (none continued or forked from it)")
		return m, nil
	}
	m.picker = pickerState{kind: pickLinks, links: links}
	m.mode = modePicker
	return m, nil
}

// openProjectPicker lists the projects in the ranking order of the Stats tab.
func (m Model) openProjectPicker() (tea.Model, tea.Cmd) {
	projects := m.projectRanking()
	if len(projects) == 0 {
		m.info("no projects")
		return m, nil
	}
	m.picker = pickerState{kind: pickProjects, projects: projects, filterable: true}
	m.picker.refilter()
	m.mode = modePicker
	return m, nil
}

func (m Model) pickerKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	pk := &m.picker
	rows := m.pickerRows()
	typing := pk.filterable
	switch {
	case key == "esc":
		m.mode = modeNormal
		return m, nil
	case key == "q" && !typing:
		return m.quitNow()
	case pickerNav(key, typing):
		pk.navigate(key, pk.len(), rows)
	case key == "backspace" && typing:
		if r := []rune(pk.filter); len(r) > 0 {
			pk.filter = string(r[:len(r)-1])
			pk.refilter()
		}
	case typing && (msg.Text != "" || key == "space"):
		text := msg.Text
		if key == "space" {
			text = " "
		}
		pk.filter += text
		pk.refilter()
	case key == "enter":
		if pk.len() == 0 {
			return m, nil
		}
		m.mode = modeNormal
		i := pk.at(pk.cursor)
		switch pk.kind {
		case pickAgents:
			return m.openSub(pk.agents[i])
		case pickProjects:
			return m.openProject(pk.projects[i].Key)
		}
		return m.gotoLink(pk.links[i])
	}
	pk.clamp(pk.len(), rows)
	return m, nil
}

// pickerRows is the number of entries the picker shows at once.
func (m *Model) pickerRows() int { return max(m.height-bodyTop-1-4, 3) }

func (m Model) pickerDialog(p palette) string {
	pk := m.picker
	var b strings.Builder
	title := "Subagents"
	switch pk.kind {
	case pickLinks:
		title = "Linked sessions"
	case pickProjects:
		title = "Projects"
		if pk.filter != "" {
			title += fmt.Sprintf(" · %d of %d", pk.len(), pk.total())
		}
	}
	b.WriteString(p.accent.Bold(true).Render(title) + "\n")
	switch pk.kind {
	case pickAgents:
		b.WriteString(p.muted.Render("⏎ open the transcript in the preview · esc cancel") + "\n")
	case pickProjects:
		lead := "type to filter"
		if pk.filter != "" {
			lead = "filter: " + pk.filter
		}
		b.WriteString(ansi.Truncate(p.muted.Render(lead+" · ⏎ open in Sessions · esc cancel"), m.width, "…") + "\n")
	default:
		b.WriteString(p.muted.Render("⏎ jump to the session in the list · esc cancel") + "\n")
	}
	rows := m.pickerRows()
	sc := listScroll(pk.top, rows, pk.len())
	b.WriteString(dimHint(p, m.width, sc.upCandidates()) + "\n")
	if pk.len() == 0 {
		b.WriteString(p.muted.Render("  no project matches") + "\n")
	}
	for i := pk.top; i < pk.len() && i < pk.top+rows; i++ {
		var text string
		switch pk.kind {
		case pickAgents:
			a := pk.agents[pk.at(i)]
			text = fmt.Sprintf("%-40s  %8s  %s", fit(agentLine(a), 40, false), HumanSize(a.Size), shortAgentID(a.ID))
		case pickProjects:
			g := pk.projects[pk.at(i)]
			text = fmt.Sprintf("%s %*d %*s %*s", fit(TildePath(g.Key), 40, true), cntW, g.Sessions, sizeW, HumanSize(g.Bytes), costW, fmtCost(g.CostUSD))
		default:
			text = linkLine(pk.links[pk.at(i)])
		}
		if i == pk.cursor {
			b.WriteString(p.curBg.Render(fit("> "+text, max(m.width, 20), false)) + "\n")
		} else {
			b.WriteString(ansi.Truncate("  "+text, m.width, "…") + "\n")
		}
	}
	if hint := dimHint(p, m.width, sc.downCandidates()); hint != "" {
		b.WriteString(hint) // takes the blank line the dialog leaves above the help line
	}
	return b.String()
}

func shortAgentID(id string) string { return id[:min(len(id), 12)] }

// openSub shows the transcript of a subagent in the preview.
func (m Model) openSub(a store.Subagent) (tea.Model, tea.Cmd) {
	s := m.current()
	if s == nil {
		return m, nil
	}
	if m.sub == nil {
		m.sub = &subState{sessionKey: s.Key(), savedY: m.vp.YOffset(), savedExch: m.exchanges}
	}
	m.sub.agent = a
	m.exchanges = initialExchanges
	m.previewFocus = true
	return m.preview(false)
}

// closeSub returns from a subagent transcript to the parent preview at the
// position it was left.
func (m Model) closeSub() (tea.Model, tea.Cmd) {
	y := m.sub.savedY
	m.exchanges = m.sub.savedExch
	m.restoreY = &y
	m.sub = nil
	return m.preview(false)
}

// gotoLink moves the list cursor to a linked session, clearing the filters
// that hide it.
func (m Model) gotoLink(l store.Link) (tea.Model, tea.Cmd) {
	target := m.sessionByID(l.ID)
	if target == nil {
		m.fail(fmt.Sprintf("session %s is not in the list", l.ID))
		return m, nil
	}
	find := func() int {
		for i, idx := range m.view {
			if m.all[idx].ID == l.ID {
				return i
			}
		}
		return -1
	}
	var cleared []string
	clearers := []struct {
		name string
		on   func() bool
		off  func()
	}{
		{"search", func() bool { return m.query != "" }, func() { m.query = "" }},
		{"text search", func() bool { return m.searchQuery != "" }, func() { m.searchQuery, m.searchHits, m.searching = "", nil, false }},
		{"project", func() bool { return m.projectOnly }, func() { m.projectOnly, m.projFilter = false, "" }},
		{"secrets", func() bool { return m.sec.only }, func() { m.sec.only = false }},
		{"filter", func() bool { return m.applied.Enabled() }, func() { m.applied = store.Rule{} }},
	}
	idx := find()
	for _, c := range clearers {
		if idx >= 0 {
			break
		}
		if c.on() {
			c.off()
			m.recompute()
			cleared = append(cleared, c.name)
			idx = find()
		}
	}
	if idx < 0 {
		m.fail(fmt.Sprintf("cannot show session %s in the list", l.ID))
		return m, nil
	}
	m.sub = nil
	m.cursor = idx
	m.exchanges = initialExchanges
	m.clampScroll()
	msg := "jumped to " + l.ID[:min(len(l.ID), 8)]
	if len(cleared) > 0 {
		msg += " (cleared " + strings.Join(cleared, ", ") + ")"
	}
	m.info(msg)
	return m.preview(false)
}

// pickerNav reports whether key moves the picker cursor; letter keys are
// filter text in a filterable picker.
func pickerNav(key string, typing bool) bool {
	switch key {
	case "up", "down", "pgup", "pgdown", "home", "end", "ctrl+u", "ctrl+d":
		return true
	case "k", "j", "g", "G":
		return !typing
	}
	return false
}
