package ui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"cc-resume/internal/store"
	"cc-resume/internal/transcript"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// redactWarning is the line of the redaction dialog that no state hides.
const redactWarning = "Redaction does not revoke credentials: they were already sent to the API. Rotate them."

// redactState is the open redaction dialog: the sessions it rewrites, the
// sessions it skips, and the rule checkboxes.
type redactState struct {
	batch     []store.Session // every picked session, live ones included: the owners of hard-linked files
	targets   []store.Session // sessions with findings, not live
	skipped   []store.Session // live sessions, left alone
	clean     int             // picked sessions without findings
	picked    int             // picked sessions that are not live
	selection bool            // the target is the selection, not the cursor row
	hidden    int             // selected sessions the list does not show
	rules     []string        // rules with findings in the targets, detector order
	on        map[string]bool
	cur       int    // cursor row among rules
	hint      string // sessions left out of the selection that share files with it
	gen       int    // the dialog's number; a hint for another dialog is dropped
}

// redactHintMsg carries the hint of the redaction dialog numbered gen,
// computed off the update loop because it plans the whole batch.
type redactHintMsg struct {
	gen  int
	hint string
}

// redactMsg is one message of the background redaction: the files processed so
// far, or the outcome once final is set.
type redactMsg struct {
	done, total int
	final       *redactDoneMsg
}

// redactDoneMsg carries the outcome of an applied redaction and the sessions
// re-read afterwards.
type redactDoneMsg struct {
	results  []store.RedactResult
	hint     string // see redactState.hint
	dry      bool
	sessions map[string]store.Session
	reports  map[string]store.SecretReport
}

// redactTitle is the first line of the dialog; it names the target like the
// delete dialog does.
func redactTitle(r redactState) string {
	what := "this session"
	if r.selection {
		what = fmt.Sprintf("%d selected %s", r.picked, plural(r.picked, "session", "sessions"))
		if r.hidden > 0 {
			what += fmt.Sprintf(" (%d not shown in the list)", r.hidden)
		}
	}
	return "Redact secrets in " + what + " · files are replaced by redacted copies"
}

// startRedact opens the redaction dialog for the selection, or for the row
// under the cursor when nothing is selected.
func (m Model) startRedact() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() {
		return m, nil
	}
	if m.refuseWhileRescanning() {
		return m, nil
	}
	if !m.secretsEnabled() {
		m.info("redaction needs the secret scan (--no-secrets is set)")
		return m, nil
	}
	if m.lockBusy() {
		return m, nil
	}
	var picked []store.Session
	for _, s := range m.all {
		if m.selected[s.Key()] {
			picked = append(picked, s)
		}
	}
	r := redactState{selection: len(picked) > 0, on: store.DefaultRedactRules()}
	if !r.selection {
		if s := m.current(); s != nil {
			picked = append(picked, *s)
		}
	}
	shown := make(map[string]bool, len(m.view))
	for _, i := range m.view {
		shown[m.all[i].Key()] = true
	}
	for _, s := range picked {
		if m.unavailable(s) {
			r.skipped = append(r.skipped, s)
			continue
		}
		rep, ok := m.sec.reports[s.Key()]
		if !ok && m.sec.running {
			m.info("secret scan still running; try again when it is done")
			return m, nil
		}
		r.picked++
		r.batch = append(r.batch, s)
		if !shown[s.Key()] {
			r.hidden++
		}
		if knownFindings(rep) == 0 {
			r.clean++
			continue
		}
		r.targets = append(r.targets, s)
	}
	if r.picked == 0 {
		m.fail("nothing to redact: live or recently modified sessions cannot be rewritten")
		return m, nil
	}
	if len(r.targets) == 0 {
		m.info("no secrets found in the selected sessions")
		return m, nil
	}
	has := map[string]bool{}
	for _, s := range r.targets {
		for _, rc := range m.sec.reports[s.Key()].RuleCounts() {
			has[rc.Rule] = true
		}
	}
	for _, name := range store.RedactRules() {
		if has[name] {
			r.rules = append(r.rules, name)
		}
	}
	m.planGen++
	r.gen = m.planGen
	m.redact = r
	m.mode = modeRedact
	gen, dir, batch, all := r.gen, m.cfg.ClaudeDir, r.batch, slices.Clone(m.all)
	return m, func() tea.Msg {
		return redactHintMsg{gen: gen, hint: store.PlanRedact(dir, batch, all).Hint()}
	}
}

