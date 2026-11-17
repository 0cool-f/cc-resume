package transcript

import (
	"cc-resume/internal/secrets"
	"cc-resume/internal/textsafe"
	"encoding/json"
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	maxWriteLines = 30
	maxDiffLines  = 60
	maxBashLines  = 20
)

// summarize returns the one-line description of a tool call.
func summarize(name string, input json.RawMessage) string {
	var m map[string]any
	_ = json.Unmarshal(input, &m)
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return firstLine(v)
			}
		}
		return ""
	}
	switch name {
	case "Bash":
		return str("description", "command")
	case "Read", "Edit", "Write", "MultiEdit", "NotebookEdit":
		return str("file_path", "notebook_path")
	case "Grep", "Glob":
		return str("pattern")
	case "Task", "Agent":
		return str("description", "prompt")
	case "WebFetch":
		return str("url")
	case "WebSearch":
		return str("query")
	case "TodoWrite":
		return "update todo list"
	}
	return str("description", "file_path", "path", "pattern", "command", "url", "query")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " …"
	}
	return s
}

// dline is one line of a tool detail body; tint is the escape sequence that
// switches on its background, empty for none.
type dline struct {
	s    string
	tint string
}

func plainLines(ls []string) []dline {
	out := make([]dline, len(ls))
	for i, l := range ls {
		out[i] = dline{s: l}
	}
	return out
}

