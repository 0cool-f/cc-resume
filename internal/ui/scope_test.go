package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// row returns screen row i, ANSI-stripped.
func (h *harness) row(i int) string {
	lines := strings.Split(h.screen(), "\n")
	if i < 0 {
		i += len(lines)
	}
	return lines[i]
}

// ctx is the context bar, helpRow the last screen row.
func (h *harness) ctx() string     { return h.row(1) }
func (h *harness) helpRow() string { return h.row(-1) }

func (h *harness) setDryRun() {
	m := h.model()
	m.cfg.DryRun = true
	h.m = *m
}

// styledMessage reports whether the view paints the current message with the
// color of kind.
func (h *harness) styledMessage(kind noticeKind) bool {
	m := h.model()
	p := m.palette()
	st := map[noticeKind]string{noticeInfo: p.yellow.Render(m.message), noticeOK: p.green.Render(m.message), noticeErr: p.red.Render(m.message)}[kind]
	return m.message != "" && strings.Contains(m.View().Content, st)
}

func TestSearchPromptShowsHintCountAndHelp(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("/")
	if c := h.ctx(); !strings.Contains(c, "search: ") || !strings.Contains(c, "title, project, prompts, branch, id") || !strings.Contains(c, "4 of 4") {
		t.Errorf("prompt row = %q", c)
	}
	if got := h.helpRow(); !strings.Contains(got, "⏎ keep · esc revert · tab full text") {
		t.Errorf("help line = %q", got)
	}
	h.typeText("only ai")
	if c := h.ctx(); !strings.Contains(c, "1 of 4") {
		t.Errorf("count does not follow the typing: %q", c)
	}
	h.press("enter")
	if c := h.ctx(); !strings.Contains(c, `search "only ai"`) || !strings.Contains(c, "1 of 4") {
		t.Errorf("chip row = %q", c)
	}
}

func TestSearchEscRevertsToPreviousQuery(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("/")
	h.typeText("only ai")
	h.press("esc")
	if len(h.viewIDs()) != 4 || h.model().query != "" {
		t.Errorf("esc with no earlier query must show everything: %v %q", h.viewIDs(), h.model().query)
	}
	h.press("/")
	h.typeText("only ai")
	h.press("enter", "/")
	h.typeText("zzz")
	if len(h.viewIDs()) != 0 {
		t.Fatalf("typing did not narrow: %v", h.viewIDs())
	}
	h.press("esc")
	if ids := h.viewIDs(); len(ids) != 1 || ids[0] != idB || h.model().query != "only ai" {
		t.Errorf("esc must restore the earlier query: %v %q", ids, h.model().query)
	}
	if h.model().mode != modeNormal {
		t.Error("esc must leave the prompt")
	}
}

func TestSearchTabTogglesFullText(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("/")
	h.typeText("prompt for")
	h.press("tab")
	if c := h.ctx(); !strings.Contains(c, "text search: ") || !strings.Contains(c, "runs on ⏎") {
		t.Errorf("full-text prompt = %q", c)
	}
	if got := h.helpRow(); !strings.Contains(got, "tab titles & metadata") {
		t.Errorf("help line = %q", got)
	}
	if len(h.viewIDs()) != 4 {
		t.Errorf("full text must not narrow while typing: %d rows", len(h.viewIDs()))
	}
	want := store.SearchContent(h.model().all, "prompt for")
	if len(want) == 0 || len(want) == 4 {
		t.Fatalf("fixture hits = %d, the test needs a partial match", len(want))
	}
	m, cmd := h.m.Update(keyMsg("enter"))
	h.m = m
	if c := h.ctx(); !strings.Contains(c, `text "prompt for"`) || !strings.Contains(c, "searching…") {
		t.Errorf("running row = %q", c)
	}
	h.run(cmd)
	if c := h.ctx(); !strings.Contains(c, `text "prompt for"`) || strings.Contains(c, "searching…") {
		t.Errorf("finished row = %q", c)
	}
	ids := h.viewIDs()
	if len(ids) != len(want) {
		t.Fatalf("view = %v, want %d hits", ids, len(want))
	}
	for _, idx := range h.model().view {
		if k := h.model().all[idx].Key(); !want[k] {
			t.Errorf("unexpected hit %s", k)
		}
	}
	// the prompt reopens on the full-text depth with the query; tab goes back to live search
	h.press("/")
	if h.model().input.Value() != "prompt for" || !h.model().textDepth {
		t.Errorf("reopened on depth text=%v value %q", h.model().textDepth, h.model().input.Value())
	}
	h.press("tab")
	if h.model().textDepth || h.model().searchQuery != "" {
		t.Error("tab must switch back to the live search and drop the text search")
	}
	h.press("esc")
	if len(h.viewIDs()) != len(want) || h.model().searchQuery != "prompt for" {
		t.Errorf("esc must restore the text search: %d rows %q", len(h.viewIDs()), h.model().searchQuery)
	}
}

