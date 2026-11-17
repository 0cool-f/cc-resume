// Package transcript turns a session jsonl into a readable, ANSI-styled
// conversation.
package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"cc-resume/internal/secrets"
	"cc-resume/internal/store"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// ItemKind tells what an Item shows.
type ItemKind int

const (
	UserItem ItemKind = iota
	AssistantItem
	ToolItem
	CompactItem
	// GapItem marks lines that were too large to read; Text holds their count.
	GapItem
	// ThinkingItem is a thinking block; Text holds its length in characters.
	ThinkingItem
	// ImageItem is an image block.
	ImageItem
)

// Item is one displayable element of a conversation.
type Item struct {
	Kind  ItemKind
	Text  string
	Tool  string
	Input json.RawMessage
	// Failed marks a tool call whose result has is_error; Err holds the start
	// of the result text, unmasked.
	Failed bool
	Err    string
}

// Load parses a session file into displayable items. Tool results only mark
// their call as failed, thinking blocks keep their length, and sidechain turns
// and injected messages are dropped.
func Load(path string) ([]Item, error) { return load(path, false) }

// LoadAgent parses a subagent transcript, whose turns are all sidechain
// turns, into displayable items.
func LoadAgent(path string) ([]Item, error) { return load(path, true) }

func load(path string, agent bool) ([]Item, error) {
	var items []Item
	calls := map[string]int{} // tool_use id -> index of its ToolItem
	tooLarge, err := store.ReadRecordsCounted(path, func(_ []byte, r *store.Record) bool {
		switch r.Type {
		case "user":
			t := r.PromptText()
			if agent {
				t = r.AgentPromptText()
			}
			if t != "" {
				items = append(items, Item{Kind: UserItem, Text: t})
				return true
			}
			if r.Message == nil || (r.IsSidechain && !agent) {
				return true
			}
			for _, b := range rawBlocks(r.Message) {
				if b.Type != "tool_result" {
					continue
				}
				text, images := resultContent(b.Content)
				if i, ok := calls[b.ToolUseID]; ok && b.IsError {
					items[i].Failed, items[i].Err = true, text
				}
				for range images {
					items = append(items, Item{Kind: ImageItem})
				}
			}
		case "assistant":
			if (r.IsSidechain && !agent) || r.Message == nil {
				return true
			}
			for _, b := range rawBlocks(r.Message) {
				switch b.Type {
				case "text":
					if t := strings.TrimSpace(b.Text); t != "" {
						items = append(items, Item{Kind: AssistantItem, Text: t})
					}
				case "tool_use":
					if b.ID != "" {
						calls[b.ID] = len(items)
					}
					items = append(items, Item{Kind: ToolItem, Tool: b.Name, Input: b.Input})
				case "thinking":
					if n := utf8.RuneCountInString(b.Thinking); n > 0 {
						items = append(items, Item{Kind: ThinkingItem, Text: strconv.Itoa(n)})
					}
				case "image":
					items = append(items, Item{Kind: ImageItem})
				}
			}
		case "system":
			if r.Subtype == "compact_boundary" {
				items = append(items, Item{Kind: CompactItem})
			}
		}
		return true
	})
	if tooLarge > 0 {
		items = append(items, Item{Kind: GapItem, Text: strconv.Itoa(tooLarge)})
	}
	return items, err
}

