package ui

import (
	tea "charm.land/bubbletea/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixedMtimes gives every file and directory under dir the same modification
// time so rendered dates are stable.
func fixedMtimes(t *testing.T, dir string) {
	t.Helper()
	ts := time.Date(2026, 6, 1, 9, 30, 0, 0, time.UTC)
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			os.Chtimes(p, ts, ts)
		}
		return nil
	})
}

func newViewsHarness(t *testing.T) (*harness, string) {
	t.Helper()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	return newHarness(t, dir, 120, 40), dir
}

func (h *harness) memFile() string {
	if e := h.model().memCurrent(); e != nil {
		return e.ProjectDir + "/" + e.File
	}
	return ""
}

// memGo moves the memories cursor to "<projectDir>/<file>".
func (h *harness) memGo(target string) {
	h.t.Helper()
	h.press("g")
	for i := 0; i < 40 && h.memFile() != target; i++ {
		h.press("j")
	}
	if h.memFile() != target {
		h.t.Fatalf("cannot reach %s, cursor on %s", target, h.memFile())
	}
}

func (h *harness) orphGo(kind, name string) {
	h.t.Helper()
	h.press("g")
	for range 40 {
		if o := h.model().orphCurrent(); o != nil && o.Kind.String() == kind && o.Name == name {
			return
		}
		h.press("j")
	}
	h.t.Fatalf("cannot reach %s/%s", kind, name)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestTabSwitchKeys(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	for _, c := range []struct {
		key string
		tab tab
	}{{"2", tabMemories}, {"3", tabOrphans}, {"4", tabStats}, {"1", tabSessions}} {
		h.press(c.key)
		if h.model().tab != c.tab {
			t.Errorf("key %s: tab = %v, want %v", c.key, h.model().tab, c.tab)
		}
		if !strings.Contains(h.screen(), "["+"") && !strings.Contains(strings.SplitN(h.screen(), "\n", 2)[0], tabNames[c.tab]) {
			t.Errorf("tab bar does not show %s", tabNames[c.tab])
		}
	}
	h.press("4")
	if !strings.Contains(h.screen(), "Disk usage by category") {
		t.Error("stats view missing")
	}
	h.press("j", "d", "space", "a", "/")
	if h.model().mode != modeNormal {
		t.Error("stats tab reacted to list keys")
	}
}

func TestTabSwitchClick(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	spans := tabSpans()
	for _, want := range []tab{tabOrphans, tabMemories, tabStats, tabSessions} {
		h.click(spans[want][0]+2, tabBarRow)
		if h.model().tab != want {
			t.Errorf("click on tab %v: got %v", want, h.model().tab)
		}
	}
	h.click(spans[tabStats][1]+30, tabBarRow) // empty part of the bar
	if h.model().tab != tabSessions {
		t.Error("click beside the tabs switched the view")
	}
	h.press("d")
	h.click(spans[tabMemories][0]+2, tabBarRow)
	if h.model().tab != tabSessions || h.model().mode != modeConfirm {
		t.Error("tab click acted inside the confirm dialog")
	}
}

func TestTabsKeepOwnState(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("/")
	h.typeText("only ai")
	h.press("enter")
	h.press("2")
	if h.model().mem.list.query != "" || len(h.model().mem.view) != 10 {
		t.Errorf("memories inherited the sessions filter: %q", h.model().mem.list.query)
	}
	h.press("/")
	h.typeText("alpha body.")
	h.press("enter")
	h.press("space")
	if len(h.model().mem.view) != 1 || len(h.model().mem.list.selected) != 1 {
		t.Fatalf("memories filter/selection: view=%d sel=%d", len(h.model().mem.view), len(h.model().mem.list.selected))
	}
	h.press("3")
	if len(h.model().orph.view) != 5 || len(h.model().orph.list.selected) != 0 {
		t.Error("orphans view shares state with memories")
	}
	h.press("1")
	if len(h.viewIDs()) != 1 || h.curID() != idB {
		t.Errorf("sessions filter lost: %v", h.viewIDs())
	}
	h.press("2")
	if h.model().mem.list.query != "alpha body." || len(h.model().mem.list.selected) != 1 {
		t.Error("memories state lost after switching away")
	}
	h.press("esc")
	if len(h.model().mem.view) != 10 {
		t.Error("esc did not clear the memories filter")
	}
}

func TestSessionsKeysStillWork(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2", "1")
	ids := h.viewIDs()
	h.press("j")
	if h.curID() != ids[1] || !strings.Contains(strings.Join(h.previewHeader(), "\n"), ids[1]) {
		t.Error("sessions navigation broken after a tab round trip")
	}
	h.press("tab")
	if !h.model().previewFocus {
		t.Error("tab focus broken")
	}
}

func TestMemoriesList(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2")
	m := h.model()
	if !m.mem.loaded || len(m.mem.items) != 10 {
		t.Fatalf("loaded=%v items=%d", m.mem.loaded, len(m.mem.items))
	}
	un, br := m.memCounts()
	if un != 2 || br != 2 {
		t.Errorf("unindexed=%d broken=%d", un, br)
	}
	s := h.screen()
	for _, want := range []string{"2 not in index", "2 broken index rows", "user-role", "feedback-testing", "BRK", "NO "} {
		if !strings.Contains(s, want) {
			t.Errorf("screen lacks %q", want)
		}
	}
}

func TestMemoriesPreview(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2")
	cases := map[string][]string{
		"-tmp-demo/user_role.md":        {"✓ feedback_testing", "from", "indexed (line 3)", "senior engineer"},
		"-tmp-demo/feedback_testing.md": {"✗ missing-note (missing)", "✓ user-role", "user_role.md", "Do not mock the database"},
		"-tmp-demo/unindexed_note.md":   {"not referenced by MEMORY.md", "Body of the unindexed note"},
		"-tmp-demo/gone.md":             {"broken index row (line 5)", "delete removes only that row"},
		"-tmp-demo/MEMORY.md":           {"1 unindexed · 1 broken rows"},
		"-nonexistent-table/alpha.md":   {"from", "beta.md"},
		"-nonexistent-table/loose.md":   {"not referenced by MEMORY.md"},
		"-nonexistent-table/ghost.md":   {"broken index row (line 7)"},
	}
	for target, wants := range cases {
		h.memGo(target)
		s := h.screen()
		for _, w := range wants {
			if !strings.Contains(s, w) {
				t.Errorf("preview of %s lacks %q\n%s", target, w, s)
			}
		}
	}
	h.memGo("-tmp-demo/feedback_testing.md")
	h.send(tea.WindowSizeMsg{Width: 200, Height: 40})
	if !strings.Contains(h.screen(), "[[user-role]]✓") || !strings.Contains(h.screen(), "[[missing-note]]✗") {
		t.Error("body does not annotate [[links]]")
	}
}

func TestMemoriesFilter(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2", "/")
	h.typeText("senior engineer who")
	if len(h.model().mem.view) != 1 || h.memFile() != "-tmp-demo/user_role.md" {
		t.Errorf("description filter: %d rows, cursor %s", len(h.model().mem.view), h.memFile())
	}
	h.press("esc")
	h.press("/")
	h.typeText("loose body")
	if len(h.model().mem.view) != 1 || h.memFile() != "-nonexistent-table/loose.md" {
		t.Errorf("body filter: %d rows, cursor %s", len(h.model().mem.view), h.memFile())
	}
}

func TestMemoriesSelection(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2", "j", "space", "space")
	if len(h.model().mem.list.selected) != 2 {
		t.Errorf("selected = %d", len(h.model().mem.list.selected))
	}
	h.press("a")
	// the two MEMORY.md entries are never selectable.
	if n := len(h.model().mem.list.selected); n != 8 {
		t.Errorf("a selected %d entries, want 8", n)
	}
	h.press("a")
	if len(h.model().mem.list.selected) != 0 {
		t.Error("a on a full selection must clear it")
	}
}

func TestMemoriesDeleteCancel(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/user_role.md")
	idx := filepath.Join(dir, "projects/-tmp-demo/memory/MEMORY.md")
	before, _ := os.ReadFile(idx)
	h.press("d")
	if h.model().mode != modeConfirm {
		t.Fatal("d did not open the dialog")
	}
	s := h.screen()
	for _, want := range []string{
		"user_role.md",
		"MEMORY.md: 1 line(s) removed",
		"  3 -- [User role](user_role.md) — senior engineer, prefers terse answers",
		"6  kept (names several files)",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("dialog lacks %q\n%s", want, s)
		}
	}
	h.press("n")
	if h.model().mode != modeNormal || !exists(filepath.Join(dir, "projects/-tmp-demo/memory/user_role.md")) {
		t.Error("n did not cancel")
	}
	if after, _ := os.ReadFile(idx); string(after) != string(before) {
		t.Error("cancelled delete changed the index")
	}
}

