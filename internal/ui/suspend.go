package ui

import (
	tea "charm.land/bubbletea/v2"
)

// suspend handles ctrl+z: it stops the process and gives the shell back, as a
// terminal does outside raw mode. It is refused on Windows, which has no job
// control, and while a write job runs, because a stopped process could not
// finish it; typed text is kept, since the model stays in memory.
func (m Model) suspend() (tea.Model, tea.Cmd) {
	if m.goos() == "windows" {
		m.info("suspend is not available on Windows")
		return m, nil
	}
	if m.refuseWhileWriting() {
		return m, nil
	}
	return m, tea.Suspend
}
