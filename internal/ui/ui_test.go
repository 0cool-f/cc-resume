package ui

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var update = flag.Bool("update", false, "rewrite golden files")

const fixtures = "../store/testdata/claude"

const (
	idA = "aaaaaaaa-0000-4000-8000-000000000001"
	idB = "bbbbbbbb-0000-4000-8000-000000000002"
	idC = "cccccccc-0000-4000-8000-000000000003"
	idD = "dddddddd-0000-4000-8000-000000000004"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	debounceDelay = 0
	store.RecentWindow = 0
	tick = testTick
	os.Exit(m.Run())
}

// copyFixtures duplicates the fixture tree so tests can delete from it.
func copyFixtures(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(fixtures, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(fixtures, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dst, "sessions"), 0o755)
	// orphans younger than ten minutes are not listed, so age the fixtures
	old := time.Now().Add(-time.Hour)
	_ = filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			os.Chtimes(p, old, old)
		}
		return nil
	})
	return dst
}

// writeLong adds a session with n exchanges to dir and returns its id.
func writeLong(t *testing.T, dir string, n int) string {
	t.Helper()
	id := "eeeeeeee-0000-4000-8000-000000000005"
	proj := filepath.Join(dir, "projects", "-tmp-long")
	os.MkdirAll(proj, 0o755)
	var b strings.Builder
	for i := range n {
		ts := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05.000Z")
		u, _ := json.Marshal(map[string]any{"type": "user", "timestamp": ts, "cwd": "/tmp/long", "sessionId": id,
			"message": map[string]any{"role": "user", "content": fmt.Sprintf("question number %d", i)}})
		a, _ := json.Marshal(map[string]any{"type": "assistant", "timestamp": ts, "cwd": "/tmp/long", "sessionId": id,
			"message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": fmt.Sprintf("answer number %d", i)}}}})
		b.Write(u)
		b.WriteByte('\n')
		b.Write(a)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(proj, id+".jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return id
}

type harness struct {
	t    *testing.T
	m    tea.Model
	quit bool
}

func newHarness(t *testing.T, dir string, w, h int) *harness {
	t.Helper()
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) }
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", Now: now, StaticCursor: true, NoAnim: true}, sessions)
	hs := &harness{t: t, m: m}
	hs.send(tea.WindowSizeMsg{Width: w, Height: h})
	return hs
}

func (h *harness) model() *Model {
	m := h.m.(Model)
	return &m
}

// send feeds msg to the model and then every message its commands produce.
// A command that outlives cmdTimeout is dropped; the model runs with a static
// cursor, so none of them is a blink timer.
func (h *harness) send(msg tea.Msg) {
	m, cmd := h.m.Update(msg)
	h.m = m
	h.run(cmd)
}

func (h *harness) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		switch msg := msg.(type) {
		case nil:
		case tea.BatchMsg:
			for _, c := range msg {
				h.run(c)
			}
		case tea.QuitMsg:
			h.quit = true
		default:
			h.send(msg)
		}
	case <-time.After(cmdTimeout):
	}
}

func (h *harness) press(keys ...string) {
	for _, k := range keys {
		h.send(keyMsg(k))
	}
}

