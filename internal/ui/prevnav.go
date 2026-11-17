package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"cc-resume/internal/transcript"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// hitOn and hitOff switch reverse video on and off around a search match
// without touching any other attribute.
const (
	hitOn  = "\x1b[7m"
	hitOff = "\x1b[27m"
)

// hitState is the full-text search match navigation of the preview: query is
// the normalized query highlighted in the rendered transcript, lines the
// rendered lines holding a match (relative to the transcript text) and exch
// the ordinals of every exchange of the whole transcript with a match.
type hitState struct {
	query string
	lines []int
	exch  []int
	// cached is the last computation of exch, for the content and query exchKey
	// names.
	cached  []int
	exchKey string
	// mark is the line last jumped to, valid while the viewport sits at markAt.
	mark, markAt int
	// opened is the content already opened at its first match, so a re-render
	// of it keeps the reader's position.
	opened string
	// want is one more than the ordinal of the oldest exchange the opening
	// needs rendered, or 0; first marks an opening that waits for those exchanges.
	want    int
	first   bool
	pending *pendingJump
}

// pendingPrompt is a "[" jump waiting for older exchanges to be rendered.
type pendingPrompt struct {
	old int // prompts of the window before it grew
}

// normalizeQuery is the query as the full-text search compares it
// (store.SearchContentCounted): trimmed and lowercased.
func normalizeQuery(q string) string { return strings.ToLower(strings.TrimSpace(q)) }

// hitExchanges lists the ordinals of the exchanges whose user or assistant
// text contains q, the same text and comparison the full-text search uses; text
// before the first prompt belongs to exchange 0.
func hitExchanges(items []transcript.Item, q string) []int {
	var out []int
	ord := -1
	for _, it := range items {
		if it.Kind == transcript.UserItem {
			ord++
		}
		if it.Kind != transcript.UserItem && it.Kind != transcript.AssistantItem {
			continue
		}
		if strings.Contains(strings.ToLower(it.Text), q) {
			if o := max(ord, 0); len(out) == 0 || out[len(out)-1] != o {
				out = append(out, o)
			}
		}
	}
	return out
}

// scanCells walks s calling fn for every escape sequence (cell false) and for
// every printed rune (cell true); fn gets the byte range of the item.
func scanCells(s string, fn func(from, to int, r rune, cell bool)) {
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			j := escapeEnd(s, i)
			fn(i, j, 0, false)
			i = j
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		fn(i, i+n, r, true)
		i += n
	}
}

// escapeEnd is the index after the escape sequence that starts at s[i]: a CSI
// up to its final byte, an OSC up to BEL or ST, or two bytes otherwise.
func escapeEnd(s string, i int) int {
	if i+1 >= len(s) {
		return len(s)
	}
	switch s[i+1] {
	case '[':
		for j := i + 2; j < len(s); j++ {
			if s[j] >= 0x40 && s[j] <= 0x7e {
				return j + 1
			}
		}
	case ']':
		for j := i + 2; j < len(s); j++ {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
		}
	default:
		return i + 2
	}
	return len(s)
}

// isChromeLine reports whether line is a label or banner the renderer adds
// around the conversation rather than conversation text.
func isChromeLine(line string) bool {
	t := strings.TrimSpace(ansi.Strip(line))
	return t == "▌ You" || t == "▌ Claude" || (strings.HasPrefix(t, "↑ ") && strings.Contains(t, "earlier exchanges"))
}

// highlightLine marks every match of the lowercase query q in line with
// reverse video and reports whether there was one. The match is found in the
// printed runes only, so escape sequences never match, and the mark is
// re-opened after each style change inside the match.
func highlightLine(line, q string) (string, bool) {
	qr := []rune(q)
	if len(qr) == 0 {
		return line, false
	}
	var vis []rune
	scanCells(line, func(_, _ int, r rune, cell bool) {
		if cell {
			vis = append(vis, lowerRune(r))
		}
	})
	type span struct{ from, to int }
	var spans []span
	for i := 0; i+len(qr) <= len(vis); {
		if runesEqual(vis[i:i+len(qr)], qr) {
			spans = append(spans, span{i, i + len(qr)})
			i += len(qr)
			continue
		}
		i++
	}
	if len(spans) == 0 {
		return line, false
	}
	var b strings.Builder
	k, si, open := 0, 0, false
	scanCells(line, func(from, to int, _ rune, cell bool) {
		if !cell {
			b.WriteString(line[from:to])
			if open && line[to-1] == 'm' {
				b.WriteString(hitOn)
			}
			return
		}
		if open && k == spans[si].to {
			b.WriteString(hitOff)
			open = false
			si++
		}
		if !open && si < len(spans) && k == spans[si].from {
			b.WriteString(hitOn)
			open = true
		}
		b.WriteString(line[from:to])
		k++
	})
	if open {
		b.WriteString(hitOff)
	}
	return b.String(), true
}

