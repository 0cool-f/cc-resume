package ui

import (
	"cc-resume/internal/textsafe"

	tea "charm.land/bubbletea/v2"
)

// paste inserts pasted text into the text input that has focus, with control
// characters removed and line breaks turned into spaces, and runs the same
// follow-up as a typed key. Outside an input a paste is ignored, so it can
// never act as shortcuts.
func (m Model) paste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	msg.Content = textsafe.Line(msg.Content)
	if msg.Content == "" {
		return m, nil
	}
	switch m.mode {
	case modeRename:
		return m.renameEdit(msg)
	case modeSearch:
		if m.tab != tabSessions {
			return m.otherEdit(msg)
		}
		return m.searchEdit(msg)
	}
	return m, nil
}
