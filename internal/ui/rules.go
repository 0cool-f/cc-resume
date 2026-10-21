package ui

import (
	"fmt"
	"strconv"
	"strings"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// maxRuleNumber caps the number typed into a rule criterion.
const maxRuleNumber = 999999

// rulesState is the Filter dialog of the Sessions tab; its criteria and numbers
// survive between openings unless a filter is applied, which the dialog then shows.
type rulesState struct {
	rule   store.Rule
	cursor int
	fresh  bool // the next digit replaces the number under the cursor
}

// ruleRows is the number of criteria rows in the dialog.
const ruleRows = 7

const (
	ruleEmpty = iota
	ruleOlder
	ruleFewer
	ruleProject
	ruleLarger
	ruleContinued
	ruleSecrets
)

func defaultRule() store.Rule {
	return store.Rule{OlderDays: 30, FewerMsgs: 3, LargerMiB: 100}
}

// inProject reports whether s belongs to the project key or working directory
// dir, including directories below it.
func inProject(s store.Session, dir string) bool {
	if s.Cwd == "" {
		return s.ProjectDir == dir
	}
	_, ok := dirRest(s.Cwd, dir)
	return ok
}

// inProjectScope reports whether s passes the project chip: the exact
// project (the grouping key of Stats) when the chip comes from Stats, else the
// launch directory and everything below it.
func (m *Model) inProjectScope(s store.Session) bool {
	if m.projFilter != "" {
		return store.ProjectKey(s) == m.projFilter
	}
	return inProject(s, m.cfg.Cwd)
}

// projectChip is the project chip: a trailing "/…" marks the subtree of the
// launch directory, no suffix the exact project opened from Stats.
func (m *Model) projectChip() string {
	if m.projFilter != "" {
		return "project " + TildePath(m.projFilter)
	}
	cwd := TildePath(m.cfg.Cwd)
	return "project " + strings.TrimRight(cwd, `\/`) + pathSep(cwd) + "…"
}

// projectCwd is the directory the project filter applies to.
func (m *Model) projectCwd() string {
	if m.projFilter != "" {
		return m.projFilter
	}
	return m.cfg.Cwd
}

// openRules shows the Filter dialog: the applied criteria when there are any,
// else the last edited ones with the project of the row under the cursor.
func (m Model) openRules() Model {
	if m.applied.Enabled() {
		m.rules.rule = m.applied
	} else {
		if m.rules.rule == (store.Rule{}) {
			m.rules.rule = defaultRule()
		}
		m.rules.rule.Project = ""
		if s := m.current(); s != nil {
			m.rules.rule.Project = store.ProjectKey(*s)
		} else {
			m.rules.rule.InProject = false
		}
	}
	m.rules.cursor, m.rules.fresh = 0, true
	m.mode = modeRules
	return m
}

// number returns the numeric field of a criterion row, or nil for rows
// without one.
func (r *rulesState) number(row int) *int {
	switch row {
	case ruleOlder:
		return &r.rule.OlderDays
	case ruleFewer:
		return &r.rule.FewerMsgs
	case ruleLarger:
		return &r.rule.LargerMiB
	}
	return nil
}

func (r *rulesState) toggle(row int) {
	switch row {
	case ruleEmpty:
		r.rule.Empty = !r.rule.Empty
	case ruleOlder:
		r.rule.Older = !r.rule.Older
	case ruleFewer:
		r.rule.Fewer = !r.rule.Fewer
	case ruleProject:
		r.rule.InProject = !r.rule.InProject
	case ruleLarger:
		r.rule.Larger = !r.rule.Larger
	case ruleContinued:
		r.rule.Continued = !r.rule.Continued
	case ruleSecrets:
		r.rule.HasSecrets = !r.rule.HasSecrets
	}
}

// enable switches on the criterion of a numeric row once its number is edited.
func (r *rulesState) enable(row int) {
	switch row {
	case ruleOlder:
		r.rule.Older = true
	case ruleFewer:
		r.rule.Fewer = true
	case ruleLarger:
		r.rule.Larger = true
	}
}

func (m Model) rulesKey(key string) (tea.Model, tea.Cmd) {
	r := &m.rules
	switch key {
	case "q":
		return m.quitNow()
	case "esc":
		m.mode = modeNormal
		return m, nil
	case "enter":
		return m.applyRule()
	case "up", "k":
		r.cursor = max(r.cursor-1, 0)
		r.fresh = true
	case "down", "j":
		r.cursor = min(r.cursor+1, ruleRows-1)
		r.fresh = true
	case "space":
		r.toggle(r.cursor)
	case "backspace":
		if n := r.number(r.cursor); n != nil {
			*n /= 10
			r.fresh = false
			r.enable(r.cursor)
		}
	default:
		if n := r.number(r.cursor); n != nil && len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
			if r.fresh {
				*n = 0
			}
			r.fresh = false
			*n = min(*n*10+int(key[0]-'0'), maxRuleNumber)
			r.enable(r.cursor)
		}
	}
	return m, nil
}

