package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"cc-resume/internal/datefmt"
	"cc-resume/internal/store"
	"cc-resume/internal/transcript"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// memView is the state of the Memories tab.
type memView struct {
	loaded, loading bool
	items           []store.Memory
	view            []int // indexes into items, after filtering
	list            listState
	plan            store.MemoryPlan
	// viewKeys and viewPos are the rows and the cursor when the delete dialog
	// opened; keepAfter is the row the cursor goes to once the list reloads.
	viewKeys  []string
	viewPos   int
	keepAfter string
}

type memLoadedMsg struct{ items []store.Memory }

type memDeleteDoneMsg struct {
	freed   int64
	count   int // entries planned
	removed int // entries this process removed
	gone    int // entries that were already gone
	failed  int // entries that could not be removed
	err     string
	dry     bool
}

func (m *Model) loadMemories() tea.Cmd {
	m.mem.loading = true
	dir, sessions := m.cfg.ClaudeDir, append([]store.Session(nil), m.all...)
	return func() tea.Msg {
		items, _ := store.ScanMemories(dir, sessions)
		return memLoadedMsg{items}
	}
}

func (m Model) memCurrent() *store.Memory {
	if c := m.mem.list.cursor; c >= 0 && c < len(m.mem.view) && m.mem.view[c] < len(m.mem.items) {
		return &m.mem.items[m.mem.view[c]]
	}
	return nil
}

func (m *Model) memRecompute() {
	keep := ""
	if e := m.memCurrent(); e != nil {
		keep = e.Key()
	}
	m.memRecomputeKeep(keep)
}

// memRecomputeKeep rebuilds the filtered view and puts the cursor on the entry
// with key keep when it is still listed.
func (m *Model) memRecomputeKeep(keep string) {
	tokens := strings.Fields(strings.ToLower(m.mem.list.query))
	m.mem.view = m.mem.view[:0]
	for i, e := range m.mem.items {
		hay := strings.ToLower(strings.Join([]string{e.Name, e.Description, e.Body, e.File, e.Project, e.Type}, "\n"))
		ok := true
		for _, t := range tokens {
			ok = ok && strings.Contains(hay, t)
		}
		if ok {
			m.mem.view = append(m.mem.view, i)
		}
	}
	if m.mem.list.sort != sortScan {
		sort.SliceStable(m.mem.view, func(a, b int) bool {
			return memBefore(m.mem.list.sort, m.mem.items[m.mem.view[a]], m.mem.items[m.mem.view[b]])
		})
	}
	m.mem.list.cursor = 0
	for i, idx := range m.mem.view {
		if m.mem.items[idx].Key() == keep {
			m.mem.list.cursor = i
			break
		}
	}
	m.mem.list.top = 0
	m.mem.list.clamp(len(m.mem.view), m.listRows())
}

// memBefore orders two memories under mode; every order ends with project
// directory, file name and key so equal rows keep a fixed position.
func memBefore(mode listSort, x, y store.Memory) bool {
	switch mode {
	case sortName:
		if a, b := strings.ToLower(x.Name), strings.ToLower(y.Name); a != b {
			return a < b
		}
	case sortOtherSize:
		if x.Size != y.Size {
			return x.Size > y.Size
		}
	case sortOtherDate:
		if !x.ModTime.Equal(y.ModTime) {
			return x.ModTime.After(y.ModTime)
		}
	}
	if x.ProjectDir != y.ProjectDir {
		return x.ProjectDir < y.ProjectDir
	}
	if x.File != y.File {
		return x.File < y.File
	}
	return x.Key() < y.Key()
}

// memCounts returns the number of unindexed files and broken index rows.
func (m Model) memCounts() (unindexed, broken int) {
	for _, e := range m.mem.items {
		switch {
		case e.Broken:
			broken++
		case !e.IsIndex && !e.Indexed:
			unindexed++
		}
	}
	return
}

// memParts is the row count and the selection text of the Memories tab.
func (m Model) memParts(p palette) (counts, selection string) {
	var shownBytes, selBytes int64
	shown := make(map[string]bool, len(m.mem.view))
	for _, i := range m.mem.view {
		shownBytes += m.mem.items[i].Size
		shown[m.mem.items[i].Key()] = true
	}
	var sel, hidden int
	for _, e := range m.mem.items {
		if m.mem.list.selected[e.Key()] {
			sel++
			selBytes += e.Size
			if !shown[e.Key()] {
				hidden++
			}
		}
	}
	return countsText(len(m.mem.view), len(m.mem.items), shownBytes), selectionText(p, sel, selBytes, hidden)
}

