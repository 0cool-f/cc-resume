package ui

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"cc-resume/internal/datefmt"
	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// orphView is the state of the Orphans tab.
type orphView struct {
	loaded, loading bool
	items           []store.Orphan
	recent          int    // recently modified candidates that were left out
	noSessions      bool   // projects/ holds no transcript, so every entry is an orphan
	scanErr         string // why the scan produced no list, empty when it succeeded
	view            []int
	list            listState
	picked          []store.Orphan
	// viewKeys and viewPos are the paths of the rows and the cursor when the
	// delete dialog opened.
	viewKeys []string
	viewPos  int
}

type orphLoadedMsg struct {
	items  []store.Orphan
	recent int // candidates left out because they changed in the last 10 minutes
	err    string
	// noSessions is store.OrphanScan.NoSessions.
	noSessions bool
}

type orphDeleteDoneMsg struct {
	gone    int // removed entries that were already gone
	removed []string
	freed   int64
	err     string
	planned int
	dry     bool
}

// noSessionsNote is the extra line of the orphan delete dialog when projects/
// holds no transcript at all.
const noSessionsNote = "no sessions exist; every entry is shown as orphan"

// tempNote is the warning shown next to a temporary file of an interrupted
// redaction.
const tempNote = "may contain cleartext secrets"

// previewFiles caps the file listing shown in an orphan preview.
const previewFiles = 40

func (m *Model) loadOrphans() tea.Cmd {
	m.orph.loading = true
	dir := m.cfg.ClaudeDir
	return func() tea.Msg {
		r, err := store.ScanOrphansInfo(dir)
		msg := orphLoadedMsg{items: r.Orphans, recent: r.Recent, noSessions: r.NoSessions}
		if err != nil {
			msg.err = store.ShortErr(err)
		}
		return msg
	}
}

func (m Model) orphCurrent() *store.Orphan {
	if c := m.orph.list.cursor; c >= 0 && c < len(m.orph.view) && m.orph.view[c] < len(m.orph.items) {
		return &m.orph.items[m.orph.view[c]]
	}
	return nil
}

func (m *Model) orphRecompute() {
	keep := ""
	if o := m.orphCurrent(); o != nil {
		keep = o.Key()
	}
	m.orphRecomputeKeep(keep)
}

// orphRecomputeKeep rebuilds the filtered view and puts the cursor on the entry
// with key keep when it is still listed.
func (m *Model) orphRecomputeKeep(keep string) {
	tokens := strings.Fields(strings.ToLower(m.orph.list.query))
	m.orph.view = m.orph.view[:0]
	for i, o := range m.orph.items {
		hay := strings.ToLower(o.Kind.String() + "\n" + o.Name + "\n" + o.Path + "\n" + o.LeadSessionID)
		ok := true
		for _, t := range tokens {
			ok = ok && strings.Contains(hay, t)
		}
		if ok {
			m.orph.view = append(m.orph.view, i)
		}
	}
	if m.orph.list.sort != sortScan {
		sort.SliceStable(m.orph.view, func(a, b int) bool {
			return orphBefore(m.orph.list.sort, m.orph.items[m.orph.view[a]], m.orph.items[m.orph.view[b]])
		})
	}
	m.orph.list.cursor = 0
	for i, idx := range m.orph.view {
		if m.orph.items[idx].Key() == keep {
			m.orph.list.cursor = i
			break
		}
	}
	m.orph.list.top = 0
	m.orph.list.clamp(len(m.orph.view), m.listRows())
}

// orphBefore orders two orphans by kind first, then under mode (size by
// default); every order ends with the path.
func orphBefore(mode listSort, x, y store.Orphan) bool {
	if x.Kind != y.Kind {
		return x.Kind < y.Kind
	}
	switch mode {
	case sortName:
		if a, b := strings.ToLower(x.Name), strings.ToLower(y.Name); a != b {
			return a < b
		}
	case sortOtherDate:
		if !x.ModTime.Equal(y.ModTime) {
			return x.ModTime.After(y.ModTime)
		}
	default:
		if x.Size != y.Size {
			return x.Size > y.Size
		}
	}
	return x.Path < y.Path
}