func lowerRune(r rune) rune { return unicode.ToLower(r) }

func runesEqual(a, b []rune) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// highlightHits marks the matches of the active search in the rendered text
// and returns it with the lines that hold one. A line holding a masked secret
// is left as rendered, so no mark ever lands in or next to masked text.
func highlightHits(text, q string, secretLines []int) (string, []int) {
	if q == "" {
		return text, nil
	}
	skip := make(map[int]bool, len(secretLines))
	for _, l := range secretLines {
		skip[l] = true
	}
	lines := strings.Split(text, "\n")
	var hits []int
	for i, l := range lines {
		if skip[i] || isChromeLine(l) {
			continue
		}
		if out, ok := highlightLine(l, q); ok {
			lines[i] = out
			hits = append(hits, i)
		}
	}
	return strings.Join(lines, "\n"), hits
}

// activeHitQuery is the normalized full-text query the preview of s
// highlights: the search must have finished with s among its hits, and the
// subagent view is not searched.
func (m *Model) activeHitQuery(sessionKey string) string {
	if m.sub != nil || m.searchQuery == "" || m.searching || !m.searchHits[sessionKey] {
		return ""
	}
	return normalizeQuery(m.searchQuery)
}

// hitExchangesOf is the match exchanges of the loaded items of what the
// preview shows, computed once per content and query.
func (m *Model) hitExchangesOf(itemKey, q string) []int {
	key := itemKey + "|" + q
	if m.hit.exchKey == key {
		return m.hit.cached
	}
	items, _ := m.itemCache.get(itemKey)
	if len(items) == 0 {
		return nil
	}
	m.hit.cached, m.hit.exchKey = hitExchanges(items, q), key
	return m.hit.cached
}

// landOnFirstHit places a freshly opened search result at its first match and
// reports whether it did. When the first matching exchange is older than the
// rendered window it asks for the window to grow (hit.want), which the caller
// runs through hitReload.
func (m *Model) landOnFirstHit(itemKey string, res transcript.Result) bool {
	key := itemKey + "|" + m.hit.query
	if m.hit.query == "" || m.hit.opened == key || (len(m.hit.lines) == 0 && len(m.hit.exch) == 0) {
		return false
	}
	m.hit.opened = key
	if len(m.hit.exch) > 0 && m.hit.exch[0] < m.hidden {
		m.hit.want = m.hit.exch[0] + 1
		m.vp.GotoTop()
		return true
	}
	m.landOnHitFrom(res)
	return true
}

// landOnHitFrom scrolls to the first match line inside the first matching
// exchange, or to that exchange's prompt when it shows no marked line.
func (m *Model) landOnHitFrom(res transcript.Result) {
	from := 0
	if len(m.hit.exch) > 0 {
		if i := m.hit.exch[0] - m.hidden; i >= 0 && i < len(res.Prompts) {
			from = res.Prompts[i]
		}
	}
	target := from
	for _, l := range m.hit.lines {
		if l >= from {
			target = l
			break
		}
	}
	m.vp.SetYOffset(max(m.pos.base+target-jumpOffset, 0))
	m.hit.mark, m.hit.markAt = m.pos.base+target, m.vp.YOffset()
}

// hitReload grows the rendered window to the oldest exchange the opening of a
// search result needs and renders again; it returns nil when nothing is wanted.
func (m *Model) hitReload() tea.Cmd {
	if m.hit.want == 0 {
		return nil
	}
	w := m.hit.want - 1
	m.hit.want, m.hit.first = 0, true
	m.prevLines = m.vp.TotalLineCount()
	m.loadingMore = true
	m.exchanges = max(m.sec.exchTotal-w, m.exchanges+1)
	return m.requestPreview(false)
}