// afterRedactHint fills the hint into the dialog it was computed for; the
// redaction itself plans again when it starts, so the hint only informs.
func (m Model) afterRedactHint(msg redactHintMsg) (tea.Model, tea.Cmd) {
	if m.mode == modeRedact && m.redact.gen == msg.gen {
		m.redact.hint = msg.hint
	}
	return m, nil
}

// ruleTotals counts, for one rule, its distinct findings and the targets
// that have any.
func (m Model) ruleTotals(rule string) (findings, sessions int) {
	for _, s := range m.redact.targets {
		for _, rc := range m.sec.reports[s.Key()].RuleCounts() {
			if rc.Rule == rule {
				findings += rc.Count
				sessions++
			}
		}
	}
	return
}

// redactFileCounts lists the files of a target that hold values of the
// enabled rules, with how many.
func (m Model) redactFileCounts(s store.Session) (labels []string, counts []int) {
	for _, f := range m.sec.reports[s.Key()].Files {
		n := 0
		for rule, c := range f.Rules {
			if m.redact.on[rule] {
				n += c
			}
		}
		if n > 0 {
			labels = append(labels, store.WhereLabel(f.File))
			counts = append(counts, n)
		}
	}
	return
}

// redactKey handles the redaction dialog: up and down move over the rules,
// space toggles one, y applies, n and esc cancel and every other key is
// ignored.
func (m Model) redactKey(key string) (tea.Model, tea.Cmd) {
	r := &m.redact
	switch key {
	case "up", "k":
		r.cur = max(r.cur-1, 0)
	case "down", "j":
		r.cur = max(min(r.cur+1, len(r.rules)-1), 0)
	case "space":
		if r.cur < 0 || r.cur >= len(r.rules) {
			return m, nil
		}
		// The map is shared with the previous model value, so copy it.
		on := make(map[string]bool, len(r.on))
		maps.Copy(on, r.on)
		on[r.rules[r.cur]] = !on[r.rules[r.cur]]
		r.on = on
	case "n", "esc":
		m.mode = modeNormal
		m.info("redaction cancelled")
	case "y":
		return m.applyRedact()
	}
	return m, nil
}

// applyRedact starts the redaction of the targets with the enabled rules.
func (m Model) applyRedact() (tea.Model, tea.Cmd) {
	var enabled []string
	for _, name := range m.redact.rules {
		if m.redact.on[name] {
			enabled = append(enabled, name)
		}
	}
	if len(enabled) == 0 {
		m.info("no rule enabled: space toggles a rule")
		return m, nil
	}
	m.mode = modeNormal
	if !m.beginWrite(!m.cfg.DryRun) {
		return m, nil
	}
	batch, targets, all := m.redact.batch, m.redact.targets, slices.Clone(m.all)
	opt := store.RedactOptions{
		Rules: map[string]bool{}, DryRun: m.cfg.DryRun,
		IndexCache: m.cfg.CacheFile, SecretsCache: m.cfg.SecretsCache,
	}
	for _, name := range enabled {
		opt.Rules[name] = true
	}
	m.redRun = redactRun{ch: make(chan redactMsg, 64), running: true}
	job, dir, ch, ctx := m.job, m.cfg.ClaudeDir, m.redRun.ch, m.jobCtx()
	go func() {
		defer job.finish()
		runRedact(ctx, dir, batch, targets, all, opt, ch)
	}()
	return m, waitRedact(m.redRun.ch)
}

// redactProgressEvery bounds how often the redaction goroutine reports
// progress.
const redactProgressEvery = 50 * time.Millisecond