// applyRule makes the dialog criteria the Filter of the list: the list shows
// only the matches and the cursor goes to the first one. Without a match the
// dialog stays open.
func (m Model) applyRule() (tea.Model, tea.Cmd) {
	r := m.rules.rule
	if !r.Enabled() {
		m.info("enable at least one criterion")
		return m, nil
	}
	res := store.ApplyRule(m.all, r, m.now())
	if len(res.IDs) == 0 {
		m.info("no session matches: change the criteria or esc to close")
		return m, nil
	}
	m.applied = r
	m.mode = modeNormal
	m.recompute()
	m.cursor, m.top = 0, 0
	m.exchanges = initialExchanges
	m.info(fmt.Sprintf("filter: %d sessions, %s", len(res.IDs), HumanSize(res.Bytes)))
	return m.preview(false)
}

func (m Model) rulesDialog(p palette) string {
	r := m.rules
	lines := []string{
		p.accent.Bold(true).Render("Filter sessions"),
		p.muted.Render("criteria combine: a session must satisfy every enabled one · ⏎ applies them to the list"),
		"",
	}
	box := func(on bool) string {
		if on {
			return "[x]"
		}
		return "[ ]"
	}
	num := func(n int) string { return strconv.Itoa(n) }
	proj := "(no session under the cursor)"
	if r.rule.Project != "" {
		proj = TildePath(r.rule.Project)
	}
	rows := [ruleRows]string{
		box(r.rule.Empty) + " empty: no real user prompt (metadata-only stubs included)",
		box(r.rule.Older) + " older than " + num(r.rule.OlderDays) + " days (last activity)",
		box(r.rule.Fewer) + " fewer than " + num(r.rule.FewerMsgs) + " messages",
		box(r.rule.InProject) + " project: " + proj,
		box(r.rule.Larger) + " larger than " + num(r.rule.LargerMiB) + " MiB",
		box(r.rule.Continued) + " continued elsewhere: a later session continues it",
		box(r.rule.HasSecrets) + " has secrets (needs the secret scan)",
	}
	focus := len(lines) + r.cursor
	for i, row := range rows {
		if i == r.cursor {
			lines = append(lines, p.curBg.Render(fit("> "+row, max(m.width, 20), false)))
		} else {
			lines = append(lines, "  "+row)
		}
	}
	lines = append(lines, "")
	res := store.ApplyRule(m.all, r.rule, m.now())
	switch {
	case !r.rule.Enabled():
		lines = append(lines, p.muted.Render("no criterion enabled: nothing matches"))
	default:
		line := fmt.Sprintf("matches %d sessions, %.1f MiB", len(res.IDs), float64(res.Bytes)/(1<<20))
		if res.Live > 0 {
			line += fmt.Sprintf(" (%d live excluded)", res.Live)
		}
		lines = append(lines, p.green.Bold(true).Render(line))
	}
	return m.scrollDialog(p, lines, m.centerDialogTop(len(lines), focus))
}
