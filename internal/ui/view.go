package ui

import (
	"fmt"
	"image/color"
	"strings"

	"cc-resume/internal/datefmt"
	"cc-resume/internal/store"
	"cc-resume/internal/textsafe"
	"cc-resume/internal/transcript"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

type palette struct {
	accent, muted, text, green, red, yellow, blue, curBg lipgloss.Style
}

func newPalette(dark bool) palette { return buildPalette(dark, false) }

// buildPalette returns the styles of a theme. Without color the roles keep
// only text attributes (bold accent and red, faint muted, a reversed cursor
// row), so the selection stays visible.
func buildPalette(dark, noColor bool) palette {
	if noColor {
		st := lipgloss.NewStyle()
		return palette{
			accent: st.Bold(true), muted: st.Faint(true), text: st,
			green: st, red: st.Bold(true), yellow: st, blue: st,
			curBg: st.Bold(true).Reverse(true),
		}
	}
	fg := func(t transcript.Token) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(t.Color(dark))
	}
	return palette{
		accent: fg(transcript.TokAccent),
		muted:  fg(transcript.TokMuted),
		text:   lipgloss.NewStyle(),
		green:  fg(transcript.TokGreen),
		red:    fg(transcript.TokRed),
		yellow: fg(transcript.TokYellow),
		blue:   fg(transcript.TokBlue),
		curBg:  lipgloss.NewStyle().Bold(true).Background(transcript.TokCurBg.Color(dark)),
	}
}

// palette returns the styles of the configured theme.
func (m Model) palette() palette { return buildPalette(m.cfg.Dark, m.cfg.NoColor) }

// profile is the color profile used for syntax highlighting.
func (m Model) profile() colorprofile.Profile {
	if m.cfg.NoColor {
		return colorprofile.ASCII
	}
	return m.cfg.Profile
}

// stripColor removes every color SGR from s and keeps the text attributes
// (bold, faint, underline, reverse), which is what the Ascii color profile
// does; it also covers the glamour and chroma output.
func stripColor(s string) string {
	var b strings.Builder
	w := colorprofile.Writer{Forward: &b, Profile: colorprofile.ASCII}
	_, _ = w.WriteString(s)
	return b.String()
}

// themeColors returns the background and default text colors painted for a
// forced theme; they replace the terminal defaults, so every unstyled cell
// and every SGR reset falls back to them.
func themeColors(dark bool) (bg, fg color.Color) {
	if dark {
		return lipgloss.Color("#1e1e1e"), lipgloss.Color("#d4d4d4")
	}
	return lipgloss.Color("#fafafa"), lipgloss.Color("#1c1c1c")
}

func (m Model) mutedText(s string) string { return m.palette().muted.Render(s) }

// View implements tea.Model.
func (m Model) View() tea.View {
	var v tea.View
	v.AltScreen = true
	if !m.cfg.NoMouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	if m.cfg.Paint && !m.cfg.NoColor {
		bg, fg := themeColors(m.cfg.Dark)
		v.BackgroundColor, v.ForegroundColor = bg, fg
	}
	if m.width == 0 {
		v.SetContent("")
		return v
	}
	if m.tooSmall() {
		v.SetContent(m.tooSmallView())
		return v
	}
	p := m.palette()
	body, ok := m.dialogBody(p)
	if !ok {
		body = m.bodyView(p)
	}
	out := textsafe.KeepSGR(m.tabBar(p) + "\n" + m.statusLine(p) + "\n" + body + "\n" + m.helpLine(p))
	if m.cfg.NoColor {
		out = stripColor(out)
	}
	v.SetContent(out)
	return v
}

func (m Model) listTitle() string { return fmt.Sprintf(" Sessions · sort: %s ", m.sort) }

func (m *Model) previewTitle() string {
	s := m.current()
	if s == nil {
		return " Preview "
	}
	t := " " + m.breadcrumb(s)
	if m.tools {
		t += " · tools on"
	}
	return t + " "
}

func oneLineTitle(s string) string {
	s = textsafe.OneLine(s)
	if s == "" {
		return "(untitled)"
	}
	return s
}

func shortSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%dB", n)
	case n < 10<<10:
		return fmt.Sprintf("%.1fK", float64(n)/(1<<10))
	case n < 1<<20:
		return fmt.Sprintf("%dK", n>>10)
	case n < 10<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n < 1<<30:
		return fmt.Sprintf("%dM", n>>20)
	}
	return fmt.Sprintf("%.1fG", float64(n)/(1<<30))
}

// glyphSlot is a status glyph followed by one explicit space; terminals that
// draw an ambiguous-width glyph two cells wide then cannot overlap the next
// column.
func glyphSlot(g string) string { return g + " " }

// Fixed cell widths of the Sessions list.
const (
	sessPrefixW = 4  // selection and live slots
	sessSecW    = 5  // secret slot, when the scan is enabled
	sessDateW   = 11 // datefmt.Short
	sessMsgsW   = 4
	sessSizeW   = 5
	sessSizeGap = 2  // cells between MSGS and the size, room for the sort glyph slot
	sessMinProj = 13 // the project column is dropped below this title width
)

// sessCols holds the cell widths of the Sessions rows and header for a pane
// width; proj is 0 when the project column is dropped.
type sessCols struct{ sec, proj, title int }

func (m *Model) sessCols(w int) sessCols {
	c := sessCols{}
	if m.secretsEnabled() {
		c.sec = sessSecW
	}
	rest := w - sessPrefixW - c.sec - sessDateW - 1 - 1 - sessMsgsW - sessSizeGap - sessSizeW
	c.proj = min(max(w/5, 10), 22)
	c.title = rest - 1 - c.proj
	if c.title < sessMinProj {
		c.proj = 0
		c.title = rest
	}
	c.title = max(c.title, 8)
	return c
}

// sortArrow is the glyph of the sort direction of a column: the default
// directions are newest first, largest first and A to Z.
func (m Model) sortArrow(mode sortMode) string {
	down := mode != sortProject
	if m.sortRev {
		down = !down
	}
	if down {
		return "▼"
	}
	return "▲"
}

// sessHeader is the fixed header row of the Sessions list; the sortable
// columns are underlined and the active one carries the direction glyph in a
// glyphSlot.
func (m Model) sessHeader(p palette, w int) string {
	c := m.sessCols(w)
	base := p.muted.Bold(true)
	label := func(text string, mode sortMode) string {
		st := base.Underline(true)
		if m.sort == mode {
			st = p.accent.Bold(true).Underline(true)
		}
		return st.Render(text)
	}
	// column is a sortable label with the glyph after it, padded to width.
	column := func(text string, mode sortMode, width int) string {
		if m.sort != mode {
			return label(text, mode) + base.Render(strings.Repeat(" ", max(width-len(text), 0)))
		}
		used := len(text) + 2
		return label(text, mode) + " " + p.accent.Bold(true).Render(m.sortArrow(mode)) +
			base.Render(strings.Repeat(" ", max(width-used, 0)))
	}
	sizeSlot := glyphSlot(" ")
	if m.sort == sortSize {
		sizeSlot = p.accent.Bold(true).Render(glyphSlot(m.sortArrow(sortSize)))
	}
	h := base.Render(strings.Repeat(" ", sessPrefixW+c.sec)) + column("DATE", sortDate, sessDateW) + base.Render(" ")
	if c.proj > 0 {
		h += column("PROJECT", sortProject, c.proj) + base.Render(" ")
	}
	h += base.Render(fit("TITLE", c.title, false)+fmt.Sprintf(" %*s ", sessMsgsW, "MSGS")) + sizeSlot + label("SIZE", sortSize)
	return fit(h, w, false)
}

// sessHeaderSort maps a click at pane column x on the header row to the sort
// order of the column under it.
func (m *Model) sessHeaderSort(x, w int) (sortMode, bool) {
	c := m.sessCols(w)
	date := sessPrefixW + c.sec
	proj := date + sessDateW + 1
	switch {
	case x >= date && x < date+sessDateW:
		return sortDate, true
	case c.proj > 0 && x >= proj && x < proj+c.proj:
		return sortProject, true
	case x >= w-sessSizeW-1:
		return sortSize, true
	}
	return 0, false
}

