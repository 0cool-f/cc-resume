package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const idE = "eeeeeeee-0000-4000-8000-000000000005"

// writeEmptySession adds a session without any real user prompt, last active
// on 2026-05-01.
func writeEmptySession(t *testing.T, dir string) {
	t.Helper()
	proj := filepath.Join(dir, "projects", "-tmp-demo")
	line := `{"isSidechain":false,"type":"user","message":{"role":"user","content":"<command-name>/clear</command-name>"},` +
		`"timestamp":"2026-05-01T10:00:00.000Z","cwd":"/tmp/demo","sessionId":"` + idE + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(proj, idE+".jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
}

// markLive registers idE as owned by this running test process.
func markLive(t *testing.T, dir string) {
	t.Helper()
	body := `{"sessionId":"` + idE + `","pid":` + strconv.Itoa(os.Getpid()) + `}`
	if err := os.WriteFile(filepath.Join(dir, "sessions", "1.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newRulesHarness(t *testing.T) (*harness, string) {
	t.Helper()
	dir := copyFixtures(t)
	writeEmptySession(t, dir)
	return newHarness(t, dir, 120, 40), dir
}

func (h *harness) selectedIDs() map[string]bool {
	out := map[string]bool{}
	for k := range h.model().selected {
		out[k[strings.LastIndex(k, "/")+1:]] = true
	}
	return out
}

func (h *harness) wantSelected(ids ...string) {
	h.t.Helper()
	sel := h.selectedIDs()
	if len(sel) != len(ids) {
		h.t.Errorf("selected %v, want %v", sel, ids)
		return
	}
	for _, id := range ids {
		if !sel[id] {
			h.t.Errorf("selected %v, want %v", sel, ids)
		}
	}
}

func TestRulesDialogOpenAndCancel(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r")
	if h.model().mode != modeRules {
		t.Fatal("r did not open the rules dialog")
	}
	scr := h.screen()
	for _, want := range []string{"Filter sessions", "[ ] empty", "[ ] older than 30 days", "[ ] fewer than 3 messages",
		"[ ] project: /tmp/demo", "[ ] larger than 100 MiB", "no criterion enabled"} {
		if !strings.Contains(scr, want) {
			t.Errorf("dialog lacks %q", want)
		}
	}
	h.press("space", "esc")
	if h.model().mode != modeNormal || len(h.selectedIDs()) != 0 {
		t.Error("esc must close the dialog without selecting")
	}
}

func TestRulesToggleAndLiveCount(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r", "space")
	if !strings.Contains(h.screen(), "[x] empty") || !strings.Contains(h.screen(), "matches 1 sessions, 0.0 MiB") {
		t.Errorf("empty rule: %s", h.screen())
	}
	h.press("j", "space") // older than 30 days: E is 61 days old
	if !strings.Contains(h.screen(), "matches 1 sessions") {
		t.Error("empty and older than 30 days should match E")
	}
	h.press("7", "0") // first digit replaces 30
	if !strings.Contains(h.screen(), "older than 70 days") || !strings.Contains(h.screen(), "matches 0 sessions") {
		t.Errorf("number edit: %s", h.screen())
	}
	h.press("backspace")
	if !strings.Contains(h.screen(), "older than 7 days") || !strings.Contains(h.screen(), "matches 1 sessions") {
		t.Error("backspace did not shorten the number")
	}
	h.press("space")
	if !strings.Contains(h.screen(), "[ ] older than 7 days") {
		t.Error("space did not switch the criterion off")
	}
}

func TestRulesDigitEnablesCriterion(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r", "j", "j", "5")
	if !strings.Contains(h.screen(), "[x] fewer than 5 messages") {
		t.Errorf("typing a number must enable its criterion: %s", h.screen())
	}
	h.press("k", "9") // moving resets edit mode: digit replaces the number
	if !strings.Contains(h.screen(), "[x] older than 9 days") {
		t.Error("digit on the older row not applied")
	}
	h.press("up", "up", "9") // empty row has no number
	if strings.Contains(h.screen(), "[x] empty") || h.model().rules.rule.OlderDays != 9 {
		t.Error("digit changed a row without a number")
	}
}

func TestRulesApplyFiltersTheList(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r", "j", "space", "enter") // older than 30 days: A, B, C, D, E
	if h.model().mode != modeNormal {
		t.Fatal("enter did not close the dialog")
	}
	if len(h.viewIDs()) != 5 || len(h.selectedIDs()) != 0 {
		t.Errorf("filter must narrow without selecting: view %d, selected %d", len(h.viewIDs()), len(h.selectedIDs()))
	}
	if !strings.Contains(h.screen(), ">30d") || !strings.Contains(h.model().message, "filter: 5 sessions") {
		t.Errorf("chip or message missing: %q\n%s", h.model().message, h.screen())
	}
	if h.model().notice != noticeInfo {
		t.Error("the filter message is information")
	}
}

func TestRulesApplyMovesCursorToFirstMatch(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("G", "r", "space", "enter") // empty: E only, applied from the last row
	if h.curID() != idE || len(h.viewIDs()) != 1 {
		t.Errorf("cursor %s view %v", h.curID(), h.viewIDs())
	}
}

func TestRulesApplyKeepsSelection(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("G", "space") // oldest session (A) stays selected
	h.press("r", "space", "enter")
	h.wantSelected(idA)
	if !strings.Contains(h.screen(), "✓ 1 selected") || !strings.Contains(h.screen(), "1 hidden") {
		t.Errorf("selection hidden by the filter is not counted:\n%s", h.screen())
	}
}

func TestRulesReopenShowsAppliedCriteria(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r", "space", "enter")
	h.press("r")
	if !strings.Contains(h.screen(), "[x] empty") {
		t.Errorf("reopened dialog lacks the applied criteria:\n%s", h.screen())
	}
	h.press("space", "esc") // switch it off, then cancel: the list is unchanged
	if len(h.viewIDs()) != 1 || h.model().applied.Empty != true {
		t.Error("esc must leave the applied filter alone")
	}
	h.press("r")
	if !strings.Contains(h.screen(), "[x] empty") {
		t.Error("cancelled edits leaked into the next opening")
	}
}

func TestRulesExcludeLive(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	writeEmptySession(t, dir)
	markLive(t, dir)
	h := newHarness(t, dir, 120, 40)
	h.press("r", "space")
	if !strings.Contains(h.screen(), "matches 0 sessions, 0.0 MiB (1 live excluded)") {
		t.Errorf("live count: %s", h.screen())
	}
	h.press("enter")
	if h.model().mode != modeRules || len(h.viewIDs()) != 5 {
		t.Errorf("zero matches must keep the dialog open: mode %v view %d", h.model().mode, len(h.viewIDs()))
	}
	if !strings.Contains(h.model().message, "no session matches") || h.model().notice != noticeInfo {
		t.Errorf("message: %q", h.model().message)
	}
	h.press("esc")
	if h.model().mode != modeNormal || h.model().applied.Enabled() {
		t.Error("esc must close the dialog without applying")
	}
}

func TestRulesProjectFollowsCursor(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	for h.model().current().Cwd != "/tmp/other" {
		h.press("j")
	}
	h.press("r", "j", "j", "j", "space")
	if !strings.Contains(h.screen(), "[x] project: /tmp/other") || !strings.Contains(h.screen(), "matches 1 sessions") {
		t.Errorf("project rule: %s", h.screen())
	}
	h.press("enter")
	if ids := h.viewIDs(); len(ids) != 1 || ids[0] != idD {
		t.Errorf("view = %v", ids)
	}
}

func TestRulesNeedACriterion(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r", "enter")
	if h.model().mode != modeRules || !strings.Contains(h.model().message, "enable at least one") {
		t.Errorf("mode %v message %q", h.model().mode, h.model().message)
	}
}

func TestRulesLargerAndFewer(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r", "j", "j", "space") // fewer than 3 messages: B, C, D, E
	if !strings.Contains(h.screen(), "matches 4 sessions") {
		t.Errorf("fewer than 3: %s", h.screen())
	}
	h.press("j", "j", "space") // larger than 100 MiB: nothing in the fixtures
	if !strings.Contains(h.screen(), "matches 0 sessions") {
		t.Error("larger than 100 MiB must exclude the small fixtures")
	}
	h.press("0")
	if !strings.Contains(h.screen(), "larger than 0 MiB") || !strings.Contains(h.screen(), "matches 4 sessions") {
		t.Errorf("larger than 0: %s", h.screen())
	}
}

func TestRulesDialogIgnoresMouseAndTabs(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r")
	h.click(5, bodyTop+1)
	h.wheel(10, 10, false)
	h.press("2")
	if h.model().mode != modeRules || h.model().tab != tabSessions {
		t.Error("dialog was left by mouse or tab key")
	}
}

func TestRulesStateSurvivesReopen(t *testing.T) {
	t.Parallel()
	h, _ := newRulesHarness(t)
	h.press("r", "j", "5", "esc", "r")
	if !strings.Contains(h.screen(), "[x] older than 5 days") {
		t.Error("rule not remembered")
	}
}

func TestGoldenRulesDialog(t *testing.T) {
	t.Parallel()
	h, dir := newRulesHarness(t)
	fixedMtimes(t, dir)
	h.press("r", "space", "j", "space", "5")
	golden(t, "rules", normalize(h.screen(), dir))
}
