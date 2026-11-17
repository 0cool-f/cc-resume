package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"
	"cc-resume/internal/transcript"

	"github.com/charmbracelet/x/ansi"
)

const needleSession = "ffffffff-0000-4000-8000-000000000006"

// writeNeedle adds a session of n exchanges whose answers at the exchanges in
// at contain the word "needle", and returns its id.
func writeNeedle(t *testing.T, dir string, n int, at ...int) string {
	t.Helper()
	proj := filepath.Join(dir, "projects", "-tmp-needle")
	os.MkdirAll(proj, 0o755)
	var b strings.Builder
	for i := range n {
		ts := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05.000Z")
		ans := fmt.Sprintf("plain answer %d", i)
		for _, a := range at {
			if a == i {
				ans = fmt.Sprintf("the Needle is here %d", i)
			}
		}
		u, _ := json.Marshal(map[string]any{"type": "user", "timestamp": ts, "cwd": "/tmp/needle", "sessionId": needleSession,
			"message": map[string]any{"role": "user", "content": fmt.Sprintf("question %d", i)}})
		a, _ := json.Marshal(map[string]any{"type": "assistant", "timestamp": ts, "cwd": "/tmp/needle", "sessionId": needleSession,
			"message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": ans}}}})
		b.Write(u)
		b.WriteByte('\n')
		b.Write(a)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(proj, needleSession+".jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return needleSession
}

// gotoSession moves the cursor to the session id.
func (h *harness) gotoSession(id string) {
	h.t.Helper()
	h.press("g")
	for i := 0; i < 60 && h.curID() != id; i++ {
		h.press("j")
	}
	if h.curID() != id {
		h.t.Fatalf("cannot reach %s, cursor on %s", id, h.curID())
	}
}

// topLines are the plain preview lines from the top row of the viewport.
func (h *harness) topLines(n int) []string {
	m := h.model()
	lines := strings.Split(h.previewContent(), "\n")
	y := m.vp.YOffset()
	return lines[y:min(y+n, len(lines))]
}

var promptNum = regexp.MustCompile(`question( number)? (\d+)`)

// topPrompt is the number of the prompt that starts at the top row of the
// viewport, or -1 when the top row is not a prompt label.
func (h *harness) topPrompt() int {
	l := h.topLines(2)
	if len(l) < 2 || !strings.Contains(l[0], "▌ You") {
		return -1
	}
	mm := promptNum.FindStringSubmatch(l[1])
	if mm == nil {
		return -1
	}
	n, _ := strconv.Atoi(mm[2])
	return n
}

func TestPromptJumpWithinWindow(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	id := writeLong(t, dir, 120)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 160, 45)
	h.gotoSession(id)
	if got := h.model().hidden; got != 80 {
		t.Fatalf("hidden = %d, want 80", got)
	}
	h.press("[")
	k0 := h.topPrompt()
	if k0 < 100 || k0 > 118 {
		t.Fatalf("first [ lands on prompt %d", k0)
	}
	h.press("[")
	if got := h.topPrompt(); got != k0-1 {
		t.Errorf("second [ lands on prompt %d, want %d", got, k0-1)
	}
	h.press("]")
	if got := h.topPrompt(); got != k0 {
		t.Errorf("] lands on prompt %d, want %d", got, k0)
	}
	// The keys work with the preview focused too.
	h.press("tab", "[")
	if got := h.topPrompt(); got != k0-1 {
		t.Errorf("[ in the focused preview lands on prompt %d, want %d", got, k0-1)
	}
	for range 40 {
		h.press("]")
	}
	if !strings.Contains(h.model().message, "no later prompt") {
		t.Errorf("past the last prompt: %q", h.model().message)
	}
}

func TestPromptJumpLoadsOlderExchanges(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	id := writeLong(t, dir, 120)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 160, 45)
	h.gotoSession(id)
	h.press("[")
	k0 := h.topPrompt()
	for i := 1; i <= k0-70; i++ {
		h.press("[")
		if got := h.topPrompt(); got != k0-i {
			t.Fatalf("press %d lands on prompt %d, want %d (hidden %d, message %q)", i, got, k0-i, h.model().hidden, h.model().message)
		}
	}
	if h.model().hidden >= 80 {
		t.Errorf("older exchanges were not loaded: hidden %d", h.model().hidden)
	}
	// Down to the very first prompt, then nothing earlier.
	for range 130 {
		h.press("[")
	}
	if got := h.topPrompt(); got != 0 {
		t.Errorf("first prompt = %d", got)
	}
	if m := h.model(); m.hidden != 0 || !strings.Contains(m.message, "no earlier prompt") {
		t.Errorf("hidden %d message %q", m.hidden, m.message)
	}
}