func TestMemoriesDeleteConfirm(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/user_role.md")
	h.press("space") // selects user_role.md and advances
	h.memGo("-tmp-demo/gone.md")
	h.press("space")
	h.press("d")
	s := h.screen()
	if !strings.Contains(s, "(index row only)  gone.md") || !strings.Contains(s, "2 line(s) removed") {
		t.Errorf("dialog:\n%s", s)
	}
	h.press("y")
	mem := filepath.Join(dir, "projects/-tmp-demo/memory")
	want := "# Memory Index\n\n" +
		"- [Testing feedback](feedback_testing.md) — integration tests must hit a real DB\n" +
		"- [Two files](user_role.md) and [again](feedback_testing.md) — ambiguous line naming two memories\n"
	got, _ := os.ReadFile(filepath.Join(mem, "MEMORY.md"))
	if string(got) != want {
		t.Errorf("MEMORY.md:\n%q\nwant\n%q", got, want)
	}
	if exists(filepath.Join(mem, "user_role.md")) || !exists(filepath.Join(mem, "unindexed_note.md")) {
		t.Error("wrong files removed")
	}
	m := h.model()
	if len(m.mem.items) != 9 || !strings.Contains(m.message, "deleted 2 memory entries") {
		t.Errorf("items=%d message=%q", len(m.mem.items), m.message)
	}
	if _, br := m.memCounts(); br != 2 {
		t.Errorf("broken rows after delete = %d, want 2 (ghost.md and the ambiguous line now pointing at user_role.md)", br)
	}
	if len(m.mem.list.selected) != 0 {
		t.Error("selection not cleared")
	}
}

