package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// dialogBody renders the dialog of the current mode, which replaces the body;
// ok is false in the modes that show no such dialog. Every line is cut to the
// window width.
func (m Model) dialogBody(p palette) (body string, ok bool) {
	body, ok = m.dialogRaw(p)
	if !ok {
		return "", false
	}
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "…")
	}
	return strings.Join(lines, "\n"), true
}

// dialogRaw renders the dialog of the current mode without the width clip.
func (m Model) dialogRaw(p palette) (body string, ok bool) {
	switch m.mode {
	case modeRules:
		return m.rulesDialog(p), true
	case modeConfirm:
		return m.confirmDialog(p), true
	case modeRedact:
		return m.redactDialog(p), true
	case modePicker:
		return m.pickerDialog(p), true
	case modeExport:
		return m.exportDialog(p), true
	case modeHelp:
		return m.helpOverlay(p), true
	}
	return "", false
}

// dialogRect is the screen rectangle the rendered dialog covers: it starts at
// bodyTop and spans every rendered line, indicator lines included, at the width
// of the widest one.
func (m Model) dialogRect() rect {
	body, _ := m.dialogBody(m.palette())
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	w := 0
	for _, l := range lines {
		w = max(w, ansi.StringWidth(l))
	}
	return rect{0, bodyTop, w, len(lines)}
}

// pickerEntryTop is the screen row of the first picker entry, below the title,
// the subtitle or filter line and the upper indicator line.
const pickerEntryTop = bodyTop + 3

// pickerEntryAt returns the index into the shown entries under screen row y.
func (m Model) pickerEntryAt(y int) (int, bool) {
	pk := &m.picker
	row := y - pickerEntryTop
	if row < 0 || row >= m.pickerRows() {
		return 0, false
	}
	idx := pk.top + row
	return idx, idx < pk.len()
}

// dialogWheel scrolls the dialogs that scroll: the wheel moves a picker cursor
// by wheelRowStep and an overflowing help overlay by wheelLineStep. Every other
// dialog ignores it, so no destructive prompt reacts to the mouse.
func (m Model) dialogWheel(dir int) (tea.Model, tea.Cmd) {
	switch m.mode {
	case modePicker:
		m.picker.cursor += dir * wheelRowStep
		m.picker.clamp(m.picker.len(), m.pickerRows())
	case modeHelp:
		n := len(m.helpLines(m.palette()))
		if n > m.dialogBudget() {
			m.helpTop = m.clampDialogTop(m.helpTop+dir*wheelLineStep, n)
		}
	}
	return m, nil
}

// dialogClick handles a left click in a dialog. A click outside the rendered
// dialog closes the pickers, the help overlay and the Filter and Export
// dialogs like Esc; inside, only a picker entry reacts and the confirm,
// redact and prompt modes ignore the mouse entirely.
func (m Model) dialogClick(ev tea.Mouse) (tea.Model, tea.Cmd) {
	switch m.mode {
	case modePicker, modeHelp, modeRules, modeExport:
	default:
		return m, nil
	}
	if !m.dialogRect().contains(ev.X, ev.Y) {
		switch m.mode {
		case modePicker:
			return m.pickerKey(tea.KeyPressMsg{}, "esc")
		case modeRules:
			return m.rulesKey("esc")
		case modeExport:
			return m.exportKey("esc")
		}
		m.mode = modeNormal
		return m, nil
	}
	if m.mode != modePicker {
		return m, nil
	}
	pk := &m.picker
	idx, ok := m.pickerEntryAt(ev.Y)
	if !ok {
		return m, nil
	}
	now := m.clock()
	double := pk.clicked && pk.clickIdx == idx && now.Sub(pk.clickAt) <= multiClickGap
	pk.cursor = idx
	pk.clamp(pk.len(), m.pickerRows())
	if double {
		pk.clicked = false
		return m.pickerKey(tea.KeyPressMsg{}, "enter")
	}
	pk.clicked, pk.clickIdx, pk.clickAt = true, idx, now
	return m, nil
}