// memBar is the context bar of the Memories tab.
func (m Model) memBar(p palette) []barSeg {
	if !m.mem.loaded {
		return nil
	}
	un, br := m.memCounts()
	counts, selection := m.memParts(p)
	segs := []barSeg{{chipsText(p, queryChips(m.mem.list.query)), prioCore}, {counts, prioCore}, {selection, prioSelection}}
	if un > 0 {
		segs = append(segs, barSeg{p.yellow.Render(fmt.Sprintf("%d not in index", un)), prioProgress})
	}
	if br > 0 {
		segs = append(segs, barSeg{p.red.Render(fmt.Sprintf("%d broken index rows", br)), prioProgress})
	}
	return segs
}

// queryChips is the search chip of a list, none for an empty query.
func queryChips(q string) []string {
	if q = strings.TrimSpace(q); q != "" {
		return []string{fmt.Sprintf("search %q", q)}
	}
	return nil
}

func (m Model) memLines(p palette, w, h int) []string {
	ls := m.mem.list
	if !m.mem.loaded {
		return []string{p.muted.Render(" Scanning…")}
	}
	if len(m.mem.view) == 0 {
		return []string{p.muted.Render(m.emptyText("memories", ls.query != ""))}
	}
	pw := min(max(w/6, 8), 16)
	nw := min(max(w/4, 12), 26)
	lines := make([]string, 0, h)
	for i := ls.top; i < len(m.mem.view) && i < ls.top+h; i++ {
		e := m.mem.items[m.mem.view[i]]
		mark := " "
		if ls.selected[e.Key()] {
			mark = "✓"
		}
		name := e.Name
		if name == "" {
			name = e.File
		}
		flag, date := "yes", ""
		switch {
		case e.IsIndex:
			flag = " - "
		case e.Broken:
			flag = "BRK"
		case !e.Indexed:
			flag = "NO "
		}
		if !e.Broken {
			date = datefmt.Short(e.ModTime, m.now())
		}
		row := fmt.Sprintf("%s %s %s %s %s %s %s", mark,
			fit(TildePath(e.Project), pw, true), fit(name, nw, false), fit(e.Type, 9, false),
			flag, fit(date, 11, false), e.Description)
		if i == ls.cursor {
			lines = append(lines, p.curBg.Render(fit(row, w, false)))
			continue
		}
		row = fit(row, w, false)
		switch flag {
		case "NO ":
			row = strings.Replace(row, flag, p.yellow.Render(flag), 1)
		case "BRK":
			row = strings.Replace(row, flag, p.red.Render(flag), 1)
		}
		lines = append(lines, row)
	}
	return lines
}

// showMemory fills the preview with the memory under the cursor.
func (m Model) showMemory() (tea.Model, tea.Cmd) {
	e := m.memCurrent()
	switch {
	case !m.mem.loaded:
		m.setContent(mutedText(m.cfg.Dark, "Scanning memories…"))
	case e == nil:
		m.setContent(mutedText(m.cfg.Dark, "(nothing selected)"))
	default:
		m.setContent(m.memHeader(e) + m.memBody(e))
	}
	m.vp.GotoTop()
	return m, nil
}

func (m Model) memBody(e *store.Memory) string {
	switch {
	case e.Broken:
		return ""
	case e.IsIndex:
		return transcript.Markdown(e.Body, m.vp.Width(), m.cfg.Dark)
	}
	return transcript.Markdown(store.AnnotateLinks(e.Body, e.Links), m.vp.Width(), m.cfg.Dark)
}