func TestMemoriesDeleteIndexRefused(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/MEMORY.md")
	h.press("d")
	if h.model().mode != modeNormal || !strings.Contains(h.model().message, "cannot be deleted") {
		t.Errorf("mode=%v message=%q", h.model().mode, h.model().message)
	}
}

func TestMemoriesDeleteDryRun(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	m := h.model()
	m.cfg.DryRun = true
	h.m = *m
	h.press("2")
	h.memGo("-tmp-demo/user_role.md")
	h.press("d", "y")
	if !exists(filepath.Join(dir, "projects/-tmp-demo/memory/user_role.md")) {
		t.Error("dry run removed the file")
	}
}

func TestOrphansList(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("3")
	m := h.model()
	if !m.orph.loaded || len(m.orph.items) != 5 {
		t.Fatalf("loaded=%v items=%d", m.orph.loaded, len(m.orph.items))
	}
	s := h.screen()
	for _, want := range []string{"5 of 5", "tasks 1", "teams 1", "file-history 1", "session-env 1", "projects 1", "session-ffffffff"} {
		if !strings.Contains(s, want) {
			t.Errorf("screen lacks %q", want)
		}
	}
	h.orphGo("teams", "session-ffffffff")
	if s := h.screen(); !strings.Contains(s, "lead") || !strings.Contains(s, idF) {
		t.Errorf("teams preview lacks the lead session:\n%s", s)
	}
	h.orphGo("file-history", idF)
	if s := h.screen(); !strings.Contains(s, "13 B · 1 files") || !strings.Contains(s, "v1") {
		t.Errorf("file-history preview:\n%s", s)
	}
}

const idF = "ffffffff-0000-4000-8000-0000000000ff"