func (h *harness) typeText(s string) {
	for _, r := range s {
		h.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	switch k {
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	r := []rune(k)
	return tea.KeyPressMsg{Code: r[0], Text: k}
}

func (h *harness) click(x, y int) {
	h.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func (h *harness) wheel(x, y int, up bool) {
	b := tea.MouseWheelDown
	if up {
		b = tea.MouseWheelUp
	}
	h.send(tea.MouseWheelMsg{X: x, Y: y, Button: b})
}

func (h *harness) screen() string { return ansi.Strip(h.model().View().Content) }

// curID returns the id of the session under the cursor.
func (h *harness) curID() string {
	if s := h.model().current(); s != nil {
		return s.ID
	}
	return ""
}

func (h *harness) viewIDs() []string {
	m := h.model()
	var ids []string
	for _, i := range m.view {
		ids = append(ids, m.all[i].ID)
	}
	return ids
}

func TestNavigationJK(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	ids := h.viewIDs()
	if len(ids) != 4 {
		t.Fatalf("want 4 sessions, got %d", len(ids))
	}
	if h.curID() != ids[0] {
		t.Fatalf("cursor starts on %s", h.curID())
	}
	h.press("j", "j")
	if h.curID() != ids[2] {
		t.Errorf("after jj cursor on %s, want %s", h.curID(), ids[2])
	}
	h.press("k")
	if h.curID() != ids[1] {
		t.Errorf("after k cursor on %s, want %s", h.curID(), ids[1])
	}
	h.press("G")
	if h.curID() != ids[3] {
		t.Errorf("G cursor on %s", h.curID())
	}
	h.press("j")
	if h.curID() != ids[3] {
		t.Error("cursor moved past the last row")
	}
	h.press("g")
	if h.curID() != ids[0] {
		t.Errorf("g cursor on %s", h.curID())
	}
}

func TestPreviewFollowsCursor(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("j")
	m := h.model()
	if !strings.Contains(strings.Join(h.previewHeader(), "\n"), h.curID()) {
		t.Errorf("preview header lacks the current id %s", h.curID())
	}
	if m.loading {
		t.Error("preview still loading after commands settled")
	}
}

func TestFilter(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("/")
	if h.model().mode != modeSearch {
		t.Fatal("/ did not open the filter")
	}
	h.typeText("only ai")
	ids := h.viewIDs()
	if len(ids) != 1 || ids[0] != idB {
		t.Errorf("filtered view = %v, want only %s", ids, idB)
	}
	h.press("enter")
	if h.model().mode != modeNormal || len(h.viewIDs()) != 1 {
		t.Error("enter must keep the filter and leave filter mode")
	}
	h.press("esc")
	if len(h.viewIDs()) != 4 {
		t.Errorf("esc must clear the filter, view has %d", len(h.viewIDs()))
	}
}

func TestSortCycle(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	m := h.model()
	size := func(id string) int64 { return m.sessionByID(id).Bytes }
	if h.model().sort != sortDate {
		t.Fatal("default sort is not date")
	}
	h.press("s")
	ids := h.viewIDs()
	if h.model().sort != sortSize {
		t.Fatalf("sort = %v", h.model().sort)
	}
	for i := 1; i < len(ids); i++ {
		if size(ids[i-1]) < size(ids[i]) {
			t.Errorf("size sort out of order at %d", i)
		}
	}
	h.press("s")
	if h.model().sort != sortProject {
		t.Errorf("sort = %v", h.model().sort)
	}
	h.press("s")
	if h.model().sort != sortDate {
		t.Errorf("sort = %v", h.model().sort)
	}
}

func TestProjectFilter(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("p")
	kept := h.viewIDs()
	if len(kept) == 0 || len(kept) > 4 {
		t.Errorf("project filter on the matching cwd kept %d sessions", len(kept))
	}
	for _, id := range kept {
		if cwd := h.model().sessionByID(id).Cwd; cwd != "/tmp/demo" && !strings.HasPrefix(cwd, "/tmp/demo/") {
			t.Errorf("session %s with cwd %q passed the project filter", id, cwd)
		}
	}
	h.press("p")
	m := h.model()
	m.cfg.Cwd = "/somewhere/else"
	h.m = *m
	h.press("p")
	if len(h.viewIDs()) != 0 {
		t.Errorf("project filter on another cwd kept %d sessions", len(h.viewIDs()))
	}
	h.press("esc")
	if len(h.viewIDs()) != 4 {
		t.Error("esc must clear the project filter")
	}
}

func TestSelection(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	ids := h.viewIDs()
	h.press("space")
	if !h.isSelected(ids[0]) || h.curID() != ids[1] {
		t.Errorf("space must select the row and advance; selected=%v cur=%s", h.model().selected, h.curID())
	}
	h.press("space")
	if len(h.model().selected) != 2 {
		t.Errorf("selected = %d", len(h.model().selected))
	}
	h.press("a")
	if len(h.model().selected) != 4 {
		t.Errorf("a must select all, got %d", len(h.model().selected))
	}
	h.press("a")
	if len(h.model().selected) != 0 {
		t.Errorf("a on a full selection must clear it, got %d", len(h.model().selected))
	}
}

func TestDeleteCancel(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	s := *h.model().current()
	h.press("d")
	if h.model().mode != modeConfirm {
		t.Fatal("d did not open the confirm dialog")
	}
	screen := h.screen()
	for _, tg := range h.model().plans[0].Targets {
		if !strings.Contains(screen, filepath.Base(tg.Path)) {
			t.Errorf("confirm dialog does not list %s", tg.Path)
		}
	}
	h.press("n")
	if h.model().mode != modeNormal {
		t.Error("n did not close the dialog")
	}
	if _, err := os.Stat(s.JSONLPath); err != nil {
		t.Errorf("cancelled delete removed the transcript: %v", err)
	}
	if len(h.model().all) != 4 {
		t.Error("cancelled delete changed the session list")
	}
}

func TestDeleteConfirm(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	s := *h.model().current()
	h.press("d", "y")
	if _, err := os.Stat(s.JSONLPath); !os.IsNotExist(err) {
		t.Errorf("transcript still exists: %v", err)
	}
	if len(h.model().all) != 3 || h.model().sessionByID(s.ID) != nil {
		t.Errorf("session list after delete has %d entries", len(h.model().all))
	}
	if !strings.Contains(h.model().message, "deleted 1 session") {
		t.Errorf("message = %q", h.model().message)
	}
}

func TestDeleteDryRun(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	m := h.model()
	m.cfg.DryRun = true
	h.m = *m
	s := *h.model().current()
	h.press("d", "y")
	if _, err := os.Stat(s.JSONLPath); err != nil {
		t.Errorf("dry run removed the transcript: %v", err)
	}
}

func TestLiveSessionRefusal(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": idA})
	os.WriteFile(filepath.Join(dir, "sessions", "live.json"), b, 0o644)
	h := newHarness(t, dir, 120, 40)
	if h.model().sessionByID(idA) == nil || !h.model().sessionByID(idA).Live {
		t.Fatal("fixture session A is not live")
	}
	for h.curID() != idA {
		h.press("j")
	}
	h.press("d")
	if h.model().mode != modeNormal || !strings.Contains(h.model().message, "nothing to delete") {
		t.Errorf("delete of a live session: mode=%v message=%q", h.model().mode, h.model().message)
	}
	h.press("enter")
	if h.quit || h.model().Resume != nil || !strings.Contains(h.model().message, "live") {
		t.Errorf("resume of a live session: quit=%v message=%q", h.quit, h.model().message)
	}
	if _, err := os.Stat(h.model().sessionByID(idA).JSONLPath); err != nil {
		t.Error("live transcript was removed")
	}
}

func TestTabFocus(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	if h.model().previewFocus {
		t.Fatal("list must start focused")
	}
	h.press("tab")
	if !h.model().previewFocus {
		t.Error("tab did not focus the preview")
	}
	h.press("tab")
	if h.model().previewFocus {
		t.Error("second tab did not focus the list")
	}
}

func TestClickFocus(t *testing.T) {
	t.Parallel()
	for _, size := range []struct{ w, h int }{{120, 40}, {80, 40}} {
		t.Run(fmt.Sprintf("%dx%d", size.w, size.h), func(t *testing.T) {
			h := newHarness(t, copyFixtures(t), size.w, size.h)
			m := h.model()
			list, prev := m.paneRects()
			h.click(prev.x+prev.w/2, prev.y+prev.h/2)
			if !h.model().previewFocus {
				t.Error("click on the preview did not focus it")
			}
			h.click(prev.x, prev.y) // border cell of the preview
			if !h.model().previewFocus {
				t.Error("click on the preview border lost the focus")
			}
			h.click(list.x+list.w/2, list.y+list.h-1) // list bottom border
			if h.model().previewFocus {
				t.Error("click on the list border did not focus the list")
			}
		})
	}
}

func TestClickRowSelection(t *testing.T) {
	t.Parallel()
	for _, size := range []struct{ w, h int }{{120, 40}, {80, 40}} {
		t.Run(fmt.Sprintf("%dx%d", size.w, size.h), func(t *testing.T) {
			h := newHarness(t, copyFixtures(t), size.w, size.h)
			ids := h.viewIDs()
			list, _ := h.model().paneRects()
			h.press("tab")
			h.click(list.x+5, list.y+2+2) // third row, below the border and the header
			if h.curID() != ids[2] {
				t.Errorf("cursor on %s, want %s", h.curID(), ids[2])
			}
			if h.model().previewFocus {
				t.Error("row click must focus the list")
			}
			if !strings.Contains(strings.Join(h.previewHeader(), "\n"), ids[2]) {
				t.Error("preview did not follow the clicked row")
			}
			h.click(list.x+5, list.y) // top border: no row
			if h.curID() != ids[2] {
				t.Error("click on the border moved the cursor")
			}
			h.click(list.x+5, list.y+2+10) // below the last session
			if h.curID() != ids[2] {
				t.Error("click on an empty row moved the cursor")
			}
			h.click(list.x, list.y+2) // left border column
			if h.curID() != ids[2] {
				t.Error("click on the side border moved the cursor")
			}
		})
	}
}

func TestClickIgnoredInConfirm(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("d")
	h.click(5, 5)
	h.wheel(5, 5, false)
	if h.model().mode != modeConfirm {
		t.Error("mouse input closed the confirm dialog")
	}
	if h.curID() != h.viewIDs()[0] {
		t.Error("mouse input moved the cursor behind the dialog")
	}
}

func TestWheelList(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	ids := h.viewIDs()
	list, prev := h.model().paneRects()
	h.press("tab") // preview focused: the wheel acts on the pane under the pointer
	h.wheel(list.x+5, list.y+2, false)
	if h.curID() != ids[1] {
		t.Errorf("one wheel notch down in the list: cursor on %s, want %s", h.curID(), ids[1])
	}
	h.wheel(list.x+5, list.y+2, false)
	h.wheel(list.x+5, list.y+2, false)
	h.wheel(list.x+5, list.y+2, false) // 4 rows: the last notch clamps to the last
	if h.curID() != ids[3] {
		t.Errorf("wheel down past the end: cursor on %s, want %s", h.curID(), ids[3])
	}
	if !h.model().previewFocus {
		t.Error("wheel changed the focus")
	}
	h.wheel(list.x+5, list.y+2, true)
	if h.curID() != ids[2] {
		t.Errorf("one wheel notch up in the list: cursor on %s, want %s", h.curID(), ids[2])
	}
	_ = prev
}

func TestWheelPreview(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	id := writeLong(t, dir, 120)
	h := newHarness(t, dir, 120, 24)
	h.press("/")
	h.typeText("question")
	h.press("enter")
	if h.curID() != id {
		t.Fatalf("cursor on %s, want %s", h.curID(), id)
	}
	m := h.model()
	if m.hidden == 0 || !m.vp.AtBottom() {
		t.Fatalf("expected a long preview anchored at the bottom: hidden=%d", m.hidden)
	}
	_, prev := m.paneRects()
	px, py := prev.x+prev.w/2, prev.y+prev.h/2
	y0 := m.vp.YOffset()
	h.wheel(px, py, true)
	if got := h.model().vp.YOffset(); got != y0-wheelLineStep {
		t.Errorf("wheel up moved the offset from %d to %d", y0, got)
	}
	h.wheel(px, py, false)
	if got := h.model().vp.YOffset(); got != y0 {
		t.Errorf("wheel down moved the offset to %d, want %d", got, y0)
	}
	if h.model().previewFocus {
		t.Error("wheel over the preview changed the focus")
	}

	hidden := h.model().hidden
	for i := 0; i < 200 && !h.model().vp.AtTop(); i++ {
		h.wheel(px, py, true)
	}
	if !h.model().vp.AtTop() {
		t.Fatal("never reached the top")
	}
	h.wheel(px, py, true)
	m = h.model()
	if m.exchanges != initialExchanges+moreExchanges || m.hidden >= hidden {
		t.Errorf("wheel at the top did not load more: exchanges=%d hidden=%d (was %d)", m.exchanges, m.hidden, hidden)
	}
}

func TestWheelOutsidePanes(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	ids := h.viewIDs()
	h.wheel(5, 0, false)  // status line
	h.wheel(5, 39, false) // help line
	if h.curID() != ids[0] {
		t.Error("wheel outside the panes moved the cursor")
	}
}

func TestPaintedView(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	if v := h.model().View(); v.BackgroundColor != nil || v.ForegroundColor != nil || v.MouseMode != tea.MouseModeCellMotion {
		t.Errorf("auto theme view: bg=%v fg=%v mouse=%v", v.BackgroundColor, v.ForegroundColor, v.MouseMode)
	}
	m := h.model()
	m.cfg.Paint = true
	if v := m.View(); v.BackgroundColor == nil || v.ForegroundColor == nil {
		t.Error("forced theme view does not set its colors")
	}
}

// normalize replaces machine-specific paths in a rendered screen; on Windows
// it also turns path separators into '/', so the goldens hold one spelling.
// No screen of these tests holds a literal backslash other than a path's.
func normalize(s, dir string) string {
	s = strings.ReplaceAll(s, dir, "<claude>")
	if runtime.GOOS == "windows" {
		s = strings.ReplaceAll(s, `\`, "/")
	}
	return s
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from the golden file; run with -update to accept\n--- got ---\n%s", name, got)
	}
}

func TestGoldenListPreview(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	h.press("j")
	golden(t, "list_preview", normalize(h.screen(), dir))
}

func TestGoldenStacked(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 80, 30)
	golden(t, "stacked", normalize(h.screen(), dir))
}

func TestGoldenConfirm(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	h.press("space", "space", "d")
	golden(t, "confirm", normalize(h.screen(), dir))
}

// testTick fires short timers and drops long ones (the live poll), so the
// harness never has to wait on a clock to tell a timer from real work.
func testTick(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
	if d > time.Second {
		return func() tea.Msg { return nil }
	}
	return tea.Tick(d, fn)
}

// cmdTimeout is a safety net for a command that never returns.
const cmdTimeout = 30 * time.Second

// feed delivers msg without running the commands it returns; it is for
// messages whose follow-up command blocks on a channel nothing feeds.
func (h *harness) feed(msg tea.Msg) {
	m, _ := h.m.Update(msg)
	h.m = m
}

func TestNoMouseView(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ClaudeDir: dir, Dark: true, NoMouse: true, StaticCursor: true, NoAnim: true}, sessions)
	if v := m.View(); v.MouseMode != tea.MouseModeNone {
		t.Errorf("mouse mode with NoMouse = %v, want none", v.MouseMode)
	}
}