func TestScopeEscClearsEverythingButSelection(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("space") // selection survives
	h.press("p")
	h.press("r", "j", "space", "enter") // older than 30 days
	h.press("/")
	h.typeText("question")
	h.press("enter")
	c := h.ctx()
	for _, chip := range []string{`search "question"`, "project /tmp/demo", ">30d"} {
		if !strings.Contains(c, chip) {
			t.Errorf("context bar lacks %q: %q", chip, c)
		}
	}
	if strings.Index(c, "search") > strings.Index(c, "project") || strings.Index(c, "project") > strings.Index(c, ">30d") {
		t.Errorf("chip order: %q", c)
	}
	if strings.Index(c, ">30d") > strings.Index(c, " of ") || strings.Index(c, " of ") > strings.Index(c, "selected") {
		t.Errorf("order must be chips, counts, selection: %q", c)
	}
	h.press("esc")
	if len(h.viewIDs()) != 5 || len(h.selectedIDs()) != 1 || h.quit {
		t.Errorf("esc: %d rows, %d selected, quit=%v", len(h.viewIDs()), len(h.selectedIDs()), h.quit)
	}
	msg := h.model().message
	for _, want := range []string{"cleared", `search "question"`, "project /tmp/demo", ">30d"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
	if m := h.model(); m.query != "" || m.projectOnly || m.applied.Enabled() {
		t.Error("a criterion survived esc")
	}
	h.press("esc")
	if h.quit || len(h.selectedIDs()) != 1 {
		t.Error("esc without a scope must do nothing")
	}
}

func TestEscLadderDialogThenSubagentThenScope(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("/")
	p.typeText("parent")
	p.press("enter", "A", "enter")
	if p.model().sub == nil {
		t.Fatal("subagent view not open")
	}
	p.press("esc")
	if p.model().sub != nil || p.model().query != "parent" {
		t.Errorf("first esc closes the subagent view only: sub=%v query=%q", p.model().sub, p.model().query)
	}
	p.press("d", "esc")
	if p.model().mode != modeNormal || p.model().query != "parent" {
		t.Error("esc in the delete dialog cancels only the dialog")
	}
	p.press("esc")
	if p.model().query != "" {
		t.Error("esc in the list clears the scope")
	}
}

func TestSecretsChipVisibleWhileScanning(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true, Secrets: true}, sessions)
	h := &harness{t: t, m: m}
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	h.press("S")
	c := h.ctx()
	if !strings.Contains(c, "secrets") || !strings.Contains(c, "scanning secrets 0/4") {
		t.Errorf("chip and progress must both show: %q", c)
	}
	if strings.Index(c, "secrets") > strings.Index(c, "0 of 4") {
		t.Errorf("chip must come before the counts: %q", c)
	}
}

func TestContextBarTruncatesHintsFirst(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true, Secrets: true}, sessions)
	h := &harness{t: t, m: m}
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	h.press("S")
	n := h.model()
	n.width = 30
	c := ansi.Strip(n.statusLine(n.palette()))
	if !strings.Contains(c, "secrets") || !strings.Contains(c, "0 of 4") {
		t.Errorf("chips and counts must survive a narrow bar: %q", c)
	}
	if strings.Contains(c, "scanning") {
		t.Errorf("the scan progress is the first part to go: %q", c)
	}
	if w := ansi.StringWidth(c); w > 30 {
		t.Errorf("bar is %d cells", w)
	}
}

