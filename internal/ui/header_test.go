package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const idTall = "99999999-0000-4000-8000-000000000009" // last exchange taller than the preview

// writeTallSession adds a session whose second exchange has a Bash tool call
// and whose last exchange is a long list, so the last prompt can sit at the
// top of the viewport.
func writeTallSession(t *testing.T, dir string) {
	t.Helper()
	var recs []map[string]any
	for i := range 3 {
		recs = append(recs,
			rec("user", tsAt(300+i*3), fmt.Sprintf("early question %d", i), nil),
			rec("assistant", tsAt(300+i*3), textBlocks(fmt.Sprintf("early answer %d", i)), nil))
		if i == 1 {
			recs = append(recs, rec("assistant", tsAt(300+i*3), []map[string]any{{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "ls", "description": "List files"}}}, nil))
		}
	}
	var list []string
	for i := range 80 {
		list = append(list, fmt.Sprintf("- item %d", i))
	}
	recs = append(recs,
		rec("user", tsAt(320), "final question", nil),
		rec("assistant", tsAt(320), textBlocks(strings.Join(list, "\n")), nil))
	writeJSONL(t, filepath.Join(dir, "projects", "-tmp-demo", idTall+".jsonl"), recs...)
}

func newTallHarness(t *testing.T, w, h int) *harness {
	t.Helper()
	dir := copyFixtures(t)
	writeTallSession(t, dir)
	hs := newHarness(t, dir, w, h)
	hs.goTo(idTall)
	return hs
}

// topLine is the stripped content line shown in the first viewport row.
func (h *harness) topLine() string {
	m := h.model()
	return ansi.Strip(strings.Split(m.vp.GetContent(), "\n")[m.vp.YOffset()])
}

func TestHeaderLinesAndOmission(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	hdr := p.previewHeader()
	// Cost, compactions and PR are all absent: the second line is omitted.
	if len(hdr) != 3 {
		t.Fatalf("header = %q, want first line, counts line and separator", hdr)
	}
	if !strings.HasSuffix(hdr[0], " · "+idP) || !strings.Contains(hdr[0], filepath.Base(p.cwd)) {
		t.Errorf("first line = %q", hdr[0])
	}
	if !strings.HasPrefix(hdr[1], "2 agents (A) · 2 links (L) · ⚠ 2 secrets") {
		t.Errorf("counts line = %q", hdr[1])
	}
	if strings.Trim(hdr[2], "━") != "" {
		t.Errorf("separator = %q", hdr[2])
	}
	for _, gone := range []string{"v2.", "messages", "last cwd", "Explore", "live session"} {
		if strings.Contains(strings.Join(hdr, "\n"), gone) {
			t.Errorf("header still carries %q", gone)
		}
	}

	m := p.model()
	pal := newPalette(true)
	s := *m.current()
	s.GitBranch, s.CostUSD, s.Compactions, s.PR = "feature/x", 1.5, 1, "org/repo#7"
	if got := ansi.Strip(m.sessionLine(pal, &s, 120)); !strings.Contains(got, " · feature/x · "+idP) {
		t.Errorf("first line with a branch = %q", got)
	}
	if got := ansi.Strip(m.metaLine(pal, &s, 120)); got != "$1.50 API est. · 1 compaction · PR org/repo#7" {
		t.Errorf("meta line = %q", got)
	}
	s.CostUSD, s.PR = 0, ""
	s.Compactions = 3
	if got := ansi.Strip(m.metaLine(pal, &s, 120)); got != "3 compactions" {
		t.Errorf("meta line with one part = %q", got)
	}
	s.Compactions = 0
	if got := m.metaLine(pal, &s, 120); got != "" {
		t.Errorf("empty meta line = %q", got)
	}
}