func TestOrphansFilterAndGroupSelect(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("3", "/")
	h.typeText("session-env")
	h.press("enter")
	if len(h.model().orph.view) != 1 {
		t.Errorf("filter kept %d", len(h.model().orph.view))
	}
	h.press("esc", "g", "a")
	if n := len(h.model().orph.list.selected); n != 1 {
		t.Errorf("a selected %d, want the 1 entry of the cursor's group", n)
	}
	h.press("a")
	if len(h.model().orph.list.selected) != 0 {
		t.Error("a did not toggle the group off")
	}
}

func TestOrphansDeleteCancel(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("3")
	h.orphGo("tasks", "session-ffffffff")
	h.press("d")
	s := h.screen()
	if h.model().mode != modeConfirm || !strings.Contains(s, filepath.Join("tasks", "session-ffffffff")) || !strings.Contains(s, "Delete this orphan") {
		t.Errorf("dialog:\n%s", s)
	}
	h.press("n")
	if !exists(filepath.Join(dir, "tasks/session-ffffffff")) || len(h.model().orph.items) != 5 {
		t.Error("cancel removed something")
	}
}

func TestOrphansDeleteConfirm(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("3")
	h.orphGo("tasks", "session-ffffffff")
	h.press("space")
	h.orphGo("projects", idF)
	h.press("space", "d", "y")
	if exists(filepath.Join(dir, "tasks/session-ffffffff")) || exists(filepath.Join(dir, "projects/-tmp-demo", idF)) {
		t.Error("selected orphans still exist")
	}
	for _, keep := range []string{"teams/session-ffffffff", "file-history/" + idF, "session-env/" + idF,
		"tasks/session-aaaaaaaa", "projects/-tmp-demo/memory/MEMORY.md"} {
		if !exists(filepath.Join(dir, keep)) {
			t.Errorf("collateral damage: %s", keep)
		}
	}
	m := h.model()
	if len(m.orph.items) != 3 || !strings.Contains(m.message, "deleted 2 orphans") {
		t.Errorf("items=%d message=%q", len(m.orph.items), m.message)
	}
	// delete the remaining ones through the cursor, one by one.
	h.press("d", "y")
	if len(h.model().orph.items) != 2 {
		t.Errorf("items after cursor delete = %d", len(h.model().orph.items))
	}
}

func TestOrphansClickAndWheel(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("3")
	list, _ := h.model().paneRects()
	h.click(list.x+5, list.y+2+2)
	if h.model().orph.list.cursor != 2 {
		t.Errorf("click selected row %d", h.model().orph.list.cursor)
	}
	h.wheel(list.x+5, list.y+2, false)
	if h.model().orph.list.cursor != 3 {
		t.Errorf("wheel: cursor %d, want 3 (one row per notch)", h.model().orph.list.cursor)
	}
	h.press("2")
	list, _ = h.model().paneRects()
	h.click(list.x+5, list.y+2+3)
	if h.model().mem.list.cursor != 3 {
		t.Errorf("memories click selected row %d", h.model().mem.list.cursor)
	}
}

func TestMemoriesWheelRowStep(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2")
	list, _ := h.model().paneRects()
	h.wheel(list.x+5, list.y+2, false)
	if h.model().mem.list.cursor != 1 {
		t.Fatalf("one wheel notch down in memories: cursor %d, want 1", h.model().mem.list.cursor)
	}
	h.wheel(list.x+5, list.y+2, true)
	if h.model().mem.list.cursor != 0 {
		t.Errorf("one wheel notch up in memories: cursor %d, want 0", h.model().mem.list.cursor)
	}
}

func TestGoldenMemories(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/feedback_testing.md")
	golden(t, "memories", normalize(h.screen(), dir))
}

func TestGoldenMemoriesConfirm(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/user_role.md")
	h.press("space")
	h.memGo("-tmp-demo/gone.md")
	h.press("space", "d")
	golden(t, "memories_confirm", normalize(h.screen(), dir))
}

func TestGoldenOrphans(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("3")
	h.orphGo("teams", "session-ffffffff")
	golden(t, "orphans", normalize(h.screen(), dir))
}
