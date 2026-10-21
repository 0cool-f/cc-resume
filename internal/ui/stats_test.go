package ui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func (h *harness) projectRows() []string {
	var out []string
	for _, r := range h.model().statRows() {
		if r.kind == statProject {
			out = append(out, r.project)
		}
	}
	return out
}

func TestStatsTabRenders(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	scr := h.screen()
	for _, want := range []string{"Disk usage by category", "transcripts", "subagent transcripts", "tool-results", "file-history",
		"session-env", "tasks / teams", "memories", "orphans (included above)", "total",
		"By project", "/tmp/demo", "/tmp/other", "By month", "07/2026", "04/2026", "$1.25", "█"} {
		if !strings.Contains(scr, want) {
			t.Errorf("stats screen lacks %q", want)
		}
	}
	if !strings.Contains(scr, "4 sessions") {
		t.Error("status line lacks the session count")
	}
}

func TestStatsCategoryTotals(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	var sum, total int64
	for _, r := range h.model().statRows() {
		if r.kind != statCategory {
			continue
		}
		if r.label == "total" {
			total = r.bytes
		} else if !r.included {
			sum += r.bytes
		}
	}
	if total == 0 || total != sum {
		t.Errorf("total %d, sum of categories %d", total, sum)
	}
}

func TestStatsProjectRowsAndMonths(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	var months int
	for _, r := range h.model().statRows() {
		switch {
		case r.kind == statProject && r.project == "/tmp/demo":
			if r.count != 3 || r.cost != 1.25 {
				t.Errorf("demo row: %+v", r)
			}
		case r.kind == statMonth:
			months++
		}
	}
	if months != statsMonths {
		t.Errorf("%d month rows, want %d", months, statsMonths)
	}
}

func TestStatsSortCycle(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeLong(t, dir, 300)
	h := newHarness(t, dir, 120, 40)
	h.press("4")
	want := map[string]string{"size": "cost", "cost": "sessions", "sessions": "size"}
	for range 3 {
		before := h.model().stats.sort.String()
		h.press("s")
		if got := h.model().stats.sort.String(); got != want[before] {
			t.Errorf("sort after %s = %s", before, got)
		}
		if !strings.Contains(h.screen(), "sorted by "+h.model().stats.sort.String()) {
			t.Error("heading does not show the sort")
		}
	}
	h.press("s") // cost: demo has the only cost
	if p := h.projectRows(); p[0] != "/tmp/demo" {
		t.Errorf("by cost: %v", p)
	}
	h.press("s") // sessions: demo has 3
	if p := h.projectRows(); p[0] != "/tmp/demo" {
		t.Errorf("by sessions: %v", p)
	}
	h.press("s") // size: the long session dominates
	if p := h.projectRows(); p[0] != "/tmp/long" {
		t.Errorf("by size: %v", p)
	}
}

func TestStatsScroll(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 14)
	h.press("4")
	rows := len(h.model().statRows())
	pane := h.model().statsPaneRows()
	if rows <= pane {
		t.Fatalf("stats has %d rows, pane %d: nothing to scroll", rows, pane)
	}
	if h.model().stats.top != 0 {
		t.Fatal("scroll offset not at top")
	}
	h.wheel(10, 8, false)
	if h.model().stats.top != wheelLineStep {
		t.Errorf("wheel down: top = %d", h.model().stats.top)
	}
	h.wheel(10, 8, true)
	h.wheel(10, 8, true)
	if h.model().stats.top != 0 {
		t.Errorf("wheel up past the top: %d", h.model().stats.top)
	}
	h.press("pgdown", "pgdown", "pgdown", "pgdown")
	if h.model().stats.top != rows-pane {
		t.Errorf("pgdown clamp: top = %d, want %d", h.model().stats.top, rows-pane)
	}
	if !strings.Contains(h.screen(), "earlier") && !strings.Contains(h.screen(), "08/2025") {
		t.Error("bottom of the pane does not show the last month")
	}
	h.press("G")
	if h.model().stats.top != rows-pane {
		t.Error("G did not scroll to the end")
	}
	h.press("g")
	if h.model().stats.top != 0 {
		t.Error("g did not scroll to the top")
	}
}