func TestUClearsSelectionWithMessage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("u")
	if h.model().message != "nothing selected" {
		t.Errorf("message = %q", h.model().message)
	}
	h.press("space", "space", "u")
	if len(h.model().selected) != 0 || !strings.Contains(h.model().message, "selection cleared (2)") {
		t.Errorf("selected %d message %q", len(h.model().selected), h.model().message)
	}
	h.press("2", "j", "space", "u")
	if len(h.model().mem.list.selected) != 0 || !strings.Contains(h.model().message, "selection cleared (1)") {
		t.Errorf("memories: %q", h.model().message)
	}
	h.press("3", "space", "u")
	if len(h.model().orph.list.selected) != 0 || !strings.Contains(h.model().message, "selection cleared (1)") {
		t.Errorf("orphans: %q", h.model().message)
	}
}

func TestDeleteAndExportTitlesStateTheTarget(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("d")
	if !strings.Contains(h.screen(), "Delete this session") {
		t.Errorf("no selection:\n%s", h.screen())
	}
	h.press("esc", "e")
	if !strings.Contains(h.screen(), "Export this session") {
		t.Errorf("export without a selection:\n%s", h.screen())
	}
	h.press("esc", "a", "/")
	h.typeText("only ai")
	h.press("enter")
	if c := h.ctx(); !strings.Contains(c, "✓ 4 selected") || !strings.Contains(c, "3 hidden") {
		t.Errorf("hidden rows not counted: %q", c)
	}
	h.press("d")
	if !strings.Contains(h.screen(), "Delete 4 selected sessions (3 not shown in the list)") {
		t.Errorf("delete title:\n%s", h.screen())
	}
	h.press("esc", "e")
	if !strings.Contains(h.screen(), "Export 4 selected sessions (3 not shown in the list)") {
		t.Errorf("export title:\n%s", h.screen())
	}
	h.press("esc", "esc") // leave the dialog, then clear the search
	h.press("d")
	if !strings.Contains(h.screen(), "Delete 4 selected sessions") || strings.Contains(h.screen(), "not shown") {
		t.Errorf("all rows shown again:\n%s", h.screen())
	}
}

func TestDeleteTitlesOnOtherTabs(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/user_role.md")
	h.press("d")
	if !strings.Contains(h.screen(), "Delete this memory") {
		t.Errorf("memories:\n%s", h.screen())
	}
	h.press("esc", "space", "/")
	h.typeText("zzzzz")
	h.press("enter", "d")
	if !strings.Contains(h.screen(), "Delete 1 selected memory (1 not shown in the list)") {
		t.Errorf("memories selection:\n%s", h.screen())
	}
	h.press("esc", "esc", "3")
	h.orphGo("tasks", "session-ffffffff")
	h.press("d")
	if !strings.Contains(h.screen(), "Delete this orphan") {
		t.Errorf("orphans:\n%s", h.screen())
	}
}

func TestConfirmKeys(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	s := *h.model().current()
	h.press("d")
	for _, k := range []string{"x", "enter", "q", "space", "j"} {
		h.press(k)
		if h.model().mode != modeConfirm || h.quit {
			t.Fatalf("%q must be ignored in the delete confirmation (mode %v quit %v)", k, h.model().mode, h.quit)
		}
	}
	if _, err := os.Stat(s.JSONLPath); err != nil {
		t.Fatal("an ignored key deleted the session")
	}
	h.press("esc")
	if h.model().mode != modeNormal || h.model().message != "delete cancelled" {
		t.Errorf("esc: mode %v message %q", h.model().mode, h.model().message)
	}
	h.press("d", "n")
	if h.model().mode != modeNormal {
		t.Error("n cancels")
	}
	h.press("d", "y")
	if _, err := os.Stat(s.JSONLPath); !os.IsNotExist(err) {
		t.Error("y did not delete")
	}
}

