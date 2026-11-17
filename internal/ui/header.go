package ui

import (
	"fmt"
	"strings"

	"cc-resume/internal/store"

	"github.com/charmbracelet/x/ansi"
)

const (
	// headerFullPane is the pane height from which the pinned header shows more
	// than its first line.
	headerFullPane = 12
	// headerMinPane is the pane height below which the preview has no header.
	headerMinPane = 8
	headerSep     = " · "
)

// anchor is a preview position kept across a re-render of the same content: the
// ordinal of the user prompt at or above the top row (-1 above the first one)
// and the rows between that prompt and the top row.
type anchor struct {
	key         string
	prompt, off int
}

// promptPos locates the user prompts of the content shown: key identifies the
// content, base the lines above the transcript text and prompts the lines of
// the prompts inside it.
type promptPos struct {
	key     string
	base    int
	prompts []int
}

// anchor captures the position of the preview, or nil while it shows no
// rendered transcript.
func (m *Model) anchor() *anchor {
	s := m.current()
	if m.tab != tabSessions || s == nil || m.loading || m.pos.key != m.itemKey(s) {
		return nil
	}
	y := m.vp.YOffset()
	a := anchor{key: m.pos.key, prompt: -1, off: y}
	for i, l := range m.pos.prompts {
		if l+m.pos.base <= y {
			a.prompt, a.off = i, y-(l+m.pos.base)
		}
	}
	return &a
}

// layoutPreview rebuilds the pinned header of the preview and sizes the
// viewport to the rows below it.
func (m *Model) layoutPreview() {
	_, _, pw, ph := m.layout()
	m.vp.SetWidth(max(pw-2, 1))
	m.hdr = nil
	if s := m.current(); m.tab == tabSessions && s != nil && ph >= headerMinPane {
		m.hdr = m.pinnedHeader(s, m.vp.Width(), ph)
	}
	m.vp.SetHeight(max(ph-2-len(m.hdr), 1))
}

// pinnedHeader is the compact header drawn above the scrolling preview: up to
// three summary lines, all but the first dropped in a short pane, then the
// separator.
func (m *Model) pinnedHeader(s *store.Session, w, ph int) []string {
	p := newPalette(m.cfg.Dark)
	var lines []string
	switch {
	case m.sub != nil:
		lines = m.agentHeaderLines(p, s, w)
	case s.Stub:
		lines = []string{m.sessionLine(p, s, w)}
	default:
		lines = []string{m.sessionLine(p, s, w), m.metaLine(p, s, w), m.countsLine(p, s, w)}
	}
	var out []string
	for _, l := range lines {
		if l != "" && (len(out) == 0 || ph >= headerFullPane) {
			out = append(out, l)
		}
	}
	return append(out, p.muted.Render(strings.Repeat("━", max(w, 1))))
}

// sessionLine is the first header line: working directory, git branch and the
// full session id. The directory gives up its beginning first, then the branch
// its end; the id is cut only when it does not fit on its own.
func (m *Model) sessionLine(p palette, s *store.Session, w int) string {
	tail := headerSep + s.ID
	if s.GitBranch != "" {
		tail = headerSep + s.GitBranch + tail
	}
	if cwd := TildePath(s.Cwd); cwd != "" && w-ansi.StringWidth(tail) >= 2 {
		cwd = tailFit(cwd, w-ansi.StringWidth(tail))
		return ansi.Truncate(p.accent.Render(cwd)+p.text.Render(tail), w, "…")
	}
	line := strings.TrimPrefix(tail, headerSep)
	if budget := w - ansi.StringWidth(headerSep+s.ID); s.GitBranch != "" && ansi.StringWidth(line) > w {
		if budget >= 2 {
			line = ansi.Truncate(s.GitBranch, budget, "…") + headerSep + s.ID
		} else {
			line = s.ID
		}
	}
	return ansi.Truncate(p.text.Render(line), w, "…")
}