func (m Model) listLines(p palette, w, h int) []string {
	if len(m.view) == 0 {
		return []string{p.muted.Render(m.emptyText("sessions", len(m.scopeNames()) > 0 || m.searching))}
	}
	lines := make([]string, 0, h)
	c := m.sessCols(w)
	for i := m.top; i < len(m.view) && i < m.top+h; i++ {
		s := m.all[m.view[i]]
		mark := " "
		if m.selected[s.Key()] {
			mark = "✓"
		}
		live, liveStyle := p.statusMark(s.Status())
		rest := fit(datefmt.Short(s.LastActive, m.now()), sessDateW, false) + " "
		if c.proj > 0 {
			rest += fit(TildePath(s.Cwd), c.proj, true) + " "
		}
		rest += fmt.Sprintf("%s %4d  %5s", fit(oneLineTitle(s.Title), c.title, false), min(s.Messages, 9999), shortSize(s.Bytes))
		secCol := ""
		if c.sec > 0 {
			secCol = secretMark(s.Secrets)
		}
		var row string
		if i == m.cursor {
			row = p.curBg.Render(fit(glyphSlot(mark)+glyphSlot(live)+secCol+rest, w, false))
		} else {
			row = p.green.Render(glyphSlot(mark)) + liveStyle.Render(glyphSlot(live)) + p.red.Render(secCol) + rest
			row = fit(row, w, false)
		}
		lines = append(lines, row)
	}
	return lines
}

// statusMark returns the list glyph and the style of a session status: green
// ● live, yellow ◐ possibly live (cannot be checked), grey ○ empty or stub,
// blue ● continued.
func (p palette) statusMark(st store.Status) (string, lipgloss.Style) {
	switch st {
	case store.StatusLive:
		return "●", p.green
	case store.StatusMaybeLive:
		return "◐", p.yellow
	case store.StatusEmpty, store.StatusStub:
		return "○", p.muted
	case store.StatusContinued:
		return "●", p.blue
	}
	return " ", p.text
}

// continuedTarget returns the first existing session s continues in.
func (m *Model) continuedTarget(s *store.Session) string {
	for _, id := range s.ContinuedIn {
		if id != s.ID && m.sessionByID(id) != nil {
			return id
		}
	}
	return ""
}

// statusHint is the short status bar text of a non-live marker, or "" for a
// session without one.
func (m *Model) statusHint(p palette, s *store.Session) string {
	g, st := p.statusMark(s.Status())
	switch s.Status() {
	case store.StatusMaybeLive:
		return st.Render(g + " treated as live: " + s.LiveFile + " is from another host, not checkable")
	case store.StatusStub:
		return st.Render(g + " stub: metadata only")
	case store.StatusEmpty:
		return st.Render(g + " empty session")
	case store.StatusContinued:
		return st.Render(g + " continued in " + shortID(m.continuedTarget(s)))
	}
	return ""
}

func shortID(id string) string { return id[:min(len(id), 8)] }

// liveRefusal is the message for an action refused because s is live; for a
// session that is only treated as live it names the pid file to check.
func liveRefusal(s store.Session, action string) string {
	if s.LiveFile != "" {
		return fmt.Sprintf("%s refused: treated as live because %s is from another host or container and cannot be checked; remove it if no claude uses this session", action, s.LiveFile)
	}
	return "session is live in another claude process; " + action + " refused"
}

// stubBody is the preview text of a session with no conversation records.
func (m *Model) stubBody(s *store.Session, w int) string {
	what := "only metadata records"
	if len(s.MetaTypes) > 0 {
		what += " (" + strings.Join(s.MetaTypes, ", ") + ")"
	}
	text := "This session has no conversation: " + what + "."
	var parts []string
	for _, sp := range store.SizeBreakdown(m.cfg.ClaudeDir, *s, m.all) {
		parts = append(parts, fmt.Sprintf("%s %s", sp.Label, HumanSize(sp.Bytes)))
	}
	if len(parts) > 0 {
		text += " Size comes from: " + strings.Join(parts, ", ") + "."
	}
	return "\n" + m.mutedText(ansi.Wrap(text, w, ""))
}

