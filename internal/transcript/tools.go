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

// details returns the indented, highlighted body shown under a tool line when
// tool details are enabled; most tools have none.
func (r *renderer) details(name string, input json.RawMessage) []string {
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
		return r.capped(r.hl.lines(in.Command, "", "bash"), maxBashLines)
	case "Edit":
		return r.diff(in.FilePath, in.OldString, in.NewString)
	case "MultiEdit":
		var out []string
		for _, e := range in.Edits {
			out = append(out, r.diff(in.FilePath, e.OldString, e.NewString)...)
		}
		return r.capped(out, maxDiffLines)
	case "Write":
		return r.capped(r.hl.lines(in.Content, in.FilePath, ""), maxWriteLines)
	}
	return nil
}

func (r *renderer) capped(lines []string, n int) []string {
	if len(lines) <= n {
		return lines
	}
	more := r.muted.Render(fmt.Sprintf("… %d more lines", len(lines)-n))
	return append(append([]string{}, lines[:n]...), more)
}

// diff renders old/new text as a unified-style block with +/- gutters and
// syntax-highlighted content.
func (r *renderer) diff(file, oldS, newS string) []string {
	var out []string
	del := lipgloss.NewStyle().Foreground(r.red)
	add := lipgloss.NewStyle().Foreground(r.green)
	if oldS != "" {
		for _, l := range r.hl.lines(oldS, file, "") {
			out = append(out, del.Render("- ")+l)
		}
	}
	if newS != "" {
		for _, l := range r.hl.lines(newS, file, "") {
			out = append(out, add.Render("+ ")+l)
		}
	}
	return r.capped(out, maxDiffLines)
}

func (r *renderer) toolBlock(name string, input json.RawMessage) string {
	head := r.muted.Render("⚙ " + safe(textsafe.OneLine(name)))
	if s := summarize(name, input); s != "" {
		head += r.muted.Render(" — " + safe(s))
	}
	lines := []string{ansi.Truncate(head, r.width, "…")}
	if r.tools {
		for _, l := range r.details(name, input) {
			lines = append(lines, "    "+ansi.Truncate(l, r.width-4, "…"))
		}
	}
	return strings.Join(lines, "\n")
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
		var lines []string
		for _, side := range []struct{ pre, text string }{{"- ", o}, {"+ ", n}} {
			if side.text == "" {
				continue
			}
			for l := range strings.SplitSeq(strings.TrimRight(side.text, "\n"), "\n") {
				lines = append(lines, side.pre+l)
			}
		}
		return Detail{Lang: "diff", Body: safe(strings.Join(lines, "\n"))}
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