func TestHeaderTruncationPriority(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	m := p.model()
	s := m.current()
	pal := newPalette(true)
	line := func(w int) string { return ansi.Strip(m.countsLine(pal, s, w)) }

	full := line(300)
	if !strings.Contains(full, "⚠ 2 secrets: ") || !strings.Contains(full, "×1") || !strings.HasSuffix(full, "(n/N)") {
		t.Fatalf("full counts line = %q", full)
	}
	noRules := line(ansi.StringWidth(full) - 1)
	if strings.Contains(noRules, "secrets:") || !strings.Contains(noRules, "2 agents (A)") || !strings.HasSuffix(noRules, "(n/N)") {
		t.Errorf("the rule list goes first: %q", noRules)
	}
	noHints := line(ansi.StringWidth(noRules) - 1)
	if noHints != "2 agents · 2 links · ⚠ 2 secrets" {
		t.Errorf("the hints go second: %q", noHints)
	}
	cut := line(ansi.StringWidth(noHints) - 1)
	if !strings.HasSuffix(cut, "…") || ansi.StringWidth(cut) > ansi.StringWidth(noHints)-1 {
		t.Errorf("the last resort is a cut with an ellipsis: %q", cut)
	}
	for _, w := range []int{1, 5, 12, 30, 60} {
		for _, l := range []string{line(w), ansi.Strip(m.sessionLine(pal, s, w)), ansi.Strip(m.metaLine(pal, s, w))} {
			if ansi.StringWidth(l) > w {
				t.Errorf("width %d: %q is %d cells", w, l, ansi.StringWidth(l))
			}
		}
	}
	// A long directory gives up its beginning and keeps branch and id.
	long := *s
	long.Cwd, long.GitBranch = "/very/long/directory/"+strings.Repeat("deep/", 12)+"leaf", "main"
	got := ansi.Strip(m.sessionLine(pal, &long, 50))
	if ansi.StringWidth(got) > 50 || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, " · main · "+idP) {
		t.Errorf("first line = %q", got)
	}
	// Without room for the directory the branch goes first, and the id is cut only when it alone does not fit.
	if got := ansi.Strip(m.sessionLine(pal, &long, len(idP)+ansi.StringWidth(" · main · "))); got != "main · "+idP {
		t.Errorf("narrow first line = %q", got)
	}
	if got := ansi.Strip(m.sessionLine(pal, &long, len(idP))); got != idP {
		t.Errorf("id-only first line = %q", got)
	}
	if got := ansi.Strip(m.sessionLine(pal, &long, len(idP)-1)); !strings.HasSuffix(got, "…") || ansi.StringWidth(got) != len(idP)-1 {
		t.Errorf("cut id first line = %q", got)
	}

	// Scanning shows a muted note; without a scan there is no secrets part.
	delete(m.sec.reports, m.sessionByID(idP).Key())
	m.sec.running = true
	if got := ansi.Strip(m.countsLine(pal, s, 300)); !strings.HasSuffix(got, "secrets: scanning…") {
		t.Errorf("scanning line = %q", got)
	}
	m.sec.ch = nil
	if got := ansi.Strip(m.countsLine(pal, s, 300)); strings.Contains(got, "secrets") {
		t.Errorf("secrets disabled but the line says %q", got)
	}
}

func TestHeaderHeightByPane(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	for _, c := range []struct{ h, hdr int }{{40, 3}, {17, 3}, {14, 2}, {10, 0}} {
		p.send(tea.WindowSizeMsg{Width: 140, Height: c.h})
		m := p.model()
		_, _, _, ph := m.layout()
		if len(m.hdr) != c.hdr {
			t.Errorf("height %d (pane %d): %d header rows, want %d", c.h, ph, len(m.hdr), c.hdr)
		}
		if m.vp.Height() != max(ph-2-len(m.hdr), 1) {
			t.Errorf("height %d: viewport %d rows with a %d row header in a %d row pane", c.h, m.vp.Height(), len(m.hdr), ph)
		}
	}
	// The pane keeps its height: the header and the viewport fill the borders.
	p.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	if got := strings.Count(p.screen(), "\n") + 1; got != 40 {
		t.Errorf("screen has %d rows", got)
	}
}

func TestAgentHeaderIsCompact(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("A", "enter")
	hdr := p.previewHeader()
	if len(hdr) != 3 || !strings.HasPrefix(hdr[0], "Explore · Map the repo · agent aaa111 · ") {
		t.Fatalf("agent header = %q", hdr)
	}
	if !strings.HasPrefix(hdr[1], "⚠ 2 secrets in this agent") {
		t.Errorf("agent secrets line = %q", hdr[1])
	}
	m := p.model()
	m.sub.agent.Description = strings.Repeat("a long task ", 20)
	pal := newPalette(true)
	got := ansi.Strip(m.agentHeaderLines(pal, m.current(), 60)[0])
	if ansi.StringWidth(got) > 60 || !strings.Contains(got, "…") || !strings.HasPrefix(got, "Explore · a long task") || !strings.Contains(got, "· agent aaa111") {
		t.Errorf("the task is the part that gets cut: %q", got)
	}
	p.send(tea.WindowSizeMsg{Width: 140, Height: 14})
	if n := len(p.previewHeader()); n != 2 {
		t.Errorf("short pane: %d agent header rows, want the first line and the separator", n)
	}
	if strings.Contains(strings.Join(p.previewHeader(), "\n"), "⚠") {
		t.Error("short pane kept the secrets line")
	}
}