// box draws content inside a border of exactly w by h cells, heavy when focus
// is set and rounded otherwise; sc adds the scroll indicators to the border
// lines.
func box(content []string, w, h int, title string, focus bool, sc scrollInfo, p palette) string {
	bs, bd := p.muted, roundBorder
	if focus {
		bs, bd = p.accent, heavyBorder
	}
	iw, ih := max(w-2, 1), max(h-2, 1)
	out := make([]string, 0, h)
	out = append(out, topBorder(iw, title, sc, bs, bd))
	for i := range ih {
		line := ""
		if i < len(content) {
			line = content[i]
		}
		out = append(out, bs.Render(bd.v)+fit(line, iw, false)+bs.Render(bd.v))
	}
	out = append(out, bottomBorder(iw, sc, bs, bd))
	return strings.Join(out, "\n")
}

// targetLine is one path of a delete dialog: its size and its path relative to
// the Claude directory, shortened from the left so that the distinguishing
// end (the id, the file name) always shows.
func targetLine(m Model, size int64, path string) string {
	head := fmt.Sprintf("    %8s  ", HumanSize(size))
	return head + tailFit(m.relPath(path), m.width-ansi.StringWidth(head))
}

// confirmDialog renders the delete confirmation of the active tab.
func (m Model) confirmDialog(p palette) string {
	switch m.tab {
	case tabMemories:
		return m.memConfirmView(p)
	case tabOrphans:
		return m.orphConfirmView(p)
	}
	return m.confirmView(p)
}

func (m Model) confirmView(p palette) string {
	var b strings.Builder
	var total int64
	for _, pl := range m.plans {
		total += pl.Total()
	}
	b.WriteString(p.red.Bold(true).Render(deleteTitle(m, "session", "sessions", len(m.plans), HumanSize(total))) + "\n")
	if m.cfg.DryRun {
		b.WriteString(p.yellow.Render("dry run: nothing will actually be removed") + "\n")
	}
	b.WriteString("\n")
	for _, s := range m.skipped {
		b.WriteString(p.yellow.Render(fmt.Sprintf("skipped (%s): %s  %s", m.skipReason(s), s.ID, oneLineTitle(s.Title))) + "\n")
	}
	extra := 0
	if m.delFuture > 0 {
		b.WriteString(p.yellow.Render(fmt.Sprintf("%d %s a timestamp in the future (clock skew): not treated as recent", m.delFuture, plural(m.delFuture, "file has", "files have"))) + "\n")
		extra++
	}
	if len(m.delRecent) > 0 {
		b.WriteString(p.yellow.Render(RecentWarning(len(m.delRecent))) + "\n")
		extra++
	}
	avail := m.height - 6 - len(m.skipped) - extra
	for _, pl := range m.plans {
		if avail <= 0 {
			b.WriteString(p.muted.Render("… more sessions not shown") + "\n")
			break
		}
		line := fmt.Sprintf("%s  %s", pl.Session.ID, oneLineTitle(pl.Session.Title))
		b.WriteString(p.accent.Render(line))
		if age, ok := m.delRecent[pl.Session.Key()]; ok {
			b.WriteString(p.yellow.Render(" · modified " + Age(age) + " ago"))
		}
		b.WriteString("\n")
		avail--
		for _, t := range pl.Targets {
			if avail <= 0 {
				break
			}
			b.WriteString(targetLine(m, t.Size, t.Path) + "\n")
			avail--
		}
		if pl.SharedKept && avail > 0 {
			note := sharedKeptNote
			switch {
			case pl.Unreadable > 0:
				note = fmt.Sprintf(unreadableKeptNote, pl.Unreadable, plural(pl.Unreadable, "project directory", "project directories"))
			case !pl.OtherCopy:
				note = inUseKeptNote
			}
			b.WriteString(p.muted.Render(note) + "\n")
			avail--
		}
	}
	return b.String()
}

// sharedKeptNote is shown under a session whose shared data stays because a
// copy of the same session id exists in another project directory.
const sharedKeptNote = "    shared data kept: another copy of this session exists"

// unreadableKeptNote is shown instead of it when a project directory could not
// be listed, so another copy cannot be ruled out.
const unreadableKeptNote = "    shared data kept: %d %s could not be read"

// inUseKeptNote is shown when the tasks or teams entry of the session is
// referenced by another session or may be used by a running claude process.
const inUseKeptNote = "    shared data kept: tasks or teams in use by another session"
