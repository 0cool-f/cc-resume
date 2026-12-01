package ui

import (
	"slices"
	"strings"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type helpEntry struct{ keys, what string }

// helpSections lists every key of the active tab for the help overlay.
func (m Model) helpSections() (string, []helpEntry) {
	common := []helpEntry{
		{"1-4", "switch tab"},
		{"tab / shift+tab", "switch focus between list and preview"},
		{"? / F1", "this help"},
		{"ctrl+r", "rescan: sessions, live marks, secrets, other tabs"},
		{"ctrl+z", "suspend to the shell, fg resumes (not on Windows, not during a write)"},
		{"q / ctrl+c", "quit"},
	}
	switch m.tab {
	case tabMemories:
		return "Memories", append([]helpEntry{
			{"↑↓/jk, pgup/pgdn, ctrl+u/d", "move"},
			{"g / Home, G / End", "first / last row (preview focused: top / bottom)"},
			{"space / a / u", "select / select all shown / clear the selection"},
			{"/", "search; ⏎ keeps it, esc reverts"},
			{"c", "copy the file path of this memory"},
			{"s", "cycle sort (project/name/size/date)"},
			{"drag / dbl / triple click", "select text in the preview and copy it (word / line on dbl / triple click)"},
			{"d", "delete the selection, or this memory when nothing is selected"},
			{"esc", "clear the text selection, then the search (the row selection stays)"},
		}, common...)
	case tabOrphans:
		return "Orphans", append([]helpEntry{
			{"↑↓/jk, pgup/pgdn, ctrl+u/d", "move"},
			{"g / Home, G / End", "first / last row (preview focused: top / bottom)"},
			{"space / a / u", "select / select group / clear the selection"},
			{"/", "search; ⏎ keeps it, esc reverts"},
			{"c", "copy the path of this orphan"},
			{"s", "cycle sort within each kind (size/name/date)"},
			{"drag / dbl / triple click", "select text in the preview and copy it (word / line on dbl / triple click)"},
			{"d", "delete the selection, or this orphan when nothing is selected"},
			{"esc", "clear the text selection, then the search (the row selection stays)"},
		}, common...)
	case tabStats:
		return "Stats", []helpEntry{
			{"↑↓/jk, pgup/pgdn, ctrl+u/d", "scroll the page (when taller than the pane)"},
			{"g / Home, G / End", "top / bottom of the page"},
			{"wheel", "scroll the page"},
			{"p / ⏎", "pick a project (type to filter) and open it in Sessions"},
			{"click project", "open the underlined project in Sessions"},
			{"s", "cycle project sort (size/cost/sessions)"},
			{"1-4", "switch tab"},
			{"? / F1", "this help"},
			{"ctrl+r", "rescan: sessions, live marks, secrets, other tabs"},
			{"ctrl+z", "suspend to the shell, fg resumes (not on Windows, not during a write)"},
			{"q / ctrl+c", "quit"},
		}
	}
	entries := []helpEntry{
		{"↑↓/jk, pgup/pgdn, ctrl+u/d", "move (scroll when the preview has focus)"},
		{"g / Home, G / End", "first / last row (preview focused: beginning, loading every exchange / end)"},
		{"click DATE/PROJECT/SIZE", "sort by the underlined header; click again to reverse"},
		{"click a help key", "press that key (single-key hints only)"},
		{"space / a / u", "select / select all shown / clear the selection"},
		{"⏎", "resume in this terminal and quit"},
		{"o", "resume in a new tmux window (needs $TMUX; not on Windows)"},
		{"d", "delete the selection, or this session when nothing is selected"},
		{"c", "copy the resume command (cd <cwd> && claude --resume <id>; PowerShell on Windows)"},
		{"drag / dbl / triple click", "select text in the preview and copy it (word / line on dbl / triple click)"},
		{"R", "rename the session"},
		{"e", "export the selection, or this session (Markdown or HTML)"},
		{"A", "pick a subagent transcript; esc returns"},
		{"L", "pick a linked session (continued/forked) and jump to it"},
		{"/", "search titles & metadata; tab in the prompt: full text (⏎ runs it)"},
		{"s", "cycle sort"},
		{"p", "scope: only the launch directory's project"},
		{"r", "Filter dialog: narrow the list by criteria (⏎ applies)"},
		{"t", "toggle tool details in the preview (title shows tools on)"},
		{"] / [", "next / previous user prompt in the preview (at the top, [ loads older exchanges)"},
		{"ctrl+n / ctrl+p", "next / previous match of the full-text search in the preview (opens at the first match)"},
	}
	if m.secretsEnabled() {
		entries = append(entries,
			helpEntry{"S", "scope: only sessions with secrets"},
			helpEntry{"n / N", "next / previous masked secret in the preview"},
			helpEntry{"x", "redact secrets in the selection, or this session (atomic: temp file, then rename)"})
	}
	entries = append(entries, helpEntry{"esc", "clear the text selection, then close the subagent view, then the whole scope (rows stay selected)"})
	return "Sessions", append(entries, common...)
}

// helpLines is every line of the help overlay.
func (m Model) helpLines(p palette) []string {
	name, entries := m.helpSections()
	lines := []string{p.accent.Bold(true).Render("Keys · " + name), ""}
	for _, e := range entries {
		lines = append(lines, m.helpRow(p.accent.Render(fit(e.keys, 26, false)), e.what)...)
	}
	if m.tab == tabSessions {
		lines = append(lines, "", p.accent.Bold(true).Render("Status marks (second list column)"), "")
		for _, l := range []struct {
			st   store.Status
			what string
		}{
			{store.StatusLive, "live: a claude process is running"},
			{store.StatusMaybeLive, "treated as live: pid file from another host or container, not checkable"},
			{store.StatusEmpty, "empty: no real user prompt, or only metadata records (stub)"},
			{store.StatusContinued, "continued: superseded by a later session (L to jump)"},
		} {
			g, st := p.statusMark(l.st)
			lines = append(lines, m.helpRow(st.Render(fit(g, 26, false)), l.what)...)
		}
	}
	return lines
}

// helpRowIndent is the width of the indent and the key column of a help row.
const helpRowIndent = 2 + 26 + 1

// helpRow is one help row, its description wrapped under the key column when
// the window is too narrow for it.
func (m Model) helpRow(keys, what string) []string {
	rows := strings.Split(ansi.Wrap(what, max(m.width-helpRowIndent, 10), ""), "\n")
	out := make([]string, len(rows))
	for i, r := range rows {
		lead := strings.Repeat(" ", helpRowIndent)
		if i == 0 {
			lead = "  " + keys + " "
		}
		out[i] = lead + r
	}
	return out
}

// helpOverlay renders the help overlay, scrolled by helpTop when it is taller
// than the screen.
func (m Model) helpOverlay(p palette) string {
	return m.scrollDialog(p, m.helpLines(p), m.helpTop)
}

// helpOverflows reports whether the overlay needs scrolling.
func (m Model) helpOverflows() bool {
	return len(m.helpLines(m.palette())) > m.dialogBudget()
}

// helpKey closes the overlay on esc, ?, q and F1, scrolls it with the
// navigation keys when it is taller than the screen and ignores other keys.
func (m Model) helpKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "?", "q", "f1":
		m.mode = modeNormal
		return m, nil
	}
	n := len(m.helpLines(m.palette()))
	if n <= m.dialogBudget() {
		return m, nil
	}
	rows := m.dialogRows(n)
	top := m.helpTop
	switch key {
	case "up", "k":
		top--
	case "down", "j":
		top++
	case "pgup", "ctrl+u":
		top -= rows
	case "pgdown", "ctrl+d":
		top += rows
	case "home", "g":
		top = 0
	case "end", "G":
		top = n
	default:
		return m, nil
	}
	m.helpTop = m.clampDialogTop(top, n)
	return m, nil
}