func TestConfirmKeysOtherTabs(t *testing.T) {
	t.Parallel()
	h, dir := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/user_role.md")
	h.press("d", "enter", "q", "x")
	if h.model().mode != modeConfirm || h.quit {
		t.Fatal("memories confirm must ignore other keys")
	}
	h.press("esc")
	if h.model().mode != modeNormal || !exists(filepath.Join(dir, "projects/-tmp-demo/memory/user_role.md")) {
		t.Error("esc must cancel")
	}
	h.press("3")
	h.orphGo("tasks", "session-ffffffff")
	h.press("d", "enter", "q", "x")
	if h.model().mode != modeConfirm || h.quit {
		t.Fatal("orphans confirm must ignore other keys")
	}
	h.press("esc")
	if h.model().mode != modeNormal || !exists(filepath.Join(dir, "tasks/session-ffffffff")) {
		t.Error("esc must cancel")
	}
}

func TestCursorAfterDeleteSessions(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	ids := h.viewIDs()
	h.press("j", "d", "y")
	if h.curID() != ids[2] {
		t.Errorf("cursor on %s, want the row that took the place, %s", h.curID(), ids[2])
	}
	h.press("G", "d", "y")
	if got := h.viewIDs(); h.curID() != got[len(got)-1] || len(got) != 2 {
		t.Errorf("deleting the last row: cursor on %s, view %v", h.curID(), got)
	}
}

func TestCursorAfterDeleteSelection(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	ids := h.viewIDs()
	h.press("space", "space", "k", "k") // select rows 0 and 1, back to row 0
	h.press("d", "y")
	if h.curID() != ids[2] || len(h.viewIDs()) != 2 {
		t.Errorf("cursor on %s, want %s", h.curID(), ids[2])
	}
}

func TestCursorAfterDeleteMemoriesAndOrphans(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2")
	h.memGo("-tmp-demo/user_role.md")
	before := h.model().mem.viewKeysForTest()
	pos := h.model().mem.list.cursor
	h.press("d", "y")
	got := h.model().memCurrent()
	if got == nil || h.memFile() == "-tmp-demo/user_role.md" {
		t.Fatalf("cursor row %v", got)
	}
	// the next surviving row of the old list takes the place of the deleted one
	want := ""
	for _, k := range before[pos+1:] {
		if !strings.HasSuffix(k, "user_role.md") && !strings.Contains(k, "broken") {
			want = k
			break
		}
	}
	if want != "" && got.Key() != want {
		t.Errorf("memories cursor on %s, want %s", got.Key(), want)
	}
	h.press("3")
	h.orphGo("tasks", "session-ffffffff")
	cur := h.model().orph.list.cursor
	h.press("d", "y")
	if o := h.model().orphCurrent(); o == nil || h.model().orph.list.cursor != min(cur, len(h.model().orph.view)-1) {
		t.Errorf("orphans cursor at %d, was %d", h.model().orph.list.cursor, cur)
	}
}

// viewKeysForTest lists the keys of the shown rows.
func (v memView) viewKeysForTest() []string {
	var out []string
	for _, i := range v.view {
		out = append(out, v.items[i].Key())
	}
	return out
}

func TestPartialDeleteReportsBothCounts(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	long := writeLong(t, dir, 3)
	h := newHarness(t, dir, 120, 40)
	locked := filepath.Join(dir, "projects", "-tmp-long")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	if f, err := os.OpenFile(filepath.Join(locked, "probe"), os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f.Close()
		os.Remove(filepath.Join(locked, "probe"))
		t.Skip("the directory permissions are not enforced here")
	}
	h.press("a", "d", "y")
	msg := h.model().message
	if !strings.Contains(msg, "deleted 4 of 5 sessions") || !strings.Contains(msg, "1 failed") || h.model().notice != noticeErr {
		t.Errorf("message %q (kind %v)", msg, h.model().notice)
	}
	if h.model().sessionByID(long) == nil {
		t.Error("the undeletable session left the list")
	}
}

