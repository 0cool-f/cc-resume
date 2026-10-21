package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"cc-resume/internal/datefmt"

	"github.com/charmbracelet/x/ansi"
)

// HumanSize formats a byte count with a binary unit.
func HumanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGT"[exp])
}

// FormatTime formats a timestamp as DD/MM/YYYY HH:MM in local time.
func FormatTime(t time.Time) string { return datefmt.Full(t) }

// fit truncates s to w cells (keeping the tail when left is true) and pads
// with spaces to exactly w cells.
func fit(s string, w int, left bool) string {
	if w <= 0 {
		return ""
	}
	if sw := ansi.StringWidth(s); sw > w {
		if left {
			s = "…" + ansi.TruncateLeft(s, sw-w+1, "")
		} else {
			s = ansi.Truncate(s, w, "…")
		}
	}
	if pad := w - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// tailFit shortens s to at most w cells by dropping its beginning.
func tailFit(s string, w int) string {
	if w <= 1 || ansi.StringWidth(s) <= w {
		return s
	}
	return "…" + ansi.TruncateLeft(s, ansi.StringWidth(s)-w+1, "")
}

// relPath shows p relative to the claude directory when it lies inside it.
func (m Model) relPath(p string) string {
	if rel, err := filepath.Rel(m.cfg.ClaudeDir, p); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return TildePath(p)
}

// Age formats a duration shorter than the recency window as whole seconds
// (`12 s`).
func Age(d time.Duration) string { return fmt.Sprintf("%d s", int(d.Seconds())) }

// RecentWarning is the delete warning for n sessions modified within the
// recency window.
func RecentWarning(n int) string {
	if n == 1 {
		return "1 session was modified less than a minute ago; make sure no claude process is still using it"
	}
	return fmt.Sprintf("%d sessions were modified less than a minute ago; make sure no claude process is still using them", n)
}