// details returns the indented, highlighted body shown under a tool line when
// tool details are enabled; most tools have none.
func (r *renderer) details(name string, input json.RawMessage) []dline {
	var in struct {
		Command   string `json:"command"`
		FilePath  string `json:"file_path"`
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
		Content   string `json:"content"`
		Edits     []struct {
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		} `json:"edits"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	in.Command, in.Content = safe(in.Command), safe(in.Content)
	in.OldString, in.NewString = safe(in.OldString), safe(in.NewString)
	for i := range in.Edits {
		in.Edits[i].OldString, in.Edits[i].NewString = safe(in.Edits[i].OldString), safe(in.Edits[i].NewString)
	}
	switch name {
	case "Bash":
		return r.capped(plainLines(r.hl.lines(in.Command, "", "bash")), maxBashLines, "")
	case "Edit":
		return r.diff(in.FilePath, in.OldString, in.NewString)
	case "MultiEdit":
		var out []dline
		for _, e := range in.Edits {
			out = append(out, r.diff(in.FilePath, e.OldString, e.NewString)...)
		}
		return r.capped(out, maxDiffLines, diffHint)
	case "Write":
		return r.capped(plainLines(r.hl.lines(in.Content, in.FilePath, "")), maxWriteLines, "")
	}
	return nil
}

// diffHint tells where a capped edit can be seen whole.
const diffHint = " (export shows the whole edit)"

func (r *renderer) capped(lines []dline, n int, hint string) []dline {
	if len(lines) <= n {
		return lines
	}
	more := r.muted.Render(fmt.Sprintf("… %d more lines%s", len(lines)-n, hint))
	return append(append([]dline{}, lines[:n]...), dline{s: more})
}

// diff renders old/new text as a line diff with +/- gutters, up to
// diffContext unchanged lines around each change and syntax-highlighted
// content.
func (r *renderer) diff(file, oldS, newS string) []dline {
	rows, a, b := diffOf(oldS, newS)
	styled := func(text string, plain []string) func(int) string {
		hl := r.hl.lines(text, file, "")
		return func(i int) string {
			if i < len(hl) {
				return hl[i]
			}
			return plain[i]
		}
	}
	oldLine, newLine := styled(oldS, a), styled(newS, b)
	del := lipgloss.NewStyle().Foreground(r.red)
	add := lipgloss.NewStyle().Foreground(r.green)
	out := make([]dline, 0, len(rows))
	for _, row := range rows {
		switch row.kind {
		case rowDel:
			out = append(out, dline{del.Render("- ") + oldLine(row.a), r.delOn})
		case rowAdd:
			out = append(out, dline{add.Render("+ ") + newLine(row.b), r.addOn})
		case rowKeep:
			out = append(out, dline{s: "  " + newLine(row.b)})
		default:
			out = append(out, dline{s: r.muted.Render("  " + string(rowGap))})
		}
	}
	return r.capped(out, maxDiffLines, diffHint)
}

// tinted gives s the background tint on, restoring it after every reset.
func tinted(s, on string) string {
	if on == "" {
		return s
	}
	var b strings.Builder
	b.WriteString(on)
	for rest := s; ; {
		i := strings.Index(rest, "\x1b[")
		if i < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:i])
		rest = rest[i:]
		j := strings.IndexByte(rest, 'm')
		if j < 0 {
			b.WriteString(rest)
			break
		}
		seq := rest[:j+1]
		b.WriteString(seq)
		if seq == "\x1b[0m" || seq == "\x1b[m" {
			b.WriteString(on)
		}
		rest = rest[j+1:]
	}
	b.WriteString("\x1b[m")
	return b.String()
}

// maxWrapLines is the number of screen lines a long tool line may take.
const maxWrapLines = 3

// wrapHang breaks s into at most maxWrapLines lines of at most width cells,
// the continuation lines indented by hang cells; what does not fit ends in an
// ellipsis. A line that fits, or any line when width is not positive, is
// returned as it is.
func wrapHang(s string, width, hang int) []string {
	if width <= 0 || ansi.StringWidth(s) <= width {
		return []string{s}
	}
	w := max(width-hang, 1)
	parts := strings.Split(ansi.Hardwrap(s, w, true), "\n")
	if len(parts) > maxWrapLines {
		parts = parts[:maxWrapLines]
		parts[maxWrapLines-1] = ansi.Truncate(parts[maxWrapLines-1], max(w-1, 0), "") + "\x1b[m…"
	}
	pad := strings.Repeat(" ", hang)
	for i := range parts {
		if i > 0 {
			parts[i] = pad + parts[i]
		}
		if i < len(parts)-1 {
			parts[i] += "\x1b[m"
		}
	}
	return parts
}

// marker is the one-line stub of a thinking or image item.
func marker(it Item) string {
	if it.Kind == ImageItem {
		return "[image]"
	}
	return "∴ thinking (" + it.Text + " chars)"
}

// errorText is the first line of a failed tool call's result text, masked and
// stripped of control characters; masked values stay wrapped in the secrets
// package sentinels. The first lines are masked together so a value that
// spans lines is still found.
func errorText(it Item) string {
	s := strings.TrimSpace(safe(it.Err))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return textsafe.OneLine(s)
}

// ErrorLine is the one-line error text of a failed tool call, masked like
// ToolSummary, or "" when the call did not fail or its result had no text.
func ErrorLine(it Item) string {
	if !it.Failed {
		return ""
	}
	return errorText(it)
}

func (r *renderer) toolBlock(it Item) string {
	head := "⚙ " + safe(textsafe.OneLine(it.Tool))
	if s := summarize(it.Tool, it.Input); s != "" {
		head += " — " + safe(s)
	}
	var lines []string
	for _, l := range r.wrap(head, r.width, 2) {
		lines = append(lines, r.muted.Render(l))
	}
	if it.Failed {
		msg := "✗ error"
		if e := errorText(it); e != "" {
			msg += ": " + e
		}
		red := lipgloss.NewStyle().Foreground(r.red)
		l := "    " + msg
		if !r.plain {
			l = "    " + ansi.Truncate(msg, max(r.width-4, 1), "…")
		}
		lines = append(lines, red.Render(l))
	}
	if r.tools {
		for _, d := range r.details(it.Tool, it.Input) {
			for _, l := range r.wrap(d.s, r.width-4, 2) {
				lines = append(lines, "    "+tinted(l, d.tint))
			}
		}
	}
	return strings.Join(lines, "\n")
}

// wrap is wrapHang, except that the scan pass keeps every line whole.
func (r *renderer) wrap(s string, width, hang int) []string {
	if r.plain {
		return []string{s}
	}
	return wrapHang(s, width, hang)
}

// ToolSummary is the one-line description of a tool call with secrets masked;
// masked values stay wrapped in the secrets package sentinels.
func ToolSummary(name string, input json.RawMessage) string {
	return safe(summarize(name, input))
}

// Detail is the plain-text body of a tool call: the command, the diff or the
// written file content, with secrets masked.
type Detail struct {
	Lang string // chroma language name or alias, "" when unknown
	Body string
}

// ToolDetails returns the detail blocks of a tool call, none for tools
// without any; it is the uncapped counterpart of the terminal rendering.
func ToolDetails(name string, input json.RawMessage) []Detail {
	var in struct {
		Command   string `json:"command"`
		FilePath  string `json:"file_path"`
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
		Content   string `json:"content"`
		Edits     []struct {
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		} `json:"edits"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	diff := func(o, n string) Detail {
		rows, a, b := diffOf(safe(o), safe(n))
		lines := make([]string, 0, len(rows))
		for _, row := range rows {
			switch row.kind {
			case rowDel:
				lines = append(lines, "- "+a[row.a])
			case rowAdd:
				lines = append(lines, "+ "+b[row.b])
			case rowKeep:
				lines = append(lines, "  "+b[row.b])
			default:
				lines = append(lines, "  "+string(rowGap))
			}
		}
		return Detail{Lang: "diff", Body: strings.Join(lines, "\n")}
	}
	switch name {
	case "Bash":
		if in.Command != "" {
			return []Detail{{Lang: "bash", Body: safe(in.Command)}}
		}
	case "Edit":
		return []Detail{diff(in.OldString, in.NewString)}
	case "MultiEdit":
		var out []Detail
		for _, e := range in.Edits {
			out = append(out, diff(e.OldString, e.NewString))
		}
		return out
	case "Write":
		return []Detail{{Lang: LangOf(in.FilePath), Body: safe(in.Content)}}
	}
	return nil
}

// safe masks the secrets of text that came from a transcript and strips the
// terminal control characters it may carry.
func safe(s string) string { return secrets.Redact(textsafe.Strip(s)) }