// maxHelpCells is the width the help line of a tab or preview may take.
const maxHelpCells = 120

// helpLine is the last row: the essential keys of the current state.
func (m Model) helpLine(p palette) string {
	var h string
	switch m.mode {
	case modeConfirm:
		h = "y delete permanently · n/esc cancel"
	case modeRedact:
		h = "↑↓ move · space toggle rule · y redact · n/esc cancel"
	case modeRules:
		h = "space toggle · digits edit · ⏎ apply · esc cancel"
	case modePicker:
		h = "↑↓ move · ⏎ select · esc cancel"
		if m.picker.filterable {
			h = "type to filter · ↑↓ move · ⏎ open · esc cancel"
		}
	case modeRename:
		h = "⏎ save the title · empty title or esc cancels"
	case modeExport:
		h = "↑↓ move · space/←→ change · ⏎ export · esc cancel"
	case modeSearch:
		h = m.searchHelp()
	case modeHelp:
		h = "esc/?/F1/q close"
		if m.helpOverflows() {
			h = "↑↓ pgup/pgdn g/G scroll · esc/?/F1/q close"
		}
	default:
		h = m.tabHelp()
	}
	return p.muted.Render(ansi.Truncate(h, m.width, "…"))
}

// searchHelp is the help line of the search prompt.
func (m Model) searchHelp() string {
	switch {
	case m.tab != tabSessions:
		return "⏎ keep · esc revert"
	case m.textDepth:
		return "⏎ search the transcripts · esc revert · tab titles & metadata"
	}
	return "⏎ keep · esc revert · tab full text"
}