func TestMessageColorsByKind(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	h.press("d", "n")
	if h.model().notice != noticeInfo || !h.styledMessage(noticeInfo) {
		t.Errorf("cancel is information: %q", h.model().message)
	}
	h.press("d", "y")
	if h.model().notice != noticeOK || !h.styledMessage(noticeOK) {
		t.Errorf("a delete is a success: %q", h.model().message)
	}
	h.press("enter")
	// the remaining sessions have a missing working directory or not; force a refusal
	m := h.model()
	m.current().Cwd = "/nonexistent/for/the/test"
	h.m = *m
	h.press("enter")
	if h.model().notice != noticeErr || !h.styledMessage(noticeErr) {
		t.Errorf("a refusal is an error: %q", h.model().message)
	}
}

func TestMessageKindsOfActions(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	tmuxKind := noticeErr
	if runtime.GOOS == "windows" {
		tmuxKind = noticeInfo // Windows only explains that tmux is not offered
	}
	cases := []struct {
		name string
		keys []string
		kind noticeKind
	}{
		{"tmux outside tmux", []string{"o"}, tmuxKind},
		{"clear an empty selection", []string{"u"}, noticeInfo},
		{"no findings", []string{"2", "1", "n"}, noticeInfo},
	}
	for _, c := range cases {
		p.press(c.keys...)
		if p.model().notice != c.kind || !p.styledMessage(c.kind) {
			t.Errorf("%s: %q has kind %v, want %v", c.name, p.model().message, p.model().notice, c.kind)
		}
	}
	p.press("e", "enter")
	if p.model().notice != noticeOK || !strings.Contains(p.model().message, "exported to") {
		t.Errorf("export: %q kind %v", p.model().message, p.model().notice)
	}
}

func TestMessagePersistsUntilNextAction(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("space", "u")
	msg := h.model().message
	if msg == "" {
		t.Fatal("no message")
	}
	h.press("j", "k", "tab", "tab", "g", "G")
	if h.model().message != msg {
		t.Errorf("navigation cleared the message: %q", h.model().message)
	}
	h.wheel(5, 5, false)
	if h.model().message != msg {
		t.Error("the wheel cleared the message")
	}
	h.press("s")
	if h.model().message != "" {
		t.Errorf("an action must clear the message: %q", h.model().message)
	}
	h.press("space", "u")
	list, _ := h.model().paneRects()
	h.click(list.x+5, list.y+3)
	if h.model().message != "" {
		t.Errorf("a click must clear the message: %q", h.model().message)
	}
}

func TestDryRunBadge(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	if strings.Contains(h.row(0), "DRY RUN") {
		t.Error("badge without --dry-run")
	}
	h.setDryRun()
	for _, key := range []string{"", "2", "3", "4", "1"} {
		if key != "" {
			h.press(key)
		}
		r := h.row(0)
		if !strings.Contains(r, "DRY RUN") || strings.Index(r, "DRY RUN") < 100 {
			t.Errorf("tab %q: badge missing or not right-aligned: %q", key, r)
		}
	}
	s := h.model().current().JSONLPath
	h.press("d", "y")
	if _, err := os.Stat(s); err != nil {
		t.Error("dry run removed a session")
	}
	if h.model().notice != noticeInfo || !strings.Contains(h.model().message, "dry run") {
		t.Errorf("dry run message %q kind %v", h.model().message, h.model().notice)
	}
}

func TestEmptyStates(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("/")
	h.typeText("zzzzzz")
	h.press("enter")
	if !strings.Contains(h.screen(), "no sessions match · esc shows all") {
		t.Errorf("sessions:\n%s", h.screen())
	}
	h.press("esc")
	for _, tc := range []struct {
		key  string
		want string
	}{{"2", "no memories match · esc shows all"}, {"3", "no orphans match · esc shows all"}} {
		h.press(tc.key, "/")
		h.typeText("zzzzzz")
		h.press("enter")
		if !strings.Contains(h.screen(), tc.want) {
			t.Errorf("%s:\n%s", tc.want, h.screen())
		}
		h.press("esc")
		if strings.Contains(h.screen(), "match ·") {
			t.Errorf("esc must show the list again:\n%s", h.screen())
		}
	}
}