// runRedact redacts the targets one session at a time, reporting the files
// processed so far on ch (a full channel drops the report) and the outcome as
// the last message. Re-reading a rewritten session happens here too, off the
// UI goroutine.
func runRedact(ctx context.Context, dir string, batch, targets, all []store.Session, opt store.RedactOptions, ch chan<- redactMsg) {
	plan := store.PlanRedact(dir, batch, all)
	total := plan.FileCount()
	done, last := 0, time.Time{}
	report := func(force bool) {
		if !force && time.Since(last) < redactProgressEvery {
			return
		}
		select {
		case ch <- redactMsg{done: done, total: total}:
			last = time.Now()
		default:
		}
	}
	opt.Progress = func() {
		done++
		report(false)
	}
	report(true)
	out := redactDoneMsg{dry: opt.DryRun, hint: plan.Hint(), sessions: map[string]store.Session{}, reports: map[string]store.SecretReport{}}
	out.results = plan.Run(ctx, opt)
	changed := false
	for _, res := range out.results {
		changed = changed || len(res.Changed) > 0
	}
	for _, s := range targets {
		if opt.DryRun || !changed {
			break
		}
		// A file shared with another target is reported for one session only,
		// so every target is re-read after any change.
		ns, err := store.Refresh(dir, s, all)
		if err != nil {
			continue
		}
		out.sessions[s.Key()] = ns
		store.ScanSecrets(context.WithoutCancel(ctx), []store.Session{ns}, store.SecretOptions{CacheFile: opt.SecretsCache, Merge: true, Workers: 1},
			func(e store.SecretEvent) { out.reports[s.Key()] = e.Report })
	}
	ch <- redactMsg{final: &out}
}