func TestPromptJumpInSubagentView(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 40)
	for i := 0; h.curID() != idD && i < 10; i++ {
		h.press("j")
	}
	h.press("A", "enter")
	if h.model().sub == nil {
		t.Skip("fixture without an agent view")
	}
	h.press("[", "]")
	if h.model().sub == nil {
		t.Error("a prompt jump left the agent view")
	}
}

func TestPromptJumpWhileLoading(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 40)
	m := h.model()
	m.loading = true
	next, cmd := m.Update(keyMsg("]"))
	if cmd != nil || next.(Model).message != "" {
		t.Errorf("a jump while loading did something: %v %q", cmd, next.(Model).message)
	}
}

// searchContent runs the full-text search of q from the Sessions list and
// waits for its result.
func (h *harness) searchContent(q string) {
	h.t.Helper()
	h.press("/", "tab")
	h.typeText(q)
	h.press("enter")
}

// hitLine is the plain preview line at the reading row (jumpOffset rows below
// the top), and whether its styled text carries a search mark.
func (h *harness) hitLine() (string, bool) {
	m := h.model()
	styled := strings.Split(m.vp.GetContent(), "\n")
	i := m.vp.YOffset() + jumpOffset
	if i >= len(styled) {
		return "", false
	}
	return ansi.Strip(styled[i]), strings.Contains(styled[i], hitOn)
}

func TestSearchOpensAtFirstHitAndNavigates(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	id := writeNeedle(t, dir, 120, 5, 60, 110)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 160, 45)
	h.searchContent("needle")
	if h.curID() != id {
		t.Fatalf("cursor on %s, want the needle session", h.curID())
	}
	m := h.model()
	if m.hidden > 5 {
		t.Fatalf("the window does not reach the first hit: hidden %d", m.hidden)
	}
	if len(m.hit.exch) != 3 || m.hit.exch[0] != 5 {
		t.Fatalf("hit exchanges = %v", m.hit.exch)
	}
	line, marked := h.hitLine()
	if !strings.Contains(line, "Needle is here 5") || !marked {
		t.Fatalf("opens on %q (marked %v), want the first hit", line, marked)
	}
	h.press("ctrl+n")
	if line, marked := h.hitLine(); !strings.Contains(line, "is here 60") || !marked {
		t.Errorf("second hit on %q", line)
	}
	h.press("ctrl+n")
	if line, _ := h.hitLine(); !strings.Contains(line, "is here 110") {
		t.Errorf("third hit on %q", line)
	}
	h.press("ctrl+n")
	if !strings.Contains(h.model().message, "no later match") {
		t.Errorf("past the last hit: %q", h.model().message)
	}
	h.press("ctrl+p")
	if line, _ := h.hitLine(); !strings.Contains(line, "is here 60") {
		t.Errorf("previous hit on %q", line)
	}
	// The preview-focused help advertises the keys.
	h.press("tab")
	if !strings.Contains(h.screen(), "^n/^p match") {
		t.Error("the preview help does not list the match keys")
	}
}

func TestSearchHitPreviousLoadsOlderExchanges(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	id := writeNeedle(t, dir, 120, 5, 110)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 160, 45)
	h.searchContent("needle")
	if h.curID() != id {
		t.Fatalf("cursor on %s", h.curID())
	}
	// Back to the default window, as after clicking the row again.
	m := h.model()
	m.exchanges, m.keep = initialExchanges, nil
	next, cmd := m.preview(false)
	h.m = next
	h.run(cmd)
	if got := h.model().hidden; got != 80 {
		t.Fatalf("hidden = %d, want 80", got)
	}
	h.press("ctrl+p")
	if line, _ := h.hitLine(); !strings.Contains(line, "is here 110") || h.model().hidden != 80 {
		t.Fatalf("first ctrl+p on %q hidden %d", line, h.model().hidden)
	}
	h.press("ctrl+p")
	line, marked := h.hitLine()
	if !strings.Contains(line, "is here 5") || !marked || h.model().hidden > 5 {
		t.Errorf("ctrl+p across the window on %q (marked %v, hidden %d)", line, marked, h.model().hidden)
	}
	h.press("ctrl+p")
	if !strings.Contains(h.model().message, "no earlier match") {
		t.Errorf("before the first hit: %q", h.model().message)
	}
}

