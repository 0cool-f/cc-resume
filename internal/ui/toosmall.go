package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// tooSmall reports whether the window is below the minimum size; only the
// drawing and the mouse change, the keys keep working.
func (m Model) tooSmall() bool {
	return m.width > 0 && (m.width < minWidth || m.height < minHeight)
}

// tooSmallText is the notice shown in a window below the minimum size.
func (m Model) tooSmallText() string {
	return fmt.Sprintf("Window too small: %dx%d (minimum %dx%d)", m.width, m.height, minWidth, minHeight)
}

// tooSmallView is the whole screen below the minimum size: the notice wrapped
// to the width and centered, cut to the height.
func (m Model) tooSmallView() string {
	lines := strings.Split(ansi.Wrap(m.tooSmallText(), m.width, ""), "\n")
	lines = lines[:min(len(lines), m.height)]
	top := (m.height - len(lines)) / 2
	out := make([]string, 0, top+len(lines))
	for range top {
		out = append(out, "")
	}
	for _, l := range lines {
		pad := max(m.width-ansi.StringWidth(l), 0) / 2
		out = append(out, strings.Repeat(" ", pad)+l)
	}
	return strings.Join(out, "\n")
}
