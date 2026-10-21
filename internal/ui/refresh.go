package ui

import (
	"fmt"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// livePollInterval is the period of the live-session poll. Each poll reads only
// the small sessions/ directory, so the interval is the whole idle cost of the
// interface; keep it long.
var livePollInterval = 3 * time.Second

// livePollMsg carries the live sessions read by one poll.
type livePollMsg struct{ live store.Liveness }

// rescanMsg carries the sessions of a full rescan.
type rescanMsg struct {
	sessions   []store.Session
	unreadable int
	err        error
	// gen is the model's writeGen when the rescan started.
	gen int
}

// pollLive waits livePollInterval and then reads sessions/. It runs whether or
// not animations are on, because it keeps the live marks correct rather than
// animating anything.
func (m Model) pollLive() tea.Cmd {
	dir := m.cfg.ClaudeDir
	return tick(livePollInterval, func(time.Time) tea.Msg {
		return livePollMsg{live: store.LiveState(dir)}
	})
}

// afterLivePoll folds one poll into the list and schedules the next one; no
// poll is scheduled once the program is quitting.
func (m Model) afterLivePoll(msg livePollMsg) (tea.Model, tea.Cmd) {
	if m.quit {
		return m, nil
	}
	next := m.pollLive()
	curID := ""
	if s := m.current(); s != nil {
		curID = s.ID
	}
	changed, curChanged := false, false
	for i := range m.all {
		before := m.all[i]
		msg.live.ApplyLive(&m.all[i])
		if before.Live == m.all[i].Live && before.LiveFile == m.all[i].LiveFile {
			continue
		}
		changed = true
		curChanged = curChanged || m.all[i].ID == curID
	}
	switch {
	case !changed:
	case m.applied.Enabled():
		// The Filter dialog hides live sessions, so the list itself changes.
		m.recompute()
		if s := m.current(); m.tab == tabSessions && (s == nil || s.ID != curID) {
			model, cmd := m.preview(false)
			return model, tea.Batch(cmd, next)
		}
		m.refreshHeader()
	case curChanged:
		m.refreshHeader()
	}
	return m, next
}

// refreshHeader redraws the preview of the session under the cursor from its
// cached render, keeping the scroll position; it never re-renders the
// transcript.
func (m *Model) refreshHeader() {
	s := m.current()
	if m.tab != tabSessions || s == nil || m.loading {
		return
	}
	res, ok := m.rendered.get(m.curKey)
	if !ok {
		return
	}
	yoff, oldBase := m.vp.YOffset(), m.sec.markBase
	m.apply(s, res)
	m.vp.SetYOffset(max(yoff+m.sec.markBase-oldBase, 0))
}

// keepSelected drops the keys of sel that none of the n items has.
func keepSelected(sel map[string]bool, n int, key func(int) string) {
	if len(sel) == 0 {
		return
	}
	present := make(map[string]bool, n)
	for i := range n {
		present[key(i)] = true
	}
	for k := range sel {
		if !present[k] {
			delete(sel, k)
		}
	}
}

// startRescan begins the full rescan of ctrl+r in the background.
func (m Model) startRescan() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() {
		return m, nil
	}
	if m.rescanning {
		m.info("rescan already running")
		return m, nil
	}
	m.rescanning = true
	opt := store.Options{ClaudeDir: m.cfg.ClaudeDir, CacheFile: m.cfg.CacheFile}
	gen := m.writeGen
	return m, func() tea.Msg {
		res, err := store.ScanDetailed(opt)
		return rescanMsg{sessions: res.Sessions, unreadable: res.Unreadable, err: err, gen: gen}
	}
}

// afterRescan replaces the session list with the rescanned one, keeping the
// cursor, the selection of surviving sessions and every scope, and reloads the
// secret scan and the other tabs that were loaded.
func (m Model) afterRescan(msg rescanMsg) (tea.Model, tea.Cmd) {
	m.rescanning = false
	if msg.err != nil {
		m.fail("rescan failed: " + store.ShortErr(msg.err))
		return m, nil
	}
	if msg.gen != m.writeGen {
		// A write finished while this scan was reading: it may still list what
		// the write removed, so it is read again.
		return m.startRescan()
	}
	m.unreadable = msg.unreadable
	keepID, oldKey := "", m.curKey
	if s := m.current(); s != nil {
		keepID = s.Key()
	}
	had := make(map[string]bool, len(m.all))
	for _, s := range m.all {
		had[s.Key()] = true
	}
	added := 0
	has := make(map[string]bool, len(msg.sessions))
	for _, s := range msg.sessions {
		has[s.Key()] = true
		if !had[s.Key()] {
			added++
		}
	}
	gone := len(had) - (len(msg.sessions) - added)

	for i := range msg.sessions {
		if rep, ok := m.sec.reports[msg.sessions[i].Key()]; ok {
			msg.sessions[i].Secrets = len(rep.Findings)
		}
	}
	for id := range m.selected {
		if !has[id] {
			delete(m.selected, id)
		}
	}
	for id := range m.sec.reports {
		if !has[id] {
			delete(m.sec.reports, id)
		}
	}
	m.all = msg.sessions
	m.view, m.cursor = m.view[:0], 0 // the old indexes point into the previous list
	m.recomputeKeep(keepID)

	var cmds []tea.Cmd
	if m.tab == tabSessions {
		if s := m.current(); s != nil && s.Key() == keepID && m.cacheKey(s) == oldKey && !m.loading {
			m.refreshHeader()
		} else {
			model, cmd := m.preview(false)
			m = model.(Model)
			cmds = append(cmds, cmd)
		}
	}
	if m.secretsEnabled() {
		cmds = append(cmds, m.restartSecrets())
	}
	if m.mem.loaded && !m.mem.loading {
		cmds = append(cmds, m.loadMemories())
	}
	if m.orph.loaded && !m.orph.loading {
		cmds = append(cmds, m.loadOrphans())
	}
	if m.stats.loaded && !m.stats.loading {
		cmds = append(cmds, m.loadStats())
	}
	m.ok(fmt.Sprintf("rescanned: %d %s (+%d new, −%d gone)", len(m.all), plural(len(m.all), "session", "sessions"), added, gone))
	return m, tea.Batch(cmds...)
}

// restartSecrets starts a secret scan of the current list, which the cache
// makes incremental; while a scan is still running it asks for another one when
// that ends.
func (m *Model) restartSecrets() tea.Cmd {
	if m.sec.running {
		m.sec.again = true
		return nil
	}
	m.sec.ch = make(chan store.SecretEvent, len(m.all)+1)
	m.sec.running, m.sec.done, m.sec.total = true, 0, len(m.all)
	return m.startSecrets()
}