// orphGroups returns the entry count and total size per kind over items.
func orphGroups(items []store.Orphan) (count [store.OrphanTemp + 1]int, size [store.OrphanTemp + 1]int64) {
	for _, o := range items {
		count[o.Kind]++
		size[o.Kind] += o.Size
	}
	return
}

// orphParts is the row count and the selection text of the Orphans tab.
func (m Model) orphParts(p palette) (counts, selection string) {
	var shownBytes, selBytes int64
	shown := make(map[string]bool, len(m.orph.view))
	for _, i := range m.orph.view {
		shownBytes += m.orph.items[i].Size
		shown[m.orph.items[i].Key()] = true
	}
	var sel, hidden int
	for _, o := range m.orph.items {
		if m.orph.list.selected[o.Key()] {
			sel++
			selBytes += o.Size
			if !shown[o.Key()] {
				hidden++
			}
		}
	}
	return countsText(len(m.orph.view), len(m.orph.items), shownBytes), selectionText(p, sel, selBytes, hidden)
}

// orphBar is the context bar of the Orphans tab.
func (m Model) orphBar(p palette) []barSeg {
	if !m.orph.loaded {
		return nil
	}
	count, size := orphGroups(m.orph.items)
	var parts []string
	for k := store.OrphanTasks; k <= store.OrphanTemp; k++ {
		if count[k] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d (%s)", k, count[k], shortSize(size[k])))
		}
	}
	if m.orph.recent > 0 {
		parts = append(parts, fmt.Sprintf("%d recent, skipped", m.orph.recent))
	}
	counts, selection := m.orphParts(p)
	return []barSeg{{chipsText(p, queryChips(m.orph.list.query)), prioCore}, {counts, prioCore},
		{selection, prioSelection}, {strings.Join(parts, " · "), prioHint}}
}

func (m Model) orphLines(p palette, w, h int) []string {
	ls := m.orph.list
	if !m.orph.loaded {
		return []string{p.muted.Render(" Scanning…")}
	}
	if m.orph.scanErr != "" {
		return []string{p.yellow.Render(" " + m.orph.scanErr)}
	}
	if len(m.orph.view) == 0 {
		return []string{p.muted.Render(m.emptyText("orphans", ls.query != ""))}
	}
	nameW := max(w-40, 8)
	lines := make([]string, 0, h)
	for i := ls.top; i < len(m.orph.view) && i < ls.top+h; i++ {
		o := m.orph.items[m.orph.view[i]]
		mark := " "
		if ls.selected[o.Key()] {
			mark = "✓"
		}
		row := fmt.Sprintf("%s %s %s %5d %6s %s", mark, fit(o.Kind.String(), 12, false),
			fit(o.Name, nameW, false), min(o.Files, 99999), shortSize(o.Size), fit(datefmt.Short(o.ModTime, m.now()), 11, false))
		if i == ls.cursor {
			row = p.curBg.Render(fit(row, w, false))
		} else {
			row = fit(row, w, false)
			if o.Kind == store.OrphanTemp {
				row = strings.Replace(row, "temp", p.red.Render("temp"), 1)
			}
		}
		lines = append(lines, row)
	}
	return lines
}

var orphDescriptions = [...]string{
	"task list of a session that no longer exists",
	"team of a session that no longer exists",
	"file edit history without a transcript",
	"session environment without a transcript",
	"session data directory without a transcript",
	"temporary file of an interrupted redaction",
}