// rawBlock is a content block with the fields the transcript view needs;
// store.Block leaves out the bulky ones.
type rawBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
	Thinking  string          `json:"thinking"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

// rawBlocks decodes message content, a string or a block array.
func rawBlocks(m *store.Message) []rawBlock {
	raw := bytes.TrimSpace(m.Content)
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil
		}
		return []rawBlock{{Type: "text", Text: s}}
	}
	var bs []rawBlock
	if json.Unmarshal(raw, &bs) != nil {
		return nil
	}
	return bs
}

// maxErrChars bounds the part of a tool result text kept for display.
const maxErrChars = 4096

// resultContent returns the start of the text of a tool result and the number
// of images in it; the content is a string or a block array.
func resultContent(raw json.RawMessage) (string, int) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", 0
	}
	var text string
	images := 0
	if raw[0] == '"' {
		_ = json.Unmarshal(raw, &text)
	} else {
		var bs []rawBlock
		if json.Unmarshal(raw, &bs) == nil {
			var parts []string
			for _, b := range bs {
				switch b.Type {
				case "text":
					parts = append(parts, b.Text)
				case "image":
					images++
				}
			}
			text = strings.Join(parts, "\n")
		}
	}
	return cutErrText(text), images
}

// cutErrText keeps at most maxErrChars bytes of text. The cut also drops the
// run of non-space characters it lands in, because the detector cannot
// recognise, and so cannot mask, a secret cut in half.
func cutErrText(text string) string {
	if len(text) <= maxErrChars {
		return text
	}
	text = strings.ToValidUTF8(text[:maxErrChars], "")
	if i := strings.LastIndexFunc(text, unicode.IsSpace); i >= 0 {
		return text[:i] + " …"
	}
	return "…"
}

// Options controls Render.
type Options struct {
	Width     int
	Dark      bool
	Tools     bool
	Exchanges int // newest exchanges to render; <= 0 renders all
	// Scan also reports which secrets and exchanges the full transcript would
	// render masked.
	Scan bool
	// Profile is the terminal color profile that picks the syntax highlighting
	// formatter; the zero value means 256 colors.
	Profile colorprofile.Profile
}

// Result is a rendered transcript.
type Result struct {
	Text   string
	Hidden int // exchanges older than the rendered window
	Total  int
	Marks  []int // lines of Text holding a masked secret, in order
	// Prompts holds the line of Text where each rendered user prompt starts, in
	// order.
	Prompts []int
	// Masked is the set of masked secret forms found in the whole rendered
	// transcript, and FindExch the ordinals of the exchanges (0 is the oldest)
	// holding one; both are filled only when Options.Scan is set.
	Masked   map[string]bool
	FindExch []int
}

type renderer struct {
	width int
	tools bool
	hl    *highlighter
	muted lipgloss.Style
	you   lipgloss.Style
	bot   lipgloss.Style
	red   color.Color
	green color.Color
	// delOn and addOn switch on the background tint of removed and added diff
	// lines.
	delOn, addOn    string
	markOn, markOff string
	dark            bool
	// plain skips Markdown: the secret scan pass reads masked values from the
	// raw text, where wrapping cannot split them.
	plain bool
}

const maxTextChars = 12000

// Render formats the newest opt.Exchanges exchanges of items, where an
// exchange starts at each user prompt.
func Render(items []Item, opt Options) Result {
	r := &renderer{
		width: max(opt.Width, 20),
		tools: opt.Tools,
		hl:    newHighlighter(opt.Dark, opt.Profile),
		muted: lipgloss.NewStyle().Foreground(TokMuted.Color(opt.Dark)),
		you:   lipgloss.NewStyle().Bold(true).Foreground(TokAccent.Color(opt.Dark)),
		bot:   lipgloss.NewStyle().Bold(true).Foreground(TokBot.Color(opt.Dark)),
		red:   TokRed.Color(opt.Dark),
		green: TokGreen.Color(opt.Dark),
	}
	r.dark = opt.Dark
	r.markOn, r.markOff = markSequences(lipgloss.NewStyle().Reverse(true).Foreground(r.red))
	r.delOn, _ = markSequences(lipgloss.NewStyle().Background(TokDelBg.Color(opt.Dark)))
	r.addOn, _ = markSequences(lipgloss.NewStyle().Background(TokAddBg.Color(opt.Dark)))

	total := 0
	for _, it := range items {
		if it.Kind == UserItem {
			total++
		}
	}
	start, hidden := 0, 0
	if opt.Exchanges > 0 && total > opt.Exchanges {
		hidden = total - opt.Exchanges
		seen := 0
		for i, it := range items {
			if it.Kind == UserItem {
				if seen == hidden {
					start = i
					break
				}
				seen++
			}
		}
	}

	var b strings.Builder
	line := 0
	if hidden > 0 {
		b.WriteString(r.muted.Render(fmt.Sprintf("↑ %d earlier exchanges — scroll to the top to load more", hidden)) + "\n\n")
		line = 2
	}
	var prompts []int
	lastWasTool := false
	for _, it := range items[start:] {
		out := r.item(it, &lastWasTool)
		if it.Kind == UserItem {
			prompts = append(prompts, line+1) // the item opens with a blank line
		}
		line += strings.Count(out, "\n")
		b.WriteString(out)
	}
	text, marks := r.finish(b.String())
	res := Result{Text: text, Hidden: hidden, Total: total, Marks: marks, Prompts: prompts}
	if opt.Scan {
		res.Masked, res.FindExch = scanItems(items, opt)
	}
	return res
}

// item renders one item; lastWasTool groups consecutive tool lines.
func (r *renderer) item(it Item, lastWasTool *bool) string {
	var b strings.Builder
	switch it.Kind {
	case UserItem:
		b.WriteString("\n" + r.you.Render("▌ You") + "\n" + r.markdown(it.Text) + "\n")
		*lastWasTool = false
	case AssistantItem:
		b.WriteString("\n" + r.bot.Render("▌ Claude") + "\n" + r.markdown(it.Text) + "\n")
		*lastWasTool = false
	case ToolItem:
		if !*lastWasTool {
			b.WriteString("\n")
		}
		b.WriteString(r.toolBlock(it) + "\n")
		*lastWasTool = true
	case ThinkingItem, ImageItem:
		if !*lastWasTool {
			b.WriteString("\n")
		}
		b.WriteString(r.muted.Faint(true).Render(marker(it)) + "\n")
		*lastWasTool = true
	case GapItem:
		b.WriteString("\n" + r.muted.Render(fmt.Sprintf("%s lines too large to show were skipped", it.Text)) + "\n")
		*lastWasTool = false
	case CompactItem:
		rule := strings.Repeat("─", max(r.width/2-14, 3))
		b.WriteString("\n" + r.muted.Render(rule+" conversation compacted "+rule) + "\n")
		*lastWasTool = false
	}
	return b.String()
}

// scanItems renders every item without Markdown styling and collects the
// masked forms and the exchanges that contain them.
func scanItems(items []Item, opt Options) (map[string]bool, []int) {
	r := &renderer{width: max(opt.Width, 20), tools: opt.Tools, hl: newHighlighter(opt.Dark, opt.Profile), plain: true}
	masked := map[string]bool{}
	var exch []int
	ord, lastWasTool := -1, false
	for _, it := range items {
		if it.Kind == UserItem {
			ord++
		}
		out := r.item(it, &lastWasTool)
		if !strings.Contains(out, secrets.MarkOpen) {
			continue
		}
		for _, part := range strings.Split(out, secrets.MarkOpen)[1:] {
			if before, _, ok := strings.Cut(part, secrets.MarkClose); ok {
				masked[before] = true
			}
		}
		if o := max(ord, 0); len(exch) == 0 || exch[len(exch)-1] != o {
			exch = append(exch, o)
		}
	}
	return masked, exch
}

func (r *renderer) markdown(s string) string {
	s = safe(s)
	if len(s) > maxTextChars {
		s = strings.ToValidUTF8(s[:maxTextChars], "") + "\n\n… (truncated, export shows the full text)"
	}
	if r.plain {
		return s
	}
	return strings.Trim(markdownRaw(s, r.width, r.dark), "\n")
}

var (
	mdMu    sync.Mutex
	mdCache = map[[2]int]*glamour.TermRenderer{}
)

// maxMDRenderers bounds the cached glamour renderers (width and theme).
const maxMDRenderers = 16

// Markdown renders md as styled terminal text wrapped to width. Renderers are
// shared per width and theme; on failure the input is returned unchanged.
func Markdown(md string, width int, dark bool) string {
	return strings.Trim(markdownRaw(md, max(width, 20), dark), "\n")
}

// markdownRaw renders md with the shared renderer of width and theme, keeping
// glamour's surrounding newlines. A glamour renderer is not safe for
// concurrent use, so the lock is held while it renders.
func markdownRaw(md string, width int, dark bool) string {
	warmStyles()
	d := 0
	style := "light"
	if dark {
		d, style = 1, "dark"
	}
	mdMu.Lock()
	defer mdMu.Unlock()
	r := mdCache[[2]int{width, d}]
	if r == nil {
		var err error
		r, err = glamour.NewTermRenderer(glamour.WithStandardStyle(style), glamour.WithWordWrap(max(width-2, 20)))
		if err != nil {
			return md
		}
		// Each resize gives a new width; the set is dropped rather than grown
		// without bound.
		if len(mdCache) >= maxMDRenderers {
			clear(mdCache)
		}
		mdCache[[2]int{width, d}] = r
	}
	out, err := r.Render(md)
	if err != nil {
		return md
	}
	return out
}

// markSequences returns the escape sequences that switch the style on and
// off around a masked secret.
func markSequences(st lipgloss.Style) (on, off string) {
	probe := st.Render("X")
	if before, after, ok := strings.Cut(probe, "X"); ok {
		return before, after
	}
	return "", ""
}

// finish turns the secret sentinels left by redaction into highlighting and
// returns the lines that contain one.
func (r *renderer) finish(s string) (string, []int) {
	if !strings.ContainsAny(s, secrets.MarkOpen+secrets.MarkClose) {
		return s, nil
	}
	lines := strings.Split(s, "\n")
	var marks []int
	for i, l := range lines {
		opens := strings.Count(l, secrets.MarkOpen)
		if opens > 0 {
			marks = append(marks, i)
		}
		l = strings.ReplaceAll(l, secrets.MarkOpen, r.markOn)
		l = strings.ReplaceAll(l, secrets.MarkClose, r.markOff)
		if opens > strings.Count(lines[i], secrets.MarkClose) {
			l += r.markOff
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n"), marks
}
