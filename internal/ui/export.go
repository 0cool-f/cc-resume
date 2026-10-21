package ui

import (
	"fmt"
	"strings"

	"cc-resume/internal/export"
	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// exportState is the export dialog.
type exportState struct {
	format  export.Format
	tools   bool
	subs    bool
	cursor  int
	targets []store.Session
	hidden  int  // targets the list does not show
	sel     bool // the targets are the selection, not the row under the cursor
}

const exportRows = 3

type exportDoneMsg struct {
	paths []string
	errs  []string
}

// exportDir is where exports are written.
func (m *Model) exportDir() string {
	switch {
	case m.cfg.ExportDir != "":
		return m.cfg.ExportDir
	case m.cfg.Cwd != "":
		return m.cfg.Cwd
	}
	return "."
}

// openExport shows the export dialog for the selection or the session under
// the cursor.
func (m Model) openExport() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() {
		return m, nil
	}
	var targets []store.Session
	for _, s := range m.all {
		if m.selected[s.Key()] {
			targets = append(targets, s)
		}
	}
	if len(targets) == 0 {
		s := m.current()
		if s == nil {
			return m, nil
		}
		targets = []store.Session{*s}
	}
	shown := make(map[string]bool, len(m.view))
	for _, i := range m.view {
		shown[m.all[i].Key()] = true
	}
	hidden := 0
	for _, s := range targets {
		if !shown[s.Key()] {
			hidden++
		}
	}
	m.exp = exportState{format: m.exp.format, tools: m.exp.tools, subs: m.exp.subs, targets: targets, hidden: hidden, sel: len(m.selected) > 0}
	if m.exp.format == "" {
		m.exp.format = export.Markdown
	}
	m.mode = modeExport
	return m, nil
}

func (m Model) exportKey(key string) (tea.Model, tea.Cmd) {
	e := &m.exp
	switch key {
	case "q":
		return m.quitNow()
	case "esc":
		m.mode = modeNormal
		m.info("export cancelled")
		return m, nil
	case "up", "k":
		e.cursor = max(e.cursor-1, 0)
	case "down", "j":
		e.cursor = min(e.cursor+1, exportRows-1)
	case "space", "left", "right", "h", "l":
		switch e.cursor {
		case 0:
			if e.format == export.Markdown {
				e.format = export.HTML
			} else {
				e.format = export.Markdown
			}
		case 1:
			e.tools = !e.tools
		case 2:
			e.subs = !e.subs
		}
	case "enter":
		m.mode = modeNormal
		if store.PathInside(m.cfg.ClaudeDir, m.exportDir()) {
			m.fail("export directory is inside the Claude directory")
			return m, nil
		}
		if !m.beginWrite(false) {
			return m, nil
		}
		opt := export.Options{Format: e.format, Tools: e.tools, Subagents: e.subs, Dir: m.exportDir(), Now: m.now}
		targets, ctx := e.targets, m.jobCtx()
		return m, m.job.run(func() tea.Msg {
			var done exportDoneMsg
			for _, s := range targets {
				if ctx.Err() != nil {
					done.errs = append(done.errs, "aborted before the remaining sessions")
					break
				}
				path, err := export.Write(s, opt)
				if err != nil {
					done.errs = append(done.errs, store.ShortErr(err))
					continue
				}
				done.paths = append(done.paths, path)
			}
			return done
		})
	}
	return m, nil
}

func (m Model) afterExport(msg exportDoneMsg) (tea.Model, tea.Cmd) {
	m.endWrite()
	switch {
	case len(msg.errs) > 0 && len(msg.paths) > 0:
		m.fail(fmt.Sprintf("exported %d of %d sessions to %s; %d failed: %s",
			len(msg.paths), len(msg.paths)+len(msg.errs), TildePath(m.exportDir()), len(msg.errs), strings.Join(msg.errs, "; ")))
	case len(msg.errs) > 0:
		m.fail("export failed: " + strings.Join(msg.errs, "; "))
	case len(msg.paths) == 1:
		m.ok("exported to " + TildePath(msg.paths[0]))
	default:
		m.ok(fmt.Sprintf("exported %d sessions to %s", len(msg.paths), TildePath(m.exportDir())))
	}
	return m, nil
}

func (m Model) exportDialog(p palette) string {
	e := m.exp
	var b strings.Builder
	what := "this session"
	if e.sel {
		n := len(e.targets)
		what = fmt.Sprintf("%d selected %s", n, plural(n, "session", "sessions"))
		if e.hidden > 0 {
			what += fmt.Sprintf(" (%d not shown in the list)", e.hidden)
		}
	}
	b.WriteString(p.accent.Bold(true).Render("Export "+what) + "\n")
	if !e.sel {
		b.WriteString(p.muted.Render(oneLineTitle(e.targets[0].Title)) + "\n")
	}
	b.WriteString(p.muted.Render("to "+TildePath(m.exportDir())+" · secrets are masked") + "\n\n")
	radio := func(on bool) string {
		if on {
			return "(•)"
		}
		return "( )"
	}
	box := func(on bool) string {
		if on {
			return "[x]"
		}
		return "[ ]"
	}
	rows := [exportRows]string{
		"format:  " + radio(e.format == export.Markdown) + " Markdown  " + radio(e.format == export.HTML) + " HTML",
		box(e.tools) + " include tool details",
		box(e.subs) + " include subagent transcripts",
	}
	for i, row := range rows {
		if i == e.cursor {
			b.WriteString(p.curBg.Render(fit("> "+row, max(m.width, 20), false)) + "\n")
		} else {
			b.WriteString("  " + row + "\n")
		}
	}
	return b.String()
}