func TestFindingsBlockAtTopOfBody(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	h.gotoSecretSession()
	m := h.model()
	lines := strings.Split(h.previewContent(), "\n")
	if !strings.HasPrefix(lines[0], "⚠ Secrets in this session: 4") {
		t.Fatalf("first body line = %q", lines[0])
	}
	if m.sec.markBase == 0 || m.sec.markBase > len(lines) {
		t.Fatalf("mark base %d", m.sec.markBase)
	}
	block := strings.Join(lines[:m.sec.markBase], "\n")
	for _, want := range []string{"n/N jump: 1 · listed only: 3", "(listed only)", "×1", "subagent agent-1", "tool-result out.txt"} {
		if !strings.Contains(block, want) {
			t.Errorf("block lacks %q:\n%s", want, block)
		}
	}
	// g shows it; the jump marks stay on the transcript lines.
	h.press("tab", "g")
	if h.model().vp.YOffset() != 0 {
		t.Fatal("g does not reach the findings block")
	}
	for _, mk := range h.model().sec.marks {
		if mk+m.sec.markBase < m.sec.markBase {
			t.Errorf("mark %d inside the block", mk)
		}
	}
}

func TestInitialPositionAtLastPrompt(t *testing.T) {
	t.Parallel()
	h := newTallHarness(t, 140, 40)
	m := h.model()
	if m.hidden != 0 || m.vp.TotalLineCount() <= m.vp.Height() {
		t.Fatalf("fixture must overflow the viewport: %d lines in %d rows", m.vp.TotalLineCount(), m.vp.Height())
	}
	if m.vp.YOffset() == 0 || !strings.Contains(h.topLine(), "▌ You") {
		t.Fatalf("offset %d, top line %q", m.vp.YOffset(), h.topLine())
	}
	if next := strings.Split(h.previewContent(), "\n")[m.vp.YOffset()+1]; !strings.Contains(next, "final question") {
		t.Errorf("line after the top = %q", next)
	}
	if want := m.pos.base + m.pos.prompts[len(m.pos.prompts)-1]; m.vp.YOffset() != want {
		t.Errorf("offset %d, want %d", m.vp.YOffset(), want)
	}
	// The indicators count the viewport only: the header rows are not lines.
	sc := m.previewScroll()
	if sc.above != m.vp.YOffset() || sc.below != m.vp.TotalLineCount()-m.vp.YOffset()-m.vp.Height() {
		t.Errorf("scroll info %+v with offset %d of %d", sc, m.vp.YOffset(), m.vp.TotalLineCount())
	}
	if !strings.Contains(h.screen(), fmt.Sprintf("▲ %d", m.vp.YOffset())) {
		t.Errorf("no ▲ %d in the border", m.vp.YOffset())
	}

	h.press("tab", "G")
	if !h.model().vp.AtBottom() {
		t.Error("G does not reach the bottom")
	}
	h.press("g")
	if h.model().vp.YOffset() != 0 {
		t.Error("g does not reach the top")
	}
}

func TestInitialPositionShortContentAndWindow(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 40)
	if m := h.model(); m.vp.TotalLineCount() > m.vp.Height() || m.vp.YOffset() != 0 {
		t.Errorf("a session shorter than the viewport starts at the top: offset %d", m.vp.YOffset())
	}

	// A long session loads its newest exchanges; its last prompt is on screen
	// and scrolling past the top still loads older exchanges.
	dir := copyFixtures(t)
	id := writeLong(t, dir, 100)
	h = newHarness(t, dir, 140, 40)
	h.goTo(id)
	m := h.model()
	if m.hidden == 0 {
		t.Fatal("expected hidden exchanges")
	}
	last := m.pos.base + m.pos.prompts[len(m.pos.prompts)-1]
	if y := m.vp.YOffset(); y > last || y+m.vp.Height() <= last || !strings.Contains(strings.Join(strings.Split(h.previewContent(), "\n")[last:], "\n"), "question number 99") {
		t.Errorf("offset %d does not show the last prompt at line %d", y, last)
	}
	h.press("tab", "g")
	if h.model().hidden != 0 || h.model().vp.YOffset() != 0 {
		t.Errorf("g must load everything and reach the top: hidden %d offset %d", h.model().hidden, h.model().vp.YOffset())
	}
	// Moving away and back starts at the last prompt again.
	h.press("tab", "j", "k")
	if m := h.model(); m.hidden == 0 || m.vp.YOffset() == 0 {
		t.Errorf("returning to the session: hidden %d offset %d", m.hidden, m.vp.YOffset())
	}
}

