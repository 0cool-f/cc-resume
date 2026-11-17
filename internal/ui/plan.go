package ui

import (
	"slices"
	"sync"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// planProgressEvery bounds how often the planning goroutines report progress.
const planProgressEvery = 50 * time.Millisecond

// planMsg is one message of a background delete plan: the sessions planned so
// far, or the outcome once final is set. gen numbers the request and ch is the
// channel the next message of the same plan arrives on.
type planMsg struct {
	gen         int
	done, total int
	final       *deletePlannedMsg
	ch          <-chan planMsg
}

// startPlan plans the delete of picked off the update loop. A full channel
// drops a progress report; the outcome is always the last message.
func (m *Model) startPlan(picked []store.Session, shown map[string]bool) tea.Cmd {
	gen, dir, all := m.planGen, m.cfg.ClaudeDir, slices.Clone(m.all)
	ch := make(chan planMsg, 16)
	go func() {
		var mu sync.Mutex
		var last time.Time
		progress := func(done, total int) {
			mu.Lock()
			defer mu.Unlock()
			if done < total && time.Since(last) < planProgressEvery {
				return
			}
			select {
			case ch <- planMsg{gen: gen, done: done, total: total, ch: ch}:
				last = time.Now()
			default:
			}
		}
		res, err := store.PlanDeleteBatchProgress(dir, picked, all, progress)
		ch <- planMsg{gen: gen, ch: ch, final: &deletePlannedMsg{gen: gen, res: res, err: err, shown: shown}}
	}()
	return waitPlan(ch)
}

// waitPlan delivers the next message of a plan.
func waitPlan(ch <-chan planMsg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// planStep records a progress report of the current request, or hands the
// outcome on; the messages of a superseded or cancelled plan are read to the
// end and dropped.
func (m Model) planStep(msg planMsg) (tea.Model, tea.Cmd) {
	if msg.final != nil {
		return m.afterDeletePlanned(*msg.final)
	}
	if msg.gen == m.planGen && m.planning {
		m.planDone, m.planTotal = max(m.planDone, msg.done), msg.total
	}
	return m, waitPlan(msg.ch)
}