// waitRedact delivers the next progress report or the outcome.
func waitRedact(ch <-chan redactMsg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// redactStep records a progress report and waits for the next message, or
// folds the outcome into the list.
func (m Model) redactStep(msg redactMsg) (tea.Model, tea.Cmd) {
	if msg.final != nil {
		m.redRun = redactRun{}
		return m.afterRedact(*msg.final)
	}
	m.redRun.done, m.redRun.total = msg.done, msg.total
	return m, waitRedact(m.redRun.ch)
}

// afterRedact folds the re-read sessions and their new scan results into the
// list and reports the outcome.
func (m Model) afterRedact(msg redactDoneMsg) (tea.Model, tea.Cmd) {
	m.endWrite()
	values, files, sessions, checked := 0, 0, 0, 0
	failedFiles, failedSessions := 0, 0
	skipped := map[string]int{}
	outside := 0
	var first string
	var warnings []string
	for _, r := range msg.results {
		for _, w := range r.Warnings {
			if !contains(warnings, w) {
				warnings = append(warnings, w)
			}
		}
		for reason, n := range r.Skipped {
			skipped[reason] += n
		}
		outside += r.OutsideLinks
		checked += r.Checked
		if len(r.Changed) > 0 {
			values += r.Values()
			files += len(r.Changed)
			sessions++
		}
		nf := len(r.Failed)
		if r.Err != "" {
			nf++
		}
		if nf > 0 {
			failedFiles += nf
			failedSessions++
			if first == "" {
				first = failureText(r)
			}
		}
	}
	for id, ns := range msg.sessions {
		if s := m.sessionByKey(id); s != nil {
			ns.Secrets = len(msg.reports[id].Findings)
			*s = ns
		}
		m.sec.reports[id] = msg.reports[id]
	}
	if len(msg.sessions) > 0 {
		m.rendered = newLRU[transcript.Result](24)
		m.itemCache = newLRU[[]transcript.Item](4)
		m.subsCache = newLRU[[]store.Subagent](16)
		m.recompute()
	}
	summary := fmt.Sprintf("redacted %d %s in %d %s (%d %s; %d %s checked)", values, plural(values, "value", "values"),
		files, plural(files, "file", "files"), sessions, plural(sessions, "session", "sessions"), checked, plural(checked, "file", "files"))
	if note := store.SkipText(skipped, outside); note != "" {
		summary += "; skipped: " + note
	}
	if msg.hint != "" {
		summary += "; " + msg.hint
	}
	if len(warnings) > 0 {
		summary += "; warning: " + strings.Join(warnings, "; ")
	}
	if msg.dry {
		summary = "dry run: would have " + summary + ", nothing changed"
	}
	switch {
	case failedFiles > 0:
		m.fail(fmt.Sprintf("%s; %d %s failed in %d %s: %s", summary, failedFiles, plural(failedFiles, "file", "files"),
			failedSessions, plural(failedSessions, "session", "sessions"), first))
	case msg.dry:
		m.info(summary)
	default:
		m.ok(summary)
	}
	return m.preview(false)
}

// failureText names the first failure of a session without any content.
func failureText(r store.RedactResult) string {
	if r.Err != "" {
		return r.ID[:min(len(r.ID), 8)] + ": " + r.Err
	}
	f := r.Failed[0]
	return r.ID[:min(len(r.ID), 8)] + " " + store.WhereLabel(f.File) + ": " + f.Err
}

// redactDialog renders the redaction dialog.
func (m Model) redactDialog(p palette) string {
	r := m.redact
	var b strings.Builder
	b.WriteString(p.red.Bold(true).Render(redactTitle(r)) + "\n")
	if m.cfg.DryRun {
		b.WriteString(p.yellow.Render("dry run: nothing will actually be changed") + "\n")
	}
	b.WriteString(p.red.Bold(true).Render(ansi.Truncate(redactWarning, m.width, "…")) + "\n\n")
	for i, rule := range r.rules {
		box, cur := "[ ]", "  "
		if r.on[rule] {
			box = "[x]"
		}
		if i == r.cur {
			cur = "› "
		}
		f, s := m.ruleTotals(rule)
		line := fmt.Sprintf("%s%s %-24s %d %s · %d %s", cur, box, rule, f, plural(f, "finding", "findings"), s, plural(s, "session", "sessions"))
		if i == r.cur {
			line = p.accent.Render(line)
		}
		b.WriteString(ansi.Truncate(line, m.width, "…") + "\n")
	}
	if !r.on["generic-assignment"] && contains(r.rules, "generic-assignment") {
		b.WriteString(p.muted.Render("  generic-assignment is off by default: it has the highest false-positive rate") + "\n")
	}
	b.WriteString("\n")
	for _, s := range r.skipped {
		b.WriteString(p.yellow.Render(fmt.Sprintf("skipped (%s): %s  %s", m.skipReason(s), s.ID, oneLineTitle(s.Title))) + "\n")
	}
	if r.hint != "" {
		b.WriteString(p.yellow.Render(ansi.Truncate(r.hint, m.width, "…")) + "\n")
	}
	if r.clean > 0 {
		b.WriteString(p.muted.Render(fmt.Sprintf("%d %s without secrets left alone", r.clean, plural(r.clean, "session", "sessions"))) + "\n")
	}
	avail := m.height - 10 - len(r.rules) - len(r.skipped)
	for _, s := range r.targets {
		labels, counts := m.redactFileCounts(s)
		if len(labels) == 0 {
			continue
		}
		if avail <= 0 {
			b.WriteString(p.muted.Render("… more sessions not shown") + "\n")
			break
		}
		b.WriteString(p.accent.Render(ansi.Truncate(fmt.Sprintf("%s  %s", s.ID, oneLineTitle(s.Title)), m.width, "…")) + "\n")
		avail--
		for i, l := range labels {
			if avail <= 0 {
				break
			}
			b.WriteString(ansi.Truncate(fmt.Sprintf("    %-40s %d %s", l, counts[i], plural(counts[i], "value", "values")), m.width, "…") + "\n")
			avail--
		}
	}
	return b.String()
}

func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}

// knownFindings counts the findings of a report whose rule this build knows;
// a finding of an unknown rule cannot be redacted, so it does not make a
// session a target.
func knownFindings(rep store.SecretReport) int {
	known := map[string]bool{}
	for _, name := range store.RedactRules() {
		known[name] = true
	}
	n := 0
	for _, f := range rep.Findings {
		if known[f.Rule] {
			n++
		}
	}
	return n
}