func TestLoadMoreStillWorksFromTheInitialPosition(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	id := writeLong(t, dir, 100)
	h := newHarness(t, dir, 140, 40)
	h.goTo(id)
	h.press("tab")
	hidden := h.model().hidden
	for i := 0; i < 400 && h.model().hidden == hidden; i++ {
		h.press("pgup")
	}
	if h.model().hidden >= hidden {
		t.Fatalf("scrolling past the top did not load older exchanges (hidden %d)", h.model().hidden)
	}
}

func TestToolsToggleKeepsPosition(t *testing.T) {
	t.Parallel()
	h := newTallHarness(t, 140, 40)
	h.press("tab", "j", "j", "j")
	y, top := h.model().vp.YOffset(), h.topLine()
	h.press("t")
	m := h.model()
	if m.vp.YOffset() <= y {
		t.Errorf("tool lines above the position must push the offset down: %d then %d", y, m.vp.YOffset())
	}
	if h.topLine() != top {
		t.Errorf("t moved the content: %q then %q", top, h.topLine())
	}
	h.press("t")
	if h.model().vp.YOffset() != y || h.topLine() != top {
		t.Errorf("second t: offset %d, want %d", h.model().vp.YOffset(), y)
	}

	// Scrolled into an earlier exchange, the position follows that exchange.
	h.press("g")
	h.press("pgdown")
	top = h.topLine()
	h.press("t")
	if h.topLine() != top {
		t.Errorf("t in an earlier exchange moved the content: %q then %q", top, h.topLine())
	}

	// A resize keeps the position as well.
	h.press("G")
	h.press("k", "k")
	top = h.topLine()
	h.send(tea.WindowSizeMsg{Width: 140, Height: 36})
	if h.topLine() != top {
		t.Errorf("resize moved the content: %q then %q", top, h.topLine())
	}
}

func TestFindingJumpsFromInitialPosition(t *testing.T) {
	t.Parallel()
	h, v, _ := newSecretsHarness(t)
	h.gotoSecretSession()
	h.press("t")
	m := h.model()
	if len(m.sec.marks) != 2 {
		t.Fatalf("marks = %v", m.sec.marks)
	}
	if !m.vp.AtBottom() {
		t.Fatal("the short last exchange leaves the preview at the bottom")
	}
	// Both findings sit above the last prompt: n has nothing later, N lands on
	// the closest earlier one and the next N on the first.
	h.press("n")
	if !strings.Contains(h.model().message, "no later finding") {
		t.Errorf("n from the last prompt: %q", h.model().message)
	}
	line := func() string {
		m := h.model()
		return strings.Split(h.previewContent(), "\n")[m.vp.YOffset()+jumpOffset]
	}
	h.press("N")
	if !strings.Contains(line(), v.gh[:4]+"…") {
		t.Errorf("first N lands on %q", line())
	}
	h.press("N")
	if !strings.Contains(line(), v.aws[:4]+"…") {
		t.Errorf("second N lands on %q", line())
	}
	h.press("n")
	if !strings.Contains(line(), v.gh[:4]+"…") {
		t.Errorf("n lands on %q", line())
	}
}