func TestHelpOpensWithQuestionMarkAndF1(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 60)
	for _, key := range []string{"?", "f1"} {
		h.press(key)
		if h.model().mode != modeHelp {
			t.Fatalf("%s did not open the help", key)
		}
		if got := h.helpRow(); !strings.Contains(got, "esc/?/F1/q close") {
			t.Errorf("help line = %q", got)
		}
		h.press(key)
		if h.model().mode != modeNormal {
			t.Errorf("%s did not close the help", key)
		}
	}
	h.press("h")
	if h.model().mode != modeNormal {
		t.Error("h must not open the help any more")
	}
	for _, key := range []string{"esc", "q"} {
		h.press("?", "x", key)
		if h.model().mode != modeNormal || h.quit {
			t.Errorf("%s: mode %v quit %v", key, h.model().mode, h.quit)
		}
	}
}

func TestQuitPerState(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("q")
	if !h.quit {
		t.Error("q must quit from the list")
	}
	for _, tc := range []struct {
		name string
		keys []string
		quit bool
		mode mode
	}{
		{"search prompt", []string{"/", "q"}, false, modeSearch},
		{"rename prompt", []string{"R", "q"}, false, modeRename},
		{"delete confirm", []string{"d", "q"}, false, modeConfirm},
		{"filter dialog", []string{"r", "q"}, true, modeRules},
		{"export dialog", []string{"e", "q"}, true, modeExport},
		{"stats", []string{"4", "q"}, true, modeNormal},
	} {
		h := newHarness(t, copyFixtures(t), 120, 40)
		h.press(tc.keys...)
		if h.quit != tc.quit || (!tc.quit && h.model().mode != tc.mode) {
			t.Errorf("%s: quit=%v mode=%v", tc.name, h.quit, h.model().mode)
		}
	}
	h = newHarness(t, copyFixtures(t), 120, 40)
	h.press("/", "q")
	if h.model().input.Value() != "q" {
		t.Error("q must be typed into the prompt")
	}
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("A", "q")
	if !p.quit {
		t.Error("q quits from a picker; esc closes it")
	}
	p = newP5(t, nil)
	p.goTo(idP)
	p.press("A", "esc")
	if p.quit || p.model().mode != modeNormal {
		t.Error("esc closes the picker")
	}
}

func TestToolsOnInPreviewTitle(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 40)
	if strings.Contains(h.title(), "tools on") {
		t.Error("tools on before t")
	}
	h.press("t")
	if !strings.Contains(h.title(), "tools on") || !strings.Contains(h.screen(), "tools on") {
		t.Errorf("title %q", h.title())
	}
	h.press("t")
	if strings.Contains(h.title(), "tools on") {
		t.Error("tools on after the second t")
	}
}

func TestListKeysWorkWithPreviewFocused(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	ids := h.viewIDs()
	h.press("tab", "space")
	if !h.isSelected(ids[0]) || h.curID() != ids[1] {
		t.Errorf("space with the preview focused: selected %v cursor %s", h.model().selected, h.curID())
	}
	h.press("a")
	if len(h.model().selected) != 4 {
		t.Error("a with the preview focused")
	}
	h.press("u")
	if len(h.model().selected) != 0 {
		t.Error("u with the preview focused")
	}
	h.press("d")
	if h.model().mode != modeConfirm {
		t.Error("d with the preview focused")
	}
	h.press("esc")
	h.press("j")
	if h.curID() != ids[1] {
		t.Error("j must scroll the preview, not move the list")
	}
}

func TestMemoriesAndOrphansShareTheSearchModel(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	for _, tc := range []struct {
		key, word, hint string
	}{{"2", "alpha", "name, description, body"}, {"3", "teams", "kind, name, path"}} {
		h.press(tc.key, "/")
		if c := h.ctx(); !strings.Contains(c, "search: ") || !strings.Contains(c, tc.hint) {
			t.Errorf("tab %s prompt = %q", tc.key, c)
		}
		if got := h.helpRow(); !strings.Contains(got, "⏎ keep · esc revert") {
			t.Errorf("tab %s help line = %q", tc.key, got)
		}
		h.typeText(tc.word)
		if c := h.ctx(); !strings.Contains(c, " of ") || strings.Contains(c, "10 of 10") || strings.Contains(c, "5 of 5") {
			t.Errorf("tab %s live count = %q", tc.key, c)
		}
		h.press("enter")
		if c := h.ctx(); !strings.Contains(c, `search "`+tc.word+`"`) {
			t.Errorf("tab %s chip = %q", tc.key, c)
		}
		h.press("/")
		h.typeText("zzz")
		h.press("esc")
		if c := h.ctx(); !strings.Contains(c, `search "`+tc.word+`"`) {
			t.Errorf("tab %s esc must revert to the earlier query: %q", tc.key, c)
		}
		h.press("esc")
		if !strings.Contains(h.model().message, "cleared") || strings.Contains(h.ctx(), "search \"") && !strings.Contains(h.ctx(), "cleared") {
			t.Errorf("tab %s esc message = %q", tc.key, h.model().message)
		}
		if !h.styledMessage(noticeInfo) {
			t.Errorf("tab %s: the cleared message is information", tc.key)
		}
	}
}

