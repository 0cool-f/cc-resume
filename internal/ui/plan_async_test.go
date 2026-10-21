package ui

import (
	"strings"
	"testing"
)

// d plans off the update loop: the dialog opens only when the plans arrive,
// and esc or a superseding request drops the stale result.
func TestDeletePlanningIsAsync(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 140, 40)

	next, cmd := h.m.Update(keyMsg("d"))
	h.m = next
	if m := h.model(); !m.planning || m.mode == modeConfirm || !strings.Contains(h.screen(), "planning delete") {
		t.Fatalf("not planning while the plan runs: planning=%v mode=%v", m.planning, m.mode)
	}
	msgs := cmdMsgsWithin(cmd, jobMsgWait)
	h.press("esc")
	if h.model().planning {
		t.Fatal("esc did not cancel the planning")
	}
	for _, msg := range msgs {
		h.send(msg)
	}
	if h.model().mode == modeConfirm {
		t.Error("a cancelled plan opened the dialog")
	}

	// A second d supersedes the first; only its result opens the dialog.
	next, first := h.m.Update(keyMsg("d"))
	h.m = next
	old := cmdMsgsWithin(first, jobMsgWait)
	next, second := h.m.Update(keyMsg("d"))
	h.m = next
	for _, msg := range old {
		h.send(msg)
	}
	if h.model().mode == modeConfirm {
		t.Error("a superseded plan opened the dialog")
	}
	for _, msg := range cmdMsgsWithin(second, jobMsgWait) {
		h.send(msg)
	}
	if m := h.model(); m.mode != modeConfirm || len(m.plans) != 1 {
		t.Errorf("current plan: mode %v plans %d", m.mode, len(m.plans))
	}
}
