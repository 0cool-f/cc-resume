package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// jumpOffset is the preview row at which a jumped-to finding is placed.
const jumpOffset = 2

// maxListedFindings caps the findings listed in the findings block of the
// preview body.
const maxListedFindings = 12

// secretsMsg carries one session result of the background scan; closed marks
// the end of the scan.
type secretsMsg struct {
	ev     store.SecretEvent
	closed bool
}

// secretsState is the background secret scan and its results.
type secretsState struct {
	ch      chan store.SecretEvent
	reports map[string]store.SecretReport
	running bool
	done    int
	total   int
	only    bool // list only sessions with findings
	again   bool // a rescan happened during the scan; scan again when it ends
	// mark is the preview line of the finding last jumped to, valid while the
	// viewport still sits at markAt.
	mark, markAt int
	marks        []int // finding lines of the rendered transcript, relative to its body
	markBase     int   // lines of the findings block above the transcript text
	// masked is the set of masked forms the full transcript renders, findExch
	// the exchanges holding one and exchTotal the exchange count.
	masked    map[string]bool
	findExch  []int
	exchTotal int
	pending   *pendingJump
}

// pendingJump is an n/N jump waiting for older exchanges to be rendered.
type pendingJump struct {
	oldMarks int // findings of the window before it grew
}

// startSecrets launches the scan and returns the command that delivers its
// first result.
func (m Model) startSecrets() tea.Cmd {
	if m.sec.ch == nil {
		return nil
	}
	sessions := slices.Clone(m.all)
	ch := m.sec.ch
	opt := store.SecretOptions{CacheFile: m.cfg.SecretsCache}
	ctx := m.cfg.Context
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		store.ScanSecrets(ctx, sessions, opt, func(e store.SecretEvent) { ch <- e })
		close(ch)
	}()
	return waitSecrets(ch)
}

func waitSecrets(ch chan store.SecretEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		return secretsMsg{ev: ev, closed: !ok}
	}
}

// secretsEnabled reports whether the secret scan is configured.
func (m *Model) secretsEnabled() bool { return m.sec.ch != nil }

// secretTotals returns the sessions with findings and their distinct findings.
func (m *Model) secretTotals() (sessions, findings int) {
	for _, r := range m.sec.reports {
		if len(r.Findings) > 0 {
			sessions++
			findings += len(r.Findings)
		}
	}
	return
}

func (m Model) secretsResult(msg secretsMsg) (tea.Model, tea.Cmd) {
	if msg.closed {
		m.sec.running = false
		m.layoutPreview()
		if m.sec.again {
			m.sec.again = false
			cmd := m.restartSecrets()
			return m, cmd
		}
		return m, nil
	}
	// Events from concurrent workers may arrive out of order; the counter
	// only moves forward within one scan.
	m.sec.done, m.sec.total = max(m.sec.done, msg.ev.Done), msg.ev.Total
	next := waitSecrets(m.sec.ch)
	s := m.sessionByKey(msg.ev.Key)
	if s == nil {
		return m, next
	}
	cur := m.current()
	isCur := m.tab == tabSessions && cur != nil && cur.Key() == s.Key()
	oldBase := m.sec.markBase
	m.sec.reports[s.Key()] = msg.ev.Report
	s.Secrets = len(msg.ev.Report.Findings)
	if m.sec.only || m.applied.HasSecrets {
		m.recompute()
		model, cmd := m.preview(false)
		return model, tea.Batch(cmd, next)
	}
	if isCur {
		if res, ok := m.rendered.get(m.curKey); ok && !m.loading {
			yoff := m.vp.YOffset()
			m.apply(cur, res)
			m.vp.SetYOffset(max(yoff+m.sec.markBase-oldBase, 0))
		} else {
			m.layoutPreview()
		}
	}
	return m, next
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// jumpFinding scrolls the preview to the next (dir 1) or previous (dir -1)
// masked secret of the transcript; a previous one in an exchange older than
// the rendered window makes the window grow first.
func (m Model) jumpFinding(dir int) (tea.Model, tea.Cmd) {
	older := m.olderFinding()
	if len(m.sec.marks) == 0 && older < 0 {
		m.info("no findings in the transcript text")
		return m, nil
	}
	cur := m.vp.YOffset() + jumpOffset
	if m.vp.YOffset() == m.sec.markAt && m.sec.markAt >= 0 && m.sec.mark >= 0 {
		cur = m.sec.mark
	}
	target := -1
	for _, rel := range m.sec.marks {
		abs := rel + m.sec.markBase
		if dir > 0 && abs > cur {
			target = abs
			break
		}
		if dir < 0 && abs < cur {
			target = abs
		}
	}
	if target < 0 {
		if dir < 0 && older >= 0 && !m.loading {
			m.sec.pending = &pendingJump{oldMarks: len(m.sec.marks)}
			m.prevLines = m.vp.TotalLineCount()
			m.loadingMore = true
			m.exchanges = max(m.sec.exchTotal-older, m.exchanges+1)
			return m.preview(false)
		}
		if dir > 0 {
			m.info("no later finding")
		} else {
			m.info("no earlier finding")
		}
		return m, nil
	}
	m.vp.SetYOffset(max(target-jumpOffset, 0))
	m.sec.mark, m.sec.markAt = target, m.vp.YOffset()
	return m, nil
}

// olderFinding returns the ordinal of the newest exchange older than the
// rendered window that holds a finding, or -1.
func (m *Model) olderFinding() int {
	best := -1
	for _, o := range m.sec.findExch {
		if o < m.hidden {
			best = o
		}
	}
	return best
}

// finishPendingJump lands an n/N jump that waited for older exchanges on the
// last finding they added.
func (m *Model) finishPendingJump() {
	p := m.sec.pending
	if p == nil {
		return
	}
	m.sec.pending = nil
	added := len(m.sec.marks) - p.oldMarks
	if added <= 0 {
		m.info("no earlier finding")
		return
	}
	target := m.sec.marks[added-1] + m.sec.markBase
	m.vp.SetYOffset(max(target-jumpOffset, 0))
	m.sec.mark, m.sec.markAt = target, m.vp.YOffset()
}

// secretMark is the sessSecW-cell list marker of a session with findings: the
// glyph, a space, the count and a separator.
func secretMark(n int) string {
	switch {
	case n <= 0:
		return strings.Repeat(" ", sessSecW)
	case n > 99:
		return glyphSlot("⚠") + "++ "
	}
	return glyphSlot("⚠") + fmt.Sprintf("%-2d ", n)
}

// secretsStatLine is the Stats tab summary of the secret scan.
func (m *Model) secretsStatLine() string {
	sessions, findings := m.secretTotals()
	line := fmt.Sprintf("sessions with secrets: %d (%d findings)", sessions, findings)
	if m.sec.running {
		line += fmt.Sprintf(" · scanning %d/%d", m.sec.done, m.sec.total)
	}
	return line
}
