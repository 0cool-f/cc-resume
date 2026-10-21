package store

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// endsAfter is a context that reports itself cancelled from its n-th Err call
// on, so a test can stop a job at a chosen point without timers.
type endsAfter struct {
	context.Context
	n     int64
	calls atomic.Int64
}

func (c *endsAfter) Err() error {
	if c.calls.Add(1) >= c.n {
		return context.Canceled
	}
	return nil
}

func (c *endsAfter) Done() <-chan struct{} { return nil }

func stopAfter(n int64) context.Context { return &endsAfter{Context: context.Background(), n: n} }

func TestDeleteOrphansCancelledStopsBetweenEntries(t *testing.T) {
	dir := copyTree(t)
	list, _ := ScanOrphans(dir)
	r := DeleteOrphansResult(stopAfter(3), dir, list)
	if len(r.Removed) != 2 || r.Err == nil {
		t.Fatalf("removed=%v err=%v", r.Removed, r.Err)
	}
	for _, o := range list[2:] {
		if _, err := os.Lstat(o.Path); err != nil {
			t.Errorf("%s was removed after the cancel", o.Path)
		}
	}
}

func TestApplyMemoryPlanCancelledKeepsTheRest(t *testing.T) {
	dir := copyTree(t)
	m := scanMems(t, dir)
	plan, err := PlanMemoryDelete(dir, []Memory{m["-tmp-demo/user_role.md"], m["-tmp-demo/feedback_testing.md"]})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := ApplyMemoryPlanResult(ctx, dir, plan); len(r.Errs) == 0 {
		t.Error("a cancelled apply must say so")
	}
	for _, name := range []string{"user_role.md", "feedback_testing.md"} {
		if _, err := os.Stat(filepath.Join(dir, "projects", "-tmp-demo", "memory", name)); err != nil {
			t.Errorf("%s was removed after the cancel", name)
		}
	}
}
