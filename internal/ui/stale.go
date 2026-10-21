package ui

import (
	"errors"
	"fmt"
	"io/fs"

	"cc-resume/internal/safeio"
	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// noSession is the answer to a key that targets a session whose transcript
// another process deleted.
const noSession = "session no longer exists"

// transcriptGone reports whether the transcript of s no longer exists.
func transcriptGone(s store.Session) bool {
	_, err := safeio.StatRegular(s.JSONLPath)
	return errors.Is(err, fs.ErrNotExist)
}

// multiTargetKey reports whether key acts on the whole selection when there is
// one.
func multiTargetKey(key string) bool { return key == "d" || key == "x" || key == "e" }

// sessionKey handles the keys that open a dialog or act on a session. It first
// re-checks the transcripts the key targets, the selection for the keys that
// act on it and the row under the cursor otherwise, and drops the rows whose
// transcript is gone; when nothing is left to act on it stops there, else the
// key goes on with the rest and the message says how many vanished.
func (m Model) sessionKey(key string) (tea.Model, tea.Cmd) {
	var targets []store.Session
	if multiTargetKey(key) {
		for _, s := range m.all {
			if m.selected[s.Key()] {
				targets = append(targets, s)
			}
		}
	}
	if len(targets) == 0 {
		if s := m.current(); s != nil {
			targets = []store.Session{*s}
		}
	}
	gone, ids := map[string]bool{}, []string{}
	for _, s := range targets {
		if transcriptGone(s) {
			gone[s.Key()] = true
			ids = append(ids, s.ID)
		}
	}
	var pre tea.Cmd
	if len(gone) > 0 {
		m.dropSessions(gone, ids)
		pre = m.requestPreview(false)
		switch left := len(targets) - len(gone); {
		case left > 0:
			m.info(fmt.Sprintf("%d no longer existed", len(gone)))
		case len(gone) == 1:
			m.info(noSession)
			return m, pre
		default:
			m.info(fmt.Sprintf("%d sessions no longer exist", len(gone)))
			return m, pre
		}
	}
	var next tea.Model
	var cmd tea.Cmd
	switch key {
	case "c":
		next, cmd = m.copyCurrent()
	case "d":
		next, cmd = m.startDelete()
	case "x":
		next, cmd = m.startRedact()
	case "R":
		next, cmd = m.startRename()
	case "e":
		next, cmd = m.openExport()
	case "o":
		next, cmd = m.startTmux()
	case "A":
		next, cmd = m.openAgentPicker()
	case "L":
		next, cmd = m.openLinkPicker()
	default:
		next, cmd = m.startResume()
	}
	return next, tea.Batch(pre, cmd)
}

// dropSessions removes the sessions with the given keys from the list and the
// selection and puts the cursor on the nearest surviving row.
func (m *Model) dropSessions(removed map[string]bool, removedIDs []string) {
	keys := make([]string, len(m.view))
	for i, idx := range m.view {
		keys[i] = m.all[idx].Key()
	}
	next := nearestKept(keys, m.cursor, removed)
	kept := m.all[:0:0]
	for _, s := range m.all {
		if removed[s.Key()] {
			delete(m.selected, s.Key())
			continue
		}
		kept = append(kept, s)
	}
	m.all = kept
	store.Resize(m.cfg.ClaudeDir, m.all, removedIDs...)
	store.MarkContinued(m.all)
	m.view, m.cursor = m.view[:0], 0 // the old indexes point into the previous list
	m.recompute()
	for i, idx := range m.view {
		if m.all[idx].Key() == next {
			m.cursor = i
			break
		}
	}
	m.exchanges = initialExchanges
	m.clampScroll()
}
