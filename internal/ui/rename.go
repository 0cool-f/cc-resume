package ui

import (
	"errors"
	"fmt"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// startRename opens the title prompt for the session under the cursor and
// remembers which session that is, so the rename applies to it even when the
// list changes while the prompt is open.
func (m Model) startRename() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() || m.refuseWhileRescanning() {
		return m, nil
	}
	if m.lockBusy() {
		return m, nil
	}
	s := m.current()
	if s == nil {
		return m, nil
	}
	if s.Live {
		m.fail(liveRefusal(*s, "rename"))
		return m, nil
	}
	if store.RecentlyModified(m.cfg.ClaudeDir, *s) {
		m.fail("rename refused: " + store.ErrRecent.Error())
		return m, nil
	}
	m.mode = modeRename
	m.renameKey = s.Key()
	m.input.SetValue(s.Title)
	return m, m.input.Focus()
}

func (m Model) renameKeyPress(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.mode = modeNormal
		m.input.Blur()
		m.info("rename cancelled")
		return m, nil
	case "enter":
		title := store.CleanTitle(m.input.Value())
		m.mode = modeNormal
		m.input.Blur()
		return m.applyRename(title)
	}
	return m.renameEdit(msg)
}

// renameEdit feeds an edit of the rename prompt to the input.
func (m Model) renameEdit(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// applyRename writes the new title of the session the prompt was opened for
// and reloads the session so the list shows it at once.
func (m Model) applyRename(title string) (tea.Model, tea.Cmd) {
	s := m.sessionByKey(m.renameKey)
	if s == nil {
		m.fail("session no longer exists")
		return m, nil
	}
	if title == "" || title == s.Title {
		m.info("rename cancelled")
		return m, nil
	}
	if m.cfg.DryRun {
		m.info(fmt.Sprintf("dry run: would rename to %q, nothing changed", title))
		return m, nil
	}
	if m.refuseWhileRescanning() || !m.beginWrite(true) {
		return m, nil
	}
	err := store.Rename(m.cfg.ClaudeDir, *s, title)
	m.endWrite()
	fresh, rerr := store.Refresh(m.cfg.ClaudeDir, *s, m.all)
	if rerr == nil {
		// Whatever Rename wrote, the row shows what is on disk now.
		*s = fresh
		m.recompute()
	}
	if err != nil {
		switch {
		case errors.Is(err, store.ErrLive):
			m.fail(liveRefusal(*s, "rename"))
		case errors.Is(err, store.ErrRecent):
			m.fail("rename refused: " + err.Error())
		default:
			m.fail("rename failed: " + store.ShortErr(err))
		}
		if rerr == nil {
			return m.preview(false)
		}
		return m, nil
	}
	if rerr != nil {
		m.fail("renamed, but reloading failed: " + store.ShortErr(rerr))
		return m, nil
	}
	m.ok(fmt.Sprintf("renamed to %q", title))
	return m.preview(false)
}