// metaLine is the second header line: cost, compactions and pull request; it is
// empty when the session has none of them.
func (m *Model) metaLine(p palette, s *store.Session, w int) string {
	var parts []string
	if s.CostUSD > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f API est.", s.CostUSD))
	}
	if s.Compactions > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", s.Compactions, plural(s.Compactions, "compaction", "compactions")))
	}
	if s.PR != "" {
		parts = append(parts, "PR "+s.PR)
	}
	if len(parts) == 0 {
		return ""
	}
	return ansi.Truncate(p.text.Render(strings.Join(parts, headerSep)), w, "…")
}

// countsLine is the third header line: subagents, chain links and secret
// findings. When it does not fit, the rule list goes first, then the key hints.
func (m *Model) countsLine(p palette, s *store.Session, w int) string {
	agents := len(m.subagents(s))
	links := len(store.ChainLinks(m.all, *s))
	rep, scanned := m.sec.reports[s.Key()]
	build := func(level int) string {
		hint := func(k string) string {
			if level >= 2 {
				return ""
			}
			return " (" + k + ")"
		}
		var parts []string
		if agents > 0 {
			parts = append(parts, p.text.Render(fmt.Sprintf("%d %s%s", agents, plural(agents, "agent", "agents"), hint("A"))))
		}
		if links > 0 {
			parts = append(parts, p.text.Render(fmt.Sprintf("%d %s%s", links, plural(links, "link", "links"), hint("L"))))
		}
		switch {
		case !m.secretsEnabled():
		case !scanned && m.sec.running:
			parts = append(parts, p.text.Render("secrets: scanning…"))
		case scanned && len(rep.Findings) > 0:
			text := fmt.Sprintf("⚠ %d %s", len(rep.Findings), plural(len(rep.Findings), "secret", "secrets"))
			if level == 0 {
				var rules []string
				for _, rc := range rep.RuleCounts() {
					rules = append(rules, fmt.Sprintf("%s×%d", rc.Rule, rc.Count))
				}
				text += ": " + strings.Join(rules, ", ")
			}
			parts = append(parts, p.red.Render(text)+p.text.Render(hint("n/N")))
		}
		return strings.Join(parts, p.muted.Render(headerSep))
	}
	for level := range 3 {
		if line := build(level); ansi.StringWidth(line) <= w || level == 2 {
			return ansi.Truncate(line, w, "…")
		}
	}
	return ""
}

// agentHeaderLines are the header lines of an open subagent transcript: its
// type, task, id and size, then its secret findings; the pane title already
// names the session and the agent. A long task is shortened to the width left.
func (m *Model) agentHeaderLines(p palette, s *store.Session, w int) []string {
	a := m.sub.agent
	var parts []string
	if a.Type != "" {
		parts = append(parts, a.Type)
	}
	tail := []string{"agent " + shortID(a.ID), HumanSize(a.Size)}
	rest := append(append([]string{}, parts...), tail...)
	task := oneLine(a.Description)
	if avail := w - ansi.StringWidth(strings.Join(rest, headerSep)) - ansi.StringWidth(headerSep); task != "" && avail >= 4 {
		parts = append(parts, ansi.Truncate(task, avail, "…"))
	}
	line := strings.Join(append(parts, tail...), headerSep)
	lines := []string{ansi.Truncate(p.text.Render(line), w, "…")}
	if l := m.agentSecretsLine(p, s, w); l != "" {
		lines = append(lines, l)
	}
	return lines
}

// agentFindings are the findings of the open subagent file.
func (m *Model) agentFindings(s *store.Session) []store.SecretFinding {
	rep, ok := m.sec.reports[s.Key()]
	if !ok || m.sub == nil {
		return nil
	}
	file := "subagents/agent-" + m.sub.agent.ID + ".jsonl"
	var mine []store.SecretFinding
	for _, f := range rep.Findings {
		for _, wh := range f.Where {
			if wh.File == file {
				mine = append(mine, f)
				break
			}
		}
	}
	return mine
}