func (m Model) showOrphan() (tea.Model, tea.Cmd) {
	o := m.orphCurrent()
	switch {
	case !m.orph.loaded:
		m.setContent(mutedText(m.cfg.Dark, "Scanning orphans…"))
	case m.orph.scanErr != "":
		m.setContent(mutedText(m.cfg.Dark, m.orph.scanErr))
	case o == nil:
		m.setContent(mutedText(m.cfg.Dark, "(nothing selected)"))
	default:
		m.setContent(m.orphPreview(o))
	}
	m.vp.GotoTop()
	return m, nil
}

func (m Model) orphPreview(o *store.Orphan) string {
	p := newPalette(m.cfg.Dark)
	w := max(m.vp.Width(), 20)
	var b strings.Builder
	line := func(label, val string) {
		if val != "" {
			b.WriteString(ansi.Truncate(p.muted.Render(fmt.Sprintf("%-10s", label))+val, w, "…") + "\n")
		}
	}
	b.WriteString(ansi.Truncate(p.accent.Bold(true).Render(o.Kind.String()+"/"+o.Name), w, "…") + "\n")
	line("what", orphDescriptions[o.Kind])
	if o.Kind == store.OrphanTemp {
		b.WriteString(p.red.Render(tempNote) + "\n")
	}
	line("path", tailFit(m.relPath(o.Path), w-10))
	line("size", fmt.Sprintf("%s · %d files", HumanSize(o.Size), o.Files))
	line("modified", FormatTime(o.ModTime))
	if o.Kind == store.OrphanTeams {
		lead := o.LeadSessionID
		if lead == "" {
			lead = "(none in config.json)"
		}
		line("lead", lead)
	}
	count, size := orphGroups(m.orph.items)
	line("group", fmt.Sprintf("%d %s entries, %s", count[o.Kind], o.Kind, HumanSize(size[o.Kind])))
	b.WriteString(p.muted.Render(strings.Repeat("━", w)) + "\n")
	n := 0
	_ = filepath.WalkDir(o.Path, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if n++; n > previewFiles {
			b.WriteString(p.muted.Render(fmt.Sprintf("… and %d more files", max(o.Files-previewFiles, 1))) + "\n")
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(o.Path, path)
		sz := int64(0)
		if info, err := d.Info(); err == nil {
			sz = info.Size()
		}
		b.WriteString(ansi.Truncate(fmt.Sprintf("%8s  %s", HumanSize(sz), rel), w, "…") + "\n")
		return nil
	})
	return b.String()
}

func (m Model) startOrphanDelete() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() || m.refuseWhileRescanning() {
		return m, nil
	}
	if m.lockBusy() {
		return m, nil
	}
	var picked []store.Orphan
	for _, o := range m.orph.items {
		if m.orph.list.selected[o.Key()] {
			picked = append(picked, o)
		}
	}
	m.delSelection = len(picked) > 0
	if !m.delSelection {
		if o := m.orphCurrent(); o != nil {
			picked = append(picked, *o)
		}
	}
	if len(picked) == 0 {
		return m, nil
	}
	for _, o := range picked {
		if err := store.CheckOrphanSafe(m.cfg.ClaudeDir, o); err != nil {
			m.fail(store.ShortErr(err))
			return m, nil
		}
	}
	shown := make(map[string]bool, len(m.orph.view))
	keys := make([]string, len(m.orph.view))
	for i, idx := range m.orph.view {
		shown[m.orph.items[idx].Key()] = true
		keys[i] = m.orph.items[idx].Path
	}
	m.delHidden = 0
	for _, o := range picked {
		if !shown[o.Key()] {
			m.delHidden++
		}
	}
	m.orph.picked = picked
	m.orph.viewKeys, m.orph.viewPos = keys, m.orph.list.cursor
	m.mode = modeConfirm
	return m, nil
}

