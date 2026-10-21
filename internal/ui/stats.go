package ui

import (
	"fmt"
	"strings"

	"cc-resume/internal/datefmt"
	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// statsMonths is the number of calendar months shown in the monthly section.
const statsMonths = 12

// statsCostNote is the footnote of the stats page.
const statsCostNote = "Costs are Claude Code's API-price estimates (cost-state); sessions without a cost record show -."

// Column widths of the stats rows; the cost column holds the "API-EQ COST" header.
const (
	cntW  = 6
	sizeW = 10
	costW = 11
)

// statsView is the state of the Stats tab; the scroll offset is a row
// index into statRows.
type statsView struct {
	loaded, loading bool
	cats            []store.CategoryStat
	sort            store.GroupSort
	top             int
}

type statsLoadedMsg struct{ cats []store.CategoryStat }

type statKind int

const (
	statBlank statKind = iota
	statHeading
	statHeader
	statCategory
	statProject
	statMonth
	statNote
)

// statRow is one line of the stats pane; bar is the fraction of the section
// maximum drawn as a horizontal bar, and rank/ofTotal place the row among the
// ofTotal bars of its section in displayed order, which picks its color.
type statRow struct {
	kind     statKind
	label    string
	count    int
	bytes    int64
	cost     float64
	bar      float64
	rank     int
	ofTotal  int
	included bool
	project  string // project key, set on project rows only
}

func (m *Model) loadStats() tea.Cmd {
	m.stats.loading = true
	dir := m.cfg.ClaudeDir
	return func() tea.Msg { return statsLoadedMsg{store.ScanCategories(dir)} }
}

// statsPaneRows is the number of content rows of the full-width stats pane.
func (m *Model) statsPaneRows() int { return max(m.height-bodyTop-1-2, 1) }

// statsRect is the screen rectangle of the stats pane, borders included.
func (m *Model) statsRect() rect { return rect{0, bodyTop, m.width, max(m.height-bodyTop-1, 4)} }

func barFractions(vals []float64) []float64 {
	var mx float64
	for _, v := range vals {
		mx = max(mx, v)
	}
	out := make([]float64, len(vals))
	for i, v := range vals {
		if mx > 0 {
			out[i] = v / mx
		}
	}
	return out
}

func groupMetric(g store.GroupStat, by store.GroupSort) float64 {
	switch by {
	case store.SortByCost:
		return g.CostUSD
	case store.SortBySessions:
		return float64(g.Sessions)
	}
	return float64(g.Bytes)
}

// projectRanking is the projects ordered by the active stats sort.
func (m *Model) projectRanking() []store.GroupStat {
	projects := store.StatsByProject(m.all)
	store.SortGroups(projects, m.stats.sort)
	return projects
}

// statRows builds every line of the stats pane from the loaded sessions and
// category scan.
func (m *Model) statRows() []statRow {
	var rows []statRow
	rows = append(rows, statRow{kind: statHeading, label: "Disk usage by category"},
		statRow{kind: statHeader, label: "category", count: -1})
	if !m.stats.loaded {
		rows = append(rows, statRow{kind: statNote, label: "scanning…"})
	}
	var total int64
	var catVals []float64
	for _, c := range m.stats.cats {
		catVals = append(catVals, float64(c.Bytes))
		if !c.Included {
			total += c.Bytes
		}
	}
	fr := barFractions(catVals)
	for i, c := range m.stats.cats {
		rows = append(rows, statRow{kind: statCategory, label: c.Name, count: c.Files, bytes: c.Bytes, bar: fr[i], rank: i, ofTotal: len(fr), included: c.Included})
	}
	if m.stats.loaded {
		rows = append(rows, statRow{kind: statCategory, label: "total", bytes: total, count: -1})
	}
	if m.secretsEnabled() {
		rows = append(rows, statRow{kind: statBlank}, statRow{kind: statNote, label: m.secretsStatLine()})
	}

	projects := m.projectRanking()
	rows = append(rows, statRow{kind: statBlank},
		statRow{kind: statHeading, label: fmt.Sprintf("By project · sorted by %s (s to change) · p/⏎ or click to open one", m.stats.sort)},
		statRow{kind: statHeader, label: "project", count: 0})
	vals := make([]float64, len(projects))
	for i, g := range projects {
		vals[i] = groupMetric(g, m.stats.sort)
	}
	fr = barFractions(vals)
	for i, g := range projects {
		rows = append(rows, statRow{kind: statProject, label: TildePath(g.Key), project: g.Key,
			count: g.Sessions, bytes: g.Bytes, cost: g.CostUSD, bar: fr[i], rank: i, ofTotal: len(fr)})
	}

	months, earlier := store.StatsByMonth(m.all, m.now(), statsMonths)
	if earlier.Sessions > 0 {
		months = append(months, earlier)
	}
	rows = append(rows, statRow{kind: statBlank},
		statRow{kind: statHeading, label: fmt.Sprintf("By month · last %d, by last activity", statsMonths)},
		statRow{kind: statHeader, label: "month", count: 0})
	vals = vals[:0] // reused for the months below
	for _, g := range months {
		vals = append(vals, groupMetric(g, m.stats.sort)) //nolint:makezero // vals was resliced to length 0 above
	}
	fr = barFractions(vals)
	for i, g := range months {
		rows = append(rows, statRow{kind: statMonth, label: datefmt.Month(g.Key), count: g.Sessions, bytes: g.Bytes, cost: g.CostUSD, bar: fr[i], rank: i, ofTotal: len(fr)})
	}
	rows = append(rows, statRow{kind: statBlank}, statRow{kind: statNote, label: statsCostNote})
	return rows
}

// statsClamp keeps the scroll offset in range; a page that fits the pane
// never scrolls.
func (m *Model) statsClamp() {
	m.stats.top = max(min(m.stats.top, len(m.statRows())-m.statsPaneRows()), 0)
}

func (m Model) statsKey(key string) (tea.Model, tea.Cmd) {
	st := &m.stats
	h := m.statsPaneRows()
	switch key {
	case "p", "enter":
		return m.openProjectPicker()
	case "s":
		st.sort = (st.sort + 1) % 3
	case "up", "k":
		st.top--
	case "down", "j":
		st.top++
	case "pgup", "ctrl+u":
		st.top -= h
	case "pgdown", "ctrl+d":
		st.top += h
	case "home", "g":
		st.top = 0
	case "end", "G":
		st.top = len(m.statRows())
	case "esc":
	default:
		if len([]rune(key)) == 1 || key == "space" {
			m.info("not available on " + tabNames[m.tab])
		}
	}
	m.statsClamp()
	return m, nil
}

// statsWheel scrolls the stats pane by delta rows.
func (m Model) statsWheel(delta int) (tea.Model, tea.Cmd) {
	m.stats.top += delta
	m.statsClamp()
	return m, nil
}

// statsClick opens the project under a click on the stats pane.
func (m Model) statsClick(ev tea.Mouse) (tea.Model, tea.Cmd) {
	r := m.statsRect()
	row := ev.Y - r.y - 1
	if !r.contains(ev.X, ev.Y) || ev.X == r.x || ev.X == r.x+r.w-1 || row < 0 || row >= m.statsPaneRows() {
		return m, nil
	}
	rows := m.statRows()
	if idx := m.stats.top + row; idx < len(rows) && rows[idx].kind == statProject {
		return m.openProject(rows[idx].project)
	}
	return m, nil
}

// openProject switches to the Sessions tab scoped to the project key, dropping
// the other criteria.
func (m Model) openProject(key string) (tea.Model, tea.Cmd) {
	if key == "" {
		return m, nil
	}
	m.tab, m.previewFocus = tabSessions, false
	m.projectOnly, m.projFilter = true, key
	m.query, m.searchQuery, m.searchHits, m.searching = "", "", nil, false
	m.sec.only, m.applied = false, store.Rule{}
	m.message = ""
	m.resizeViewport()
	m.recompute()
	return m.preview(false)
}

func (m Model) statsStatus(p palette) string {
	var total int64
	var cost float64
	for _, s := range m.all {
		total += s.Bytes
		cost += s.CostUSD
	}
	return fmt.Sprintf("%d sessions · %s · $%.2f API-est. cost", len(m.all), HumanSize(total), cost)
}

func fmtCost(c float64) string {
	if c == 0 {
		return "-"
	}
	return fmt.Sprintf("$%.2f", c)
}

// bar draws frac of width cells with half-cell resolution.
func bar(frac float64, width int) string {
	n := int(frac*float64(width*2) + 0.5)
	s := strings.Repeat("█", n/2)
	if n%2 == 1 {
		s += "▌"
	}
	return s
}

// statsLines renders the visible rows of the stats pane, w cells wide.
func (m Model) statsLines(p palette, w, h int) []string {
	rows := m.statRows()
	lw := min(max(w/3, 16), 36)
	const numW = cntW + 1 + sizeW + 1 + costW
	barW := w - lw - 1 - numW - 1
	var out []string
	for i := m.stats.top; i < len(rows) && i < m.stats.top+h; i++ {
		r := rows[i]
		var line string
		switch r.kind {
		case statHeading:
			line = p.accent.Bold(true).Render(r.label)
		case statNote:
			line = p.muted.Render(ansi.Truncate(r.label, w, "…"))
		case statHeader:
			cnt := "sess"
			if r.count < 0 {
				cnt = "files"
			}
			cost := "API-EQ COST"
			if r.count < 0 {
				cost = ""
			}
			line = p.muted.Render(fit(r.label, lw, false) + fmt.Sprintf(" %*s %*s %*s", cntW, cnt, sizeW, "size", costW, cost))
		case statCategory, statProject, statMonth:
			label := fit(r.label, lw, r.kind == statProject)
			if r.kind == statProject {
				text := strings.TrimRight(label, " ")
				label = p.text.Underline(true).Render(text) + label[len(text):]
			}
			cnt := fmt.Sprintf("%*d", cntW, r.count)
			if r.count < 0 {
				cnt = fmt.Sprintf("%*s", cntW, "")
			}
			cost := fmt.Sprintf("%*s", costW, fmtCost(r.cost))
			if r.kind == statCategory {
				cost = fmt.Sprintf("%*s", costW, "")
			}
			line = fmt.Sprintf("%s %s %*s %s", label, cnt, sizeW, HumanSize(r.bytes), cost)
			if r.included {
				line = p.muted.Render(line)
			}
			if barW >= 4 && r.bar > 0 {
				line += " " + gradientBar(m.cfg.Dark, r.kind, r.rank, r.ofTotal, r.bar, barW)
			}
		}
		out = append(out, line)
	}
	return out
}