// finishHitJump lands the jumps that waited for older exchanges: the opening
// at the first match, and a ctrl+p that crossed the top of the window.
func (m *Model) finishHitJump(res transcript.Result) {
	if m.hit.first {
		m.hit.first = false
		m.landOnHitFrom(res)
	}
	p := m.hit.pending
	if p == nil {
		return
	}
	m.hit.pending = nil
	added := len(m.hit.lines) - p.oldMarks
	if added <= 0 {
		m.info("no earlier match")
		return
	}
	target := m.hit.lines[added-1] + m.pos.base
	m.vp.SetYOffset(max(target-jumpOffset, 0))
	m.hit.mark, m.hit.markAt = target, m.vp.YOffset()
}

// olderHit is the ordinal of the newest matching exchange older than the
// rendered window, or -1.
func (m *Model) olderHit() int {
	best := -1
	for _, o := range m.hit.exch {
		if o < m.hidden {
			best = o
		}
	}
	return best
}

// jumpHit scrolls the preview to the next (dir 1) or previous (dir -1) match
// of the full-text search; a previous one in an exchange older than the
// rendered window makes the window grow first.
func (m Model) jumpHit(dir int) (tea.Model, tea.Cmd) {
	if m.hit.query == "" || m.loading {
		m.info("no full-text search match here (/ then tab runs one)")
		return m, nil
	}
	older := m.olderHit()
	if len(m.hit.lines) == 0 && older < 0 {
		m.info("no match in the transcript text")
		return m, nil
	}
	cur := m.vp.YOffset() + jumpOffset
	if m.vp.YOffset() == m.hit.markAt && m.hit.markAt >= 0 && m.hit.mark >= 0 {
		cur = m.hit.mark
	}
	target := -1
	for _, rel := range m.hit.lines {
		abs := rel + m.pos.base
		if dir > 0 && abs > cur {
			target = abs
			break
		}
		if dir < 0 && abs < cur {
			target = abs
		}
	}
	if target < 0 {
		if dir < 0 && older >= 0 {
			m.hit.pending = &pendingJump{oldMarks: len(m.hit.lines)}
			m.prevLines = m.vp.TotalLineCount()
			m.loadingMore = true
			m.exchanges = max(m.sec.exchTotal-older, m.exchanges+1)
			return m.preview(false)
		}
		if dir > 0 {
			m.info("no later match")
		} else {
			m.info("no earlier match")
		}
		return m, nil
	}
	m.vp.SetYOffset(max(target-jumpOffset, 0))
	m.hit.mark, m.hit.markAt = target, m.vp.YOffset()
	return m, nil
}

// jumpPrompt scrolls the preview to the next (dir 1) or previous (dir -1) user
// prompt; a previous one in an exchange older than the rendered window makes
// the window grow first.
func (m Model) jumpPrompt(dir int) (tea.Model, tea.Cmd) {
	s := m.current()
	if s == nil || m.loading || m.pos.key != m.itemKey(s) {
		return m, nil
	}
	y := m.vp.YOffset()
	target := -1
	for _, l := range m.pos.prompts {
		abs := l + m.pos.base
		if dir > 0 && abs > y {
			target = abs
			break
		}
		if dir < 0 && abs < y {
			target = abs
		}
	}
	if target >= 0 {
		m.vp.SetYOffset(target)
		if m.vp.YOffset() != y {
			return m, nil
		}
	}
	if dir < 0 && target < 0 && m.hidden > 0 {
		m.promptJump = &pendingPrompt{old: len(m.pos.prompts)}
		m.prevLines = m.vp.TotalLineCount()
		m.loadingMore = true
		m.exchanges += moreExchanges
		return m.preview(false)
	}
	if dir > 0 {
		m.info("no later prompt")
	} else {
		m.info("no earlier prompt")
	}
	return m, nil
}

// finishPromptJump lands a "[" that waited for older exchanges on the prompt
// just before the ones shown before.
func (m *Model) finishPromptJump(res transcript.Result) {
	p := m.promptJump
	if p == nil {
		return
	}
	m.promptJump = nil
	added := len(res.Prompts) - p.old
	if added <= 0 {
		m.info("no earlier prompt")
		return
	}
	m.vp.SetYOffset(m.pos.base + res.Prompts[added-1])
}