func (m Model) memHeader(e *store.Memory) string {
	p := newPalette(m.cfg.Dark)
	w := max(m.vp.Width(), 20)
	var b strings.Builder
	line := func(label, val string) {
		if val != "" {
			b.WriteString(ansi.Truncate(p.muted.Render(fmt.Sprintf("%-10s", label))+val, w, "…") + "\n")
		}
	}
	title := e.Name
	if title == "" {
		title = e.File
	}
	b.WriteString(ansi.Truncate(p.accent.Bold(true).Render(title), w, "…") + "\n")
	dir := filepath.Join(m.cfg.ClaudeDir, "projects", e.ProjectDir, "memory")
	if e.Broken {
		line("index", tailFit(m.relPath(filepath.Join(dir, store.IndexFile)), w-10))
		line("file", e.File)
		b.WriteString(p.red.Render(fmt.Sprintf("broken index row (line %d): the file does not exist", e.IndexLine)) + "\n")
		b.WriteString(p.red.Render("delete removes only that row") + "\n")
		b.WriteString(p.muted.Render(strings.Repeat("━", w)) + "\n")
		return b.String()
	}
	line("path", tailFit(m.relPath(e.Path), w-10))
	line("project", TildePath(e.Project))
	if !e.IsIndex {
		line("type", e.Type)
		line("about", e.Description)
	}
	line("modified", FormatTime(e.ModTime)+" · "+HumanSize(e.Size))
	switch {
	case e.IsIndex:
		var un, br int
		for _, o := range m.mem.items {
			if o.ProjectDir == e.ProjectDir {
				if o.Broken {
					br++
				} else if !o.IsIndex && !o.Indexed {
					un++
				}
			}
		}
		line("warnings", p.yellow.Render(fmt.Sprintf("%d unindexed · %d broken rows", un, br)))
	case e.Indexed:
		line("index", p.green.Render(fmt.Sprintf("✓ indexed (line %d)", e.IndexLine)))
	default:
		line("index", p.yellow.Render("✗ not referenced by "+store.IndexFile))
	}
	line("from", strings.Join(e.Backlinks, ", "))
	for i, l := range e.Links {
		label := ""
		if i == 0 {
			label = "links"
		}
		if l.OK {
			line(label, p.green.Render("✓ "+l.Slug)+" → "+l.Target)
		} else {
			line(label, p.red.Render("✗ "+l.Slug+" (missing)"))
		}
	}
	b.WriteString(p.muted.Render(strings.Repeat("━", w)) + "\n")
	return b.String()
}

func (m Model) startMemoryDelete() (tea.Model, tea.Cmd) {
	if !m.mem.loaded || m.refuseWhileWriting() || m.refuseWhileRescanning() {
		return m, nil
	}
	if m.lockBusy() {
		return m, nil
	}
	var picked []store.Memory
	for _, e := range m.mem.items {
		if m.mem.list.selected[e.Key()] {
			picked = append(picked, e)
		}
	}
	m.delSelection = len(picked) > 0
	if !m.delSelection {
		if e := m.memCurrent(); e != nil {
			picked = append(picked, *e)
		}
	}
	shown := make(map[string]bool, len(m.mem.view))
	for _, i := range m.mem.view {
		shown[m.mem.items[i].Key()] = true
	}
	var deletable []store.Memory
	m.delHidden = 0
	for _, e := range picked {
		if !e.IsIndex {
			deletable = append(deletable, e)
			if !shown[e.Key()] {
				m.delHidden++
			}
		}
	}
	if len(deletable) == 0 {
		m.fail(store.IndexFile + " cannot be deleted")
		return m, nil
	}
	plan, err := store.PlanMemoryDelete(m.cfg.ClaudeDir, deletable)
	if err != nil {
		m.fail(store.ShortErr(err))
		return m, nil
	}
	m.mem.plan = plan
	m.mem.viewKeys, m.mem.viewPos = m.memViewKeys(), m.mem.list.cursor
	m.mode = modeConfirm
	return m, nil
}

// memViewKeys lists the keys of the rows the list shows, in order.
func (m Model) memViewKeys() []string {
	keys := make([]string, len(m.mem.view))
	for i, idx := range m.mem.view {
		keys[i] = m.mem.items[idx].Key()
	}
	return keys
}

// planKeys returns the keys of the entries a memory plan removes.
func (m Model) planKeys(plan store.MemoryPlan) map[string]bool {
	keys := map[string]bool{}
	for _, pp := range plan.Projects {
		for _, n := range pp.Names {
			keys[filepath.Join(m.cfg.ClaudeDir, "projects", pp.ProjectDir, "memory", n)] = true
			keys[fmt.Sprintf("%s|broken|%s", pp.ProjectDir, n)] = true
		}
	}
	return keys
}

