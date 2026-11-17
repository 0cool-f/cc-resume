package export

import (
	"fmt"
	"strings"

	"cc-resume/internal/textsafe"
	"cc-resume/internal/transcript"
)

func (d *document) markdown() []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", oneLine(clean(titleOf(d.s.Title))))
	for _, kv := range d.meta() {
		fmt.Fprintf(&b, "- **%s:** %s\n", kv[0], code(kv[1]))
	}
	b.WriteString("\n> Secrets detected in this transcript are masked.\n\n## Conversation\n\n")
	d.conversation(&b, d.items, 3)
	if len(d.agents) > 0 {
		b.WriteString("\n## Subagents\n")
		for _, a := range d.agents {
			fmt.Fprintf(&b, "\n### %s\n\n", oneLine(clean(agentTitle(a.Subagent))))
			d.conversation(&b, a.items, 4)
		}
	}
	return []byte(b.String())
}

func titleOf(t string) string {
	if t == "" {
		return "(untitled)"
	}
	return t
}

func oneLine(s string) string { return textsafe.OneLine(s) }

// code formats a value as an inline code span.
func code(s string) string {
	fence := strings.Repeat("`", longestRun(s, '`')+1)
	pad := ""
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		pad = " "
	}
	return fence + pad + s + pad + fence
}

func longestRun(s string, c byte) int {
	best, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			run++
			best = max(best, run)
		} else {
			run = 0
		}
	}
	return best
}

func fenced(lang, body string) string {
	fence := strings.Repeat("`", max(longestRun(body, '`')+1, 3))
	return fence + lang + "\n" + strings.TrimRight(body, "\n") + "\n" + fence + "\n"
}

// conversation writes the turns of items with headings of the given level.
func (d *document) conversation(b *strings.Builder, items []transcript.Item, level int) {
	h := strings.Repeat("#", level)
	for _, it := range items {
		switch it.Kind {
		case transcript.UserItem:
			fmt.Fprintf(b, "%s You\n\n%s\n\n", h, strings.TrimSpace(clean(it.Text)))
		case transcript.AssistantItem:
			fmt.Fprintf(b, "%s Claude\n\n%s\n\n", h, strings.TrimSpace(clean(it.Text)))
		case transcript.ToolItem:
			line := "- ⚙ **" + oneLine(clean(it.Tool)) + "**"
			if s := oneLine(strip(transcript.ToolSummary(it.Tool, it.Input))); s != "" {
				line += " — " + s
			}
			b.WriteString(line + "\n")
			if it.Failed {
				b.WriteString("  - **✗ error**")
				if e := oneLine(strip(transcript.ErrorLine(it))); e != "" {
					b.WriteString(": " + code(e))
				}
				b.WriteString("\n")
			}
			if d.opt.Tools {
				for _, det := range transcript.ToolDetails(it.Tool, it.Input) {
					b.WriteString("\n" + fenced(det.Lang, strip(det.Body)))
				}
			}
			b.WriteString("\n")
		case transcript.ThinkingItem:
			b.WriteString("*— thinking (" + it.Text + " chars) —*\n\n")
		case transcript.ImageItem:
			b.WriteString("*[image]*\n\n")
		case transcript.CompactItem:
			b.WriteString("*— conversation compacted —*\n\n")
		case transcript.GapItem:
			b.WriteString("*— " + tooLargeNote(it.Text) + " —*\n\n")
		}
	}
}