func TestStatsClickJumpsToOtherProject(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	h.clickProject("/tmp/other")
	m := h.model()
	if m.tab != tabSessions || !m.projectOnly || m.projectCwd() != "/tmp/other" {
		t.Fatalf("tab=%v projectOnly=%v project=%q", m.tab, m.projectOnly, m.projectCwd())
	}
	if ids := h.viewIDs(); len(ids) != 1 || ids[0] != idD {
		t.Errorf("filtered sessions: %v", ids)
	}
	if !strings.Contains(h.screen(), "project /tmp/other") {
		t.Error("status line does not name the project")
	}
	h.press("esc")
	if len(h.viewIDs()) != 4 || h.model().projFilter != "" {
		t.Error("esc did not clear the project filter")
	}
}

func TestStatsClickJumpsToProject(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	m := h.model()
	rows := m.statRows()
	idx := -1
	for i, r := range rows {
		if r.kind == statProject && r.project == "/tmp/demo" {
			idx = i
		}
	}
	h.click(5, bodyTop+1+idx-m.stats.top)
	if h.model().tab != tabSessions || h.model().projectCwd() != "/tmp/demo" || len(h.viewIDs()) != 3 {
		t.Errorf("click jump: tab=%v project=%q sessions=%d", h.model().tab, h.model().projectCwd(), len(h.viewIDs()))
	}
}

func TestStatsClickOnOtherRowsDoesNothing(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	h.click(5, bodyTop+1) // heading
	h.click(0, bodyTop+3) // border
	if h.model().tab != tabStats {
		t.Error("click on a non-project row left the stats tab")
	}
}

func TestProjectKeyToggleResetsStatsFilter(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	h.clickProject("/tmp/demo")
	if !h.model().projectOnly {
		t.Fatal("jump did not filter")
	}
	h.press("p")
	if h.model().projectOnly || h.model().projFilter != "" {
		t.Error("p must switch the jumped project filter off")
	}
	h.press("p")
	if h.model().projectCwd() != "/tmp/demo" {
		t.Errorf("p after a jump must use the launch directory, got %q", h.model().projectCwd())
	}
}

func TestGoldenStats(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("4")
	golden(t, "stats", normalize(h.screen(), dir))
}

func TestGoldenStatsNarrow(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 80, 30)
	h.press("4", "s")
	golden(t, "stats_narrow", normalize(h.screen(), dir))
}

// clickProject clicks the row of the project on the stats page.
func (h *harness) clickProject(project string) {
	m := h.model()
	for i, r := range m.statRows() {
		if r.kind == statProject && r.project == project {
			h.click(5, bodyTop+1+i-m.stats.top)
			return
		}
	}
	h.t.Fatalf("no project row %q", project)
}

func TestStatsFitsDoesNotScroll(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 160, 80)
	h.press("4")
	m := h.model()
	if len(m.statRows()) > m.statsPaneRows() {
		t.Fatalf("page has %d rows, pane %d: expected it to fit", len(m.statRows()), m.statsPaneRows())
	}
	h.press("j", "pgdown", "G", "down")
	h.wheel(10, 8, false)
	if h.model().stats.top != 0 {
		t.Errorf("fitting page scrolled to %d", h.model().stats.top)
	}
}

func TestStatsKeysScrollOverflowingPage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 14)
	h.press("4")
	rows, pane := len(h.model().statRows()), h.model().statsPaneRows()
	h.press("j")
	if h.model().stats.top != 1 {
		t.Errorf("j: top = %d", h.model().stats.top)
	}
	h.press("k", "k")
	if h.model().stats.top != 0 {
		t.Errorf("k past the top: %d", h.model().stats.top)
	}
	h.press("end")
	if h.model().stats.top != rows-pane {
		t.Errorf("End: top = %d", h.model().stats.top)
	}
	h.press("down")
	if h.model().stats.top != rows-pane {
		t.Error("down past the bottom moved")
	}
	h.press("home")
	if h.model().stats.top != 0 {
		t.Error("Home did not return to the top")
	}
}