// agentSecretsLine is the secrets summary of the subagent header, empty when
// the agent has no findings or secrets are disabled.
func (m *Model) agentSecretsLine(p palette, s *store.Session, w int) string {
	if !m.secretsEnabled() {
		return ""
	}
	if _, ok := m.sec.reports[s.Key()]; !ok {
		if m.sec.running {
			return ansi.Truncate(p.text.Render("secrets: scanning…"), w, "…")
		}
		return ""
	}
	n := len(m.agentFindings(s))
	if n == 0 {
		return ""
	}
	text := p.red.Render(fmt.Sprintf("⚠ %d %s in this agent", n, plural(n, "secret", "secrets")))
	return ansi.Truncate(text+p.text.Render(" (n/N)"), w, "…")
}

// findingsBlock is the detailed findings list at the top of the preview body,
// ending in a blank line; it is empty when the shown session or agent has no
// findings or secrets are disabled.
func (m *Model) findingsBlock(s *store.Session) string {
	if !m.secretsEnabled() {
		return ""
	}
	rep, ok := m.sec.reports[s.Key()]
	if !ok {
		return ""
	}
	p := newPalette(m.cfg.Dark)
	w := max(m.vp.Width(), 1)
	tooLarge := ""
	if rep.TooLarge > 0 && m.sub == nil {
		tooLarge = ansi.Truncate(p.yellow.Render(fmt.Sprintf("%d %s too large to scan, skipped", rep.TooLarge, plural(rep.TooLarge, "line", "lines"))), w, "…") + "\n"
	}
	if rep.Unscanned > 0 && m.sub == nil {
		tooLarge += ansi.Truncate(p.yellow.Render(fmt.Sprintf("%d %s could not be scanned", rep.Unscanned, plural(rep.Unscanned, "file", "files"))), w, "…") + "\n"
	}
	if len(rep.Findings) == 0 {
		if tooLarge == "" {
			return ""
		}
		return tooLarge + "\n"
	}
	findings, scope := rep.Findings, "this session"
	occurrences := rep.Total
	if m.sub != nil {
		findings, scope, occurrences = m.agentFindings(s), "this agent", 0
	}
	if len(findings) == 0 {
		return ""
	}
	jump := 0
	for _, f := range findings {
		if m.sec.masked[f.Masked] {
			jump++
		}
	}
	known := m.sec.masked != nil
	head := fmt.Sprintf("⚠ Secrets in %s: %d", scope, len(findings))
	if occurrences != 0 && occurrences != len(findings) {
		head += fmt.Sprintf(" · %d occurrences", occurrences)
	}
	var b strings.Builder
	b.WriteString(ansi.Truncate(p.red.Bold(true).Render(head), w, "…") + "\n")
	if known {
		note := fmt.Sprintf("n/N jump: %d · listed only: %d", jump, len(findings)-jump)
		if m.sub == nil {
			note += " (thinking, tool results, subagents)"
		}
		b.WriteString(ansi.Truncate(p.muted.Render(note), w, "…") + "\n")
	} else {
		b.WriteString(ansi.Truncate(p.muted.Render("n/N jump to findings in the transcript text"), w, "…") + "\n")
	}
	for i, f := range findings {
		if i == maxListedFindings {
			b.WriteString(p.muted.Render(fmt.Sprintf("  … %d more", len(findings)-i)) + "\n")
			break
		}
		var where []string
		for _, wh := range f.Where {
			where = append(where, store.WhereLabel(wh.File))
		}
		line := fmt.Sprintf("  %s  %s  ×%d  %s", f.Rule, p.red.Render(f.Masked), f.Count, p.muted.Render(strings.Join(dedupe(where), ", ")))
		if known && !m.sec.masked[f.Masked] {
			line += p.muted.Render(" (listed only)")
		}
		b.WriteString(ansi.Truncate(line, w, "…") + "\n")
	}
	b.WriteString(tooLarge)
	return b.String() + "\n"
}