func TestSelectionKeysOnMemoriesAndOrphans(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("2", "j", "space")
	h.press("/")
	h.typeText("alpha")
	h.press("enter")
	if c := h.ctx(); !strings.Contains(c, "✓ 1 selected") {
		t.Errorf("memories selection bar = %q", c)
	}
	h.press("esc")
	if len(h.model().mem.list.selected) != 1 {
		t.Error("esc must not clear the selection")
	}
	h.press("tab", "space")
	if len(h.model().mem.list.selected) != 2 {
		t.Error("space with the preview focused")
	}
	h.press("tab")
	if got := h.helpRow(); !strings.Contains(got, "u unselect") {
		t.Errorf("help line = %q", got)
	}
	h.press("3")
	if got := h.helpRow(); !strings.Contains(got, "a select group") {
		t.Errorf("orphans help line = %q", got)
	}
}

func TestSessionsOnlyKeysSayNotAvailable(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	for _, tc := range []struct {
		key string
		tab string
	}{{"2", "Memories"}, {"3", "Orphans"}} {
		h.press(tc.key)
		for _, k := range []string{"enter", "o", "R", "e", "A", "L", "r", "p", "S", "t", "n"} {
			h.press(k)
			if want := "not available on " + tc.tab; h.model().message != want || h.model().notice != noticeInfo {
				t.Errorf("%s on %s: message %q", k, tc.tab, h.model().message)
			}
			h.model().message = ""
		}
		if h.quit || h.model().mode != modeNormal {
			t.Errorf("%s: a sessions-only key changed the state", tc.tab)
		}
	}
}

func TestStatsClickKeepsOnlyTheProjectChip(t *testing.T) {
	t.Parallel()
	h, _ := newViewsHarness(t)
	h.press("/")
	h.typeText("a")
	h.press("enter", "r", "space", "esc")
	h.press("4")
	h.clickProject("/tmp/other")
	c := h.ctx()
	if !strings.Contains(c, "project /tmp/other") || strings.Contains(c, "search") {
		t.Errorf("chips after the click: %q", c)
	}
}

func TestLinkJumpClearsFilterChip(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("r", "j", "j", "j", "space", "enter") // only the project of P
	if ids := p.viewIDs(); len(ids) != 1 || ids[0] != idP {
		t.Fatalf("filter view = %v", ids)
	}
	p.press("L", "enter")
	if p.model().applied.Enabled() || p.curID() != idB || !strings.Contains(p.model().message, "cleared filter") {
		t.Errorf("applied %v cursor %s message %q", p.model().applied, p.curID(), p.model().message)
	}
}

func TestRenamePromptHelpLine(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	h.press("R")
	if got := h.helpRow(); !strings.Contains(got, "⏎ save the title") {
		t.Errorf("rename help line = %q", got)
	}
	h.press("esc")
	h.press("d")
	if got := h.helpRow(); got != "y delete permanently · n/esc cancel" && !strings.HasPrefix(got, "y delete permanently · n/esc cancel") {
		t.Errorf("confirm help line = %q", got)
	}
	h.press("esc", "r")
	if got := h.helpRow(); !strings.HasPrefix(got, "space toggle · digits edit · ⏎ apply · esc cancel") {
		t.Errorf("filter help line = %q", got)
	}
}