// scopeActive reports whether any search criterion narrows the active list.
func (m Model) scopeActive() bool {
	switch m.tab {
	case tabMemories:
		return m.mem.list.query != ""
	case tabOrphans:
		return m.orph.list.query != ""
	}
	return len(m.scopeNames()) > 0 || m.searching
}

// selectionCount is the number of rows selected in the active tab.
func (m Model) selectionCount() int {
	switch m.tab {
	case tabMemories:
		return len(m.mem.list.selected)
	case tabOrphans:
		return len(m.orph.list.selected)
	}
	return len(m.selected)
}

// tabHelp is the one-line help of the active tab in normal mode; the keys that
// act on the current scope or selection appear only while there is one.
func (m Model) tabHelp() string {
	if m.previewFocus && m.tab != tabStats {
		return m.previewHelp()
	}
	switch m.tab {
	case tabMemories, tabOrphans:
		sel := "a all"
		if m.tab == tabOrphans {
			sel = "a select group"
		}
		parts := []string{"↑↓/jk move", "space select", sel}
		if m.selectionCount() > 0 {
			parts = append(parts, "u unselect")
		}
		parts = append(parts, "c copy path", "s sort", "d delete", "/ search")
		if m.scopeActive() {
			parts = append(parts, "esc show all")
		}
		return fitHelp(append(parts, "tab focus", "1-4 tabs", "? help", "q quit"), m.helpWidth(),
			"tab focus", "1-4 tabs", "s sort", "c copy path", "/ search", "↑↓/jk move", sel)
	case tabStats:
		return "↑↓/jk scroll · p/⏎ pick a project (or click) · s sort · 1-4 tabs · ? help · q quit"
	}
	if m.sub != nil {
		parts := []string{"↑↓ scroll", "[/] prompt", "esc back to the session", "A other agent"}
		if m.secretsEnabled() {
			parts = append(parts, "n/N finding")
		}
		return fitHelp(append(parts, "t tools", "tab pane", "? help", "q quit"), m.helpWidth(),
			"tab pane", "t tools", "A other agent", "[/] prompt")
	}
	parts := []string{"⏎ resume", "o tmux", "c copy cmd", "space select", "d delete", "/ search", "r filter", "e export", "R rename"}
	if m.secretsEnabled() {
		parts = append(parts, "S secrets")
		if s := m.current(); s != nil && s.Secrets > 0 {
			parts = append(parts, "x redact")
		}
	}
	if m.scopeActive() {
		parts = append(parts, "esc show all")
	}
	if m.selectionCount() > 0 {
		parts = append(parts, "u unselect")
	}
	parts = append(parts, "? help", "q quit")
	// Keys are dropped in this order until the line fits the screen; "? help"
	// and "q quit" always stay, because they lead to everything else.
	return fitHelp(parts, m.helpWidth(), "R rename", "e export", "c copy cmd", "o tmux", "r filter", "S secrets", "/ search", "space select")
}

// fitHelp joins parts with " · ", dropping the parts named in drop, in order,
// while the line is wider than width.
func fitHelp(parts []string, width int, drop ...string) string {
	for _, d := range drop {
		if ansi.StringWidth(strings.Join(parts, " · ")) <= width {
			break
		}
		parts = slices.DeleteFunc(parts, func(p string) bool { return p == d })
	}
	return strings.Join(parts, " · ")
}

// helpWidth is the width the help line may use: the screen, at most
// maxHelpCells.
func (m Model) helpWidth() int {
	if m.width <= 0 {
		return maxHelpCells
	}
	return min(m.width, maxHelpCells)
}

// previewHelp is the help line while the preview has the focus; the list keys
// still work there.
func (m Model) previewHelp() string {
	switch {
	case m.tab != tabSessions:
		return "↑↓/jk scroll · g/Home top · G/End bottom · drag copy · c path · space select · d delete · tab list · ? help · q quit"
	case m.sub != nil:
		return fitHelp([]string{"↑↓ scroll", "[/] prompt", "g/Home top", "G/End bottom", "drag copy", "esc back", "A agent", "t tools", "tab list", "? help", "q quit"},
			m.helpWidth(), "drag copy", "g/Home top", "G/End bottom")
	}
	parts := []string{"↑↓ scroll", "[/] prompt", "g/Home top", "G/End bottom", "drag copy", "c cmd"}
	if m.secretsEnabled() {
		parts = append(parts, "n/N finding")
	}
	if m.hit.query != "" {
		parts = append(parts, "^n/^p match")
	}
	return fitHelp(append(parts, "t tools", "tab list", "? help", "q quit"), m.helpWidth(),
		"drag copy", "g/Home top", "G/End bottom", "c cmd", "t tools", "[/] prompt")
}