func TestSelectionOffsetsBelowHeader(t *testing.T) {
	t.Parallel()
	e := newSelHarness(t, ":0", "xclip")
	e.setPreview(numbered(100))
	m := e.model()
	cr := m.contentRect()
	_, prev := m.paneRects()
	hdr := len(m.hdr)
	if hdr == 0 || cr.y != prev.y+1+hdr {
		t.Fatalf("content starts at row %d, pane at %d with %d header rows", cr.y, prev.y, hdr)
	}

	// A press on a header row only focuses the preview.
	e.send(tea.KeyPressMsg{Code: tea.KeyTab})
	e.send(tea.KeyPressMsg{Code: tea.KeyTab})
	e.send(tea.MouseClickMsg{X: cr.x + 2, Y: cr.y - 1, Button: tea.MouseLeft})
	if m := e.model(); m.sel.anchored || !m.previewFocus {
		t.Errorf("header press: anchored=%v focus=%v", m.sel.anchored, m.previewFocus)
	}
	e.send(tea.MouseMotionMsg{X: cr.x + 8, Y: cr.y + 3, Button: tea.MouseLeft})
	e.send(tea.MouseReleaseMsg{X: cr.x + 8, Y: cr.y + 3, Button: tea.MouseLeft})
	if len(e.clipCalls()) != 0 || e.model().sel.visible() {
		t.Error("a drag that started on the header selected text")
	}

	// A selection holds content lines only, whatever the header shows.
	e.selectBetween(0, 0, 6, 2)
	got := e.clipCalls()
	if len(got) == 0 || got[0].stdin != "row 000\nrow 001\nrow 002" {
		t.Fatalf("copied %v", got)
	}

	// The highlight covers content rows and leaves the header rows alone.
	e.setPreview(numbered(100))
	e.selectBetween(0, 0, 6, 2)
	rows := strings.Split(e.model().View().Content, "\n")
	for i := range hdr {
		if strings.Contains(rows[prev.y+1+i], "\x1b[7m") {
			t.Errorf("header row %d is highlighted", i)
		}
	}
	if !strings.Contains(rows[cr.y], "\x1b[7m") {
		t.Error("first content row is not highlighted")
	}

	// Dragging up into the header scrolls the preview up, like leaving the top.
	e.setPreview(numbered(100))
	mm := e.m.(Model)
	mm.vp.SetYOffset(20)
	e.m = mm
	x, y := e.at(2, 4)
	e.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	e.send(tea.MouseMotionMsg{X: x, Y: cr.y - 1, Button: tea.MouseLeft})
	if m := e.model(); m.vp.YOffset() >= 20 || m.sel.head.line >= 20 {
		t.Errorf("drag into the header must auto-scroll up: offset %d head %+v", m.vp.YOffset(), m.sel.head)
	}
	e.send(tea.MouseReleaseMsg{X: x, Y: cr.y - 1, Button: tea.MouseLeft})
}

func TestWheelOverHeaderScrollsPreview(t *testing.T) {
	t.Parallel()
	h := newTallHarness(t, 140, 40)
	m := h.model()
	_, prev := m.paneRects()
	y := m.vp.YOffset()
	h.wheel(prev.x+5, prev.y+1, true)
	if got := h.model().vp.YOffset(); got != y-wheelLineStep {
		t.Errorf("wheel up over the header: offset %d, want %d", got, y-wheelLineStep)
	}
	h.wheel(prev.x+5, prev.y+1, false)
	if got := h.model().vp.YOffset(); got != y {
		t.Errorf("wheel down over the header: offset %d, want %d", got, y)
	}
	if h.model().previewFocus {
		t.Error("the wheel must not move the focus")
	}
	// A click on the header focuses the pane and does nothing else.
	h.click(prev.x+5, prev.y+1)
	if !h.model().previewFocus || h.model().vp.YOffset() != y || h.model().sel.anchored {
		t.Error("a header click only focuses the preview")
	}
}

func TestSecretsArrivingKeepThePosition(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	v := newSecretValues()
	writeSecretSession(t, dir, v)
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true,
		Secrets: true, SecretsCache: filepath.Join(t.TempDir(), "secrets.json")}, sessions)
	h := &harness{t: t, m: m}
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	h.gotoSecretSession()
	if !strings.Contains(strings.Join(h.previewHeader(), "\n"), "secrets: scanning…") {
		t.Fatalf("header = %q", h.previewHeader())
	}
	before := h.topLine()
	h.run(h.m.Init())
	if got := h.topLine(); got != before {
		t.Errorf("the findings block pushed the content: %q then %q", before, got)
	}
	if !strings.Contains(strings.Join(h.previewHeader(), "\n"), "⚠ 4 secrets") {
		t.Errorf("header = %q", h.previewHeader())
	}
}