func (m Model) memConfirmKey(key string) (tea.Model, tea.Cmd) {
	m.mode = modeNormal
	if key != "y" {
		m.info("delete cancelled")
		return m, nil
	}
	if !m.beginWrite(!m.cfg.DryRun) {
		return m, nil
	}
	plan, dry, dir, ctx := m.mem.plan, m.cfg.DryRun, m.cfg.ClaudeDir, m.jobCtx()
	return m, m.job.run(func() tea.Msg {
		if dry {
			return memDeleteDoneMsg{dry: true, count: plan.Count()}
		}
		r := store.ApplyMemoryPlanResult(ctx, dir, plan)
		return memDeleteDoneMsg{freed: r.Freed, count: plan.Count(), removed: r.Removed, gone: r.Gone, failed: r.Failed, err: strings.Join(r.Errs, "; ")}
	})
}

func (m Model) afterMemoryDelete(msg memDeleteDoneMsg) (tea.Model, tea.Cmd) {
	m.endWrite()
	if msg.dry {
		m.info(fmt.Sprintf("dry run: %d memory entries would be deleted, nothing removed", msg.count))
		return m, nil
	}
	gone := m.planKeys(m.mem.plan)
	m.mem.keepAfter = nearestKept(m.mem.viewKeys, m.mem.viewPos, gone)
	for k := range gone {
		delete(m.mem.list.selected, k)
	}
	cmd := m.loadMemories()
	if msg.err != "" {
		failed := max(msg.failed, 1)
		m.fail(fmt.Sprintf("deleted %d of %d memory entries, freed %s; %d failed: %s",
			msg.removed, msg.count, HumanSize(msg.freed), failed, msg.err))
	} else {
		m.ok(fmt.Sprintf("deleted %d %s, freed %s", msg.removed, plural(msg.removed, "memory entry", "memory entries"), HumanSize(msg.freed)))
	}
	m.message += goneNote(msg.gone)
	return m, cmd
}

func (m Model) memConfirmView(p palette) string {
	pl := m.mem.plan
	var b strings.Builder
	files := 0
	for _, pp := range pl.Projects {
		files += len(pp.Files)
	}
	b.WriteString(p.red.Bold(true).Render(deleteTitle(m, "memory", "memories", pl.Count(), fmt.Sprintf("%d %s, %s", files, plural(files, "file", "files"), HumanSize(pl.Total())))) + "\n")
	if m.cfg.DryRun {
		b.WriteString(p.yellow.Render("dry run: nothing will actually be removed") + "\n")
	}
	b.WriteString("\n")
	avail := m.height - 7
	emit := func(s string) {
		if avail > 0 {
			b.WriteString(ansi.Truncate(s, m.width, "…") + "\n")
		}
		avail--
	}
	for _, pp := range pl.Projects {
		emit(p.accent.Render(TildePath(pp.Project)))
		for _, t := range pp.Files {
			emit(targetLine(m, t.Size, t.Path))
		}
		for _, n := range pp.Names {
			if !hasTarget(pp.Files, n) {
				emit(p.muted.Render("    (index row only)  " + n))
			}
		}
		switch {
		case pp.IndexPath == "":
			emit(p.muted.Render("  no " + store.IndexFile + " in this project"))
		case len(pp.Removed) == 0:
			emit(p.muted.Render("  " + store.IndexFile + ": no matching line, unchanged"))
		default:
			emit(fmt.Sprintf("  %s: %d line(s) removed", store.IndexFile, len(pp.Removed)))
			for _, l := range pp.Removed {
				emit(p.red.Render(fmt.Sprintf("  %3d -%s", l.Line, l.Text)))
			}
		}
		for _, l := range pp.Kept {
			emit(p.yellow.Render(fmt.Sprintf("  %3d  kept (names several files): %s", l.Line, l.Text)))
		}
	}
	if avail < 0 {
		b.WriteString(p.muted.Render("… more lines not shown") + "\n")
	}
	return b.String()
}

func hasTarget(ts []store.Target, name string) bool {
	for _, t := range ts {
		if filepath.Base(t.Path) == name {
			return true
		}
	}
	return false
}

// memHeaderRow is the fixed header row of the Memories list, aligned with
// memLines.
func (m Model) memHeaderRow(p palette, w int) string {
	pw := min(max(w/6, 8), 16)
	nw := min(max(w/4, 12), 26)
	row := fmt.Sprintf("  %s %s %s %s %s %s", fit("PROJECT", pw, false), fit("NAME", nw, false),
		fit("TYPE", 9, false), fit("IDX", 3, false), fit("MODIFIED", 11, false), "DESCRIPTION")
	return p.muted.Bold(true).Render(fit(row, w, false))
}
