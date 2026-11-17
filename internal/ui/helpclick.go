package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// helpSep separates the parts of the one-line help.
const helpSep = " · "

// clickableKeys maps the key token that opens a part of the one-line help
// ("o tmux", "⏎ resume") to the key a click on the part sends. Parts naming
// several keys or a range ("↑↓/jk", "n/N", "1-4") are absent: a click cannot
// tell which one is meant. Confirmation keys are absent too, and a delete,
// redact or rename key only opens its dialog.
var clickableKeys = map[string]string{
	"⏎": "enter", "space": "space", "esc": "esc", "tab": "tab", "?": "?", "/": "/", "p/⏎": "p",
	"q": "q", "c": "c", "d": "d", "x": "x", "o": "o", "e": "e", "R": "R", "S": "S",
	"r": "r", "s": "s", "p": "p", "t": "t", "A": "A", "L": "L", "u": "u", "a": "a",
}

// helpPartAt returns the part of the one-line help h under screen column x, as
// the line is drawn: parts joined by helpSep from column 0, widths in cells.
func helpPartAt(h string, x int) (string, bool) {
	col := 0
	for _, part := range strings.Split(h, helpSep) {
		w := ansi.StringWidth(part)
		if x >= col && x < col+w {
			return part, true
		}
		col += w + ansi.StringWidth(helpSep)
	}
	return "", false
}

// helpClickKey is the key a click at column x of the one-line help h sends,
// when the part under it names a single clickable key.
func helpClickKey(h string, x int) (string, bool) {
	part, ok := helpPartAt(h, x)
	if !ok {
		return "", false
	}
	token, _, _ := strings.Cut(part, " ")
	key, ok := clickableKeys[token]
	return key, ok
}

// pressedKey is the key press msg of one key name used by the key handlers.
func pressedKey(key string) tea.KeyPressMsg {
	switch key {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	r := []rune(key)
	return tea.KeyPressMsg{Code: r[0], Text: key}
}

// helpClick sends the key named by the clicked part of the one-line help, in
// normal mode only (the other modes show their own keys).
func (m Model) helpClick(x int) (tea.Model, tea.Cmd) {
	if x >= m.width {
		return m, nil
	}
	if key, ok := helpClickKey(m.tabHelp(), x); ok {
		return m.handleKey(pressedKey(key))
	}
	return m, nil
}