func TestStatsHasNoRowHighlight(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	h.press("j")
	raw := h.model().View().Content
	want := newPalette(true).curBg.Render("x")
	if i := strings.Index(want, "x"); i > 0 && strings.Contains(raw, want[:i]) {
		// the tab bar uses curBg for the active tab; only one occurrence is allowed
		if strings.Count(raw, want[:i]) != 1 {
			t.Error("stats page draws a highlighted row")
		}
	}
}

func TestStatsCostLabelAndFootnote(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	scr := h.screen()
	for _, want := range []string{"API-EQ COST", statsCostNote} {
		if !strings.Contains(scr, want) {
			t.Errorf("stats screen lacks %q", want)
		}
	}
	if strings.Contains(scr, "recorded cost") {
		t.Error("old cost label still present")
	}
}

// statusLineRaw returns the raw (styled) second screen line.
func (h *harness) statusLineRaw() string {
	return strings.Split(h.model().View().Content, "\n")[1]
}

func TestStatsStatusLineStyleMatchesOtherTabs(t *testing.T) {
	t.Parallel()
	muted := newPalette(true).muted.Render("x")
	seq := muted[:strings.Index(muted, "x")]
	h, _ := newViewsHarness(t)
	for _, key := range []string{"1", "2", "3", "4"} {
		h.press(key)
		if strings.Contains(h.statusLineRaw(), seq) {
			t.Errorf("tab %s status line is muted", key)
		}
	}
}

func TestStatsProjectPickerOpensWithPAndEnter(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"p", "enter"} {
		h, _ := newViewsHarness(t)
		h.press("4", key)
		m := h.model()
		if m.mode != modePicker || m.picker.kind != pickProjects || m.tab != tabStats {
			t.Fatalf("%s: mode=%v kind=%v tab=%v", key, m.mode, m.picker.kind, m.tab)
		}
		scr := h.screen()
		for _, want := range []string{"Projects", "/tmp/demo", "/tmp/other", "type to filter"} {
			if !strings.Contains(scr, want) {
				t.Errorf("%s: picker lacks %q\n%s", key, want, scr)
			}
		}
	}
}

func TestStatsProjectPickerFilter(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4", "p")
	h.typeText("OTH")
	m := h.model()
	if m.picker.len() != 1 || m.picker.projects[m.picker.at(0)].Key != "/tmp/other" {
		t.Fatalf("filter OTH: %d shown", m.picker.len())
	}
	if scr := h.screen(); strings.Contains(scr, "/tmp/demo") || !strings.Contains(scr, "filter: OTH") || !strings.Contains(scr, "1 of 2") {
		t.Errorf("filtered picker:\n%s", scr)
	}
	h.send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	h.send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if h.model().picker.len() != 2 {
		t.Errorf("after clearing the filter %d shown", h.model().picker.len())
	}
	h.typeText("zzz")
	if h.model().picker.len() != 0 || !strings.Contains(h.screen(), "no project matches") {
		t.Error("empty filter result not reported")
	}
	h.press("enter")
	if h.model().mode != modePicker {
		t.Error("enter on an empty list must keep the picker open")
	}
	h.typeText("q")
	if h.quit {
		t.Error("q must be typed into the filter, not quit")
	}
}

func TestStatsProjectPickerFollowsRanking(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeLong(t, dir, 300)
	h := newHarness(t, dir, 120, 40)
	h.press("4")
	order := func() []string {
		h.press("p")
		var keys []string
		pk := h.model().picker
		for i := 0; i < pk.len(); i++ {
			keys = append(keys, pk.projects[pk.at(i)].Key)
		}
		h.press("esc")
		return keys
	}
	if got := order(); got[0] != "/tmp/long" {
		t.Errorf("by size: %v", got)
	}
	h.press("s")
	h.press("s") // sessions
	if got := order(); got[0] != "/tmp/demo" {
		t.Errorf("by sessions: %v", got)
	}
	if want := h.projectRows(); strings.Join(order(), ",") != strings.Join(want, ",") {
		t.Errorf("picker %v differs from the page %v", order(), want)
	}
}

func TestStatsProjectPickerEnterAppliesChip(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4", "p")
	h.typeText("other")
	h.press("enter")
	m := h.model()
	if m.mode != modeNormal || m.tab != tabSessions || !m.projectOnly || m.projectCwd() != "/tmp/other" {
		t.Fatalf("mode=%v tab=%v projectOnly=%v project=%q", m.mode, m.tab, m.projectOnly, m.projectCwd())
	}
	if !strings.Contains(h.screen(), "project /tmp/other") {
		t.Error("context bar lacks the project chip")
	}
}