func TestSearchHitKeysWithoutSearch(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 40)
	h.press("ctrl+n")
	if !strings.Contains(h.model().message, "no full-text search match") {
		t.Errorf("message = %q", h.model().message)
	}
}

func TestSearchHighlightSkipsLabelsAndSecrets(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeNeedle(t, dir, 3, 1)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 160, 45)
	h.searchContent("claude")
	// "claude" occurs only in the label lines, which are never marked.
	if m := h.model(); len(m.hit.lines) != 0 {
		t.Errorf("label lines were marked: %v", m.hit.lines)
	}

	hs, v, _ := newSecretsHarness(t)
	hs.searchContent(v.aws)
	m := hs.model()
	if m.curKeyID() != secretSession {
		t.Fatalf("cursor on %s", m.curKeyID())
	}
	if len(m.hit.lines) != 0 {
		t.Errorf("a line with a masked secret was marked: %v", m.hit.lines)
	}
	if strings.Contains(m.vp.GetContent(), v.aws) {
		t.Error("the secret value reached the preview")
	}
	if strings.Contains(m.vp.GetContent(), hitOn+v.aws[:4]) {
		t.Error("a mark landed in masked text")
	}
}

func (m *Model) curKeyID() string {
	if s := m.current(); s != nil {
		return s.ID
	}
	return ""
}

func TestHighlightLine(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, in, q, want string
		ok                bool
	}{
		{"plain", "say Hello there", "hello", "say " + hitOn + "Hello" + hitOff + " there", true},
		{"twice", "aXa", "a", hitOn + "a" + hitOff + "X" + hitOn + "a" + hitOff, true},
		{"no match", "nothing", "zzz", "nothing", false},
		{"inside escape", "\x1b[31mred\x1b[0m", "31", "\x1b[31mred\x1b[0m", false},
		{"style inside match", "\x1b[1mfo\x1b[0mo bar", "foo",
			"\x1b[1m" + hitOn + "fo\x1b[0m" + hitOn + "o" + hitOff + " bar", true},
		{"wide chars", "日本語 テスト 日本", "テスト", "日本語 " + hitOn + "テスト" + hitOff + " 日本", true},
		{"unicode case", "ÉCOLE école", "école", hitOn + "ÉCOLE" + hitOff + " " + hitOn + "école" + hitOff, true},
		{"empty query", "abc", "", "abc", false},
	}
	for _, c := range cases {
		got, ok := highlightLine(c.in, c.q)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: highlightLine(%q, %q) = %q, %v; want %q, %v", c.name, c.in, c.q, got, ok, c.want, c.ok)
		}
	}
}

// The marked text keeps the same printed width as the plain line.
func TestHighlightKeepsWidth(t *testing.T) {
	t.Parallel()
	in := "\x1b[32m日本語 needle ok\x1b[0m"
	out, ok := highlightLine(in, "needle")
	if !ok || ansi.StringWidth(out) != ansi.StringWidth(in) {
		t.Errorf("width %d vs %d (%q)", ansi.StringWidth(out), ansi.StringWidth(in), out)
	}
}

// Matching uses the full-text search's comparison on the same text.
func TestHitExchangesMatchSearch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	id := writeNeedle(t, dir, 10, 2, 7)
	hits, _ := store.SearchContentCounted(t.Context(), mustScan(t, dir), "  NEEDLE ")
	if len(hits) != 1 {
		t.Fatalf("search hits = %v", hits)
	}
	items := mustLoad(t, filepath.Join(dir, "projects", "-tmp-needle", id+".jsonl"))
	got := hitExchanges(items, normalizeQuery("  NEEDLE "))
	if fmt.Sprint(got) != "[2 7]" {
		t.Errorf("hit exchanges = %v, want [2 7]", got)
	}
	if got := hitExchanges(items, "absent"); len(got) != 0 {
		t.Errorf("absent query hit %v", got)
	}
}

func mustLoad(t *testing.T, path string) []transcript.Item {
	t.Helper()
	items, err := transcript.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func mustScan(t *testing.T, dir string) []store.Session {
	t.Helper()
	s, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