func (m Model) orphConfirmKey(key string) (tea.Model, tea.Cmd) {
	m.mode = modeNormal
	if key != "y" {
		m.info("delete cancelled")
		return m, nil
	}
	if !m.beginWrite(!m.cfg.DryRun) {
		return m, nil
	}
	picked, dry, dir, ctx := m.orph.picked, m.cfg.DryRun, m.cfg.ClaudeDir, m.jobCtx()
	return m, m.job.run(func() tea.Msg {
		if dry {
			return orphDeleteDoneMsg{dry: true, planned: len(picked)}
		}
		r := store.DeleteOrphansResult(ctx, dir, picked)
		done := orphDeleteDoneMsg{removed: r.Removed, freed: r.Freed, gone: r.Gone, planned: len(picked)}
		if r.Err != nil {
			done.err = r.Err.Error()
		}
		return done
	})
}

func (m Model) afterOrphanDelete(msg orphDeleteDoneMsg) (tea.Model, tea.Cmd) {
	m.endWrite()
	if msg.dry {
		m.info(fmt.Sprintf("dry run: %d orphan(s) would be deleted, nothing removed", msg.planned))
		return m, nil
	}
	gone := map[string]bool{}
	for _, r := range msg.removed {
		gone[r] = true
	}
	if len(gone) > 0 {
		next := nearestKept(m.orph.viewKeys, m.orph.viewPos, gone)
		kept := m.orph.items[:0:0]
		for _, o := range m.orph.items {
			if !gone[o.Path] {
				kept = append(kept, o)
			}
			delete(m.orph.list.selected, o.Key())
		}
		m.orph.items = kept
		m.orphRecomputeKeep(next)
	}
	deleted := len(gone) - msg.gone
	if msg.err != "" {
		m.fail(fmt.Sprintf("deleted %d of %d orphans, freed %s; %d failed: %s",
			deleted, msg.planned, HumanSize(msg.freed), msg.planned-len(gone), msg.err))
	} else {
		m.ok(fmt.Sprintf("deleted %d %s, freed %s", deleted, plural(deleted, "orphan", "orphans"), HumanSize(msg.freed)))
	}
	m.message += goneNote(msg.gone)
	return m.preview(false)
}

func (m Model) orphConfirmView(p palette) string {
	var b strings.Builder
	var total int64
	for _, o := range m.orph.picked {
		total += o.Size
	}
	b.WriteString(p.red.Bold(true).Render(deleteTitle(m, "orphan", "orphans", len(m.orph.picked), HumanSize(total))) + "\n")
	if m.cfg.DryRun {
		b.WriteString(p.yellow.Render("dry run: nothing will actually be removed") + "\n")
	}
	avail := m.height - 6
	if m.orph.noSessions {
		b.WriteString(p.yellow.Bold(true).Render(noSessionsNote) + "\n")
		avail--
	}
	b.WriteString("\n")
	count, size := orphGroups(m.orph.picked)
	for k := store.OrphanTasks; k <= store.OrphanTemp; k++ {
		if count[k] == 0 {
			continue
		}
		if avail <= 0 {
			b.WriteString(p.muted.Render("… more entries not shown") + "\n")
			break
		}
		head := p.accent.Render(fmt.Sprintf("%s  %d entries, %s", k, count[k], HumanSize(size[k])))
		if k == store.OrphanTemp {
			head += "  " + p.red.Render(tempNote)
		}
		b.WriteString(head + "\n")
		avail--
		for _, o := range m.orph.picked {
			if o.Kind != k || avail <= 0 {
				continue
			}
			b.WriteString(targetLine(m, o.Size, o.Path) + "\n")
			avail--
		}
	}
	return b.String()
}

// orphHeaderRow is the fixed header row of the Orphans list, aligned with
// orphLines.
func (m Model) orphHeaderRow(p palette, w int) string {
	row := fmt.Sprintf("  %s %s %5s %6s %s", fit("KIND", 12, false), fit("NAME", max(w-40, 8), false),
		"FILES", "SIZE", fit("MODIFIED", 11, false))
	return p.muted.Bold(true).Render(fit(row, w, false))
}