func TestStatsProjectPickerEscCloses(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4", "enter", "esc")
	m := h.model()
	if m.mode != modeNormal || m.tab != tabStats || m.projectOnly {
		t.Errorf("mode=%v tab=%v projectOnly=%v", m.mode, m.tab, m.projectOnly)
	}
}

func TestGoldenProjectPicker(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	h := newHarness(t, dir, 100, 20)
	h.press("4", "p")
	golden(t, "project_picker", normalize(h.screen(), dir))
}

// subSession is a session whose working directory lies below /tmp/demo.
const subSession = "eeeeeeee-0000-4000-8000-0000000000ee"

func newSubprojectHarness(t *testing.T) *harness {
	t.Helper()
	dir := copyFixtures(t)
	writeJSONL(t, filepath.Join(dir, "projects", "-tmp-demo-sub", subSession+".jsonl"),
		rec("user", tsAt(1), "question in a subdirectory", map[string]any{"cwd": "/tmp/demo/sub"}),
		rec("assistant", tsAt(2), textBlocks("answer"), map[string]any{"cwd": "/tmp/demo/sub"}))
	fixedMtimes(t, dir)
	return newHarness(t, dir, 120, 40)
}

func TestStatsProjectChipMatchesExactProject(t *testing.T) {
	t.Parallel()
	h := newSubprojectHarness(t)
	h.press("4")
	counts := map[string]int{}
	for _, r := range h.model().statRows() {
		if r.kind == statProject {
			counts[r.project] = r.count
		}
	}
	h.clickProject("/tmp/demo")
	if ids := h.viewIDs(); len(ids) != counts["/tmp/demo"] || len(ids) != 3 {
		t.Errorf("exact project lists %v, Stats counts %d", ids, counts["/tmp/demo"])
	}
	for _, id := range h.viewIDs() {
		if id == subSession {
			t.Error("the subdirectory session leaked into the exact project")
		}
	}
	if c := h.ctx(); !strings.Contains(c, "project /tmp/demo") || strings.Contains(c, "/…") {
		t.Errorf("chip = %q", c)
	}

	// the picker opens the same exact scope
	h.press("4", "p", "enter")
	if len(h.viewIDs()) == 0 || h.model().projFilter == "" {
		t.Fatal("picker did not open a project")
	}
	for _, id := range h.viewIDs() {
		if h.model().sessionByID(id).Cwd != h.model().projFilter {
			t.Errorf("picker scope leaked %s", id)
		}
	}
}

func TestLaunchDirectoryChipKeepsSubdirectories(t *testing.T) {
	t.Parallel()
	h := newSubprojectHarness(t)
	h.press("p")
	ids := h.viewIDs()
	found := false
	for _, id := range ids {
		found = found || id == subSession
	}
	if !found || len(ids) != 4 {
		t.Errorf("p lists %v", ids)
	}
	if c := h.ctx(); !strings.Contains(c, "project /tmp/demo/…") {
		t.Errorf("subtree chip = %q", c)
	}
}

func TestStatsTabIsNoop(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("4")
	h.press("tab")
	if h.model().previewFocus {
		t.Error("Tab toggled the hidden preview focus on Stats")
	}
	h.press("tab", "1")
	if h.model().previewFocus {
		t.Error("focus leaked into Sessions")
	}
}

func TestStatsUnavailableKeys(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"d", "u", "space", "a", "/", "x", "e", "r", "S", "t"} {
		h, _ := newViewsHarness(t)
		h.press("4")
		h.press(key)
		if m := h.model(); m.message != "not available on Stats" || m.mode != modeNormal || m.tab != tabStats {
			t.Errorf("%q: message=%q mode=%v tab=%v", key, m.message, m.mode, m.tab)
		}
	}
	h, _ := newViewsHarness(t)
	h.press("4")
	h.press("s", "j", "esc")
	if h.model().message != "" {
		t.Errorf("a handled key left a message: %q", h.model().message)
	}
}
