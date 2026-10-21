package store

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// A batch plan equals one PlanDelete per session, in input order, and leaves
// live sessions out.
func TestPlanDeleteBatchMatchesSinglePlans(t *testing.T) {
	isolateDomains(t)
	dir := t.TempDir()
	for i := range 24 {
		id := fmt.Sprintf("%08x-0000-4000-8000-%012d", i%5, i)
		rgTranscript(t, dir, fmt.Sprintf("-p%d", i%3), id, "")
		rgWrite(t, filepath.Join(dir, "file-history", id, "f"), "x")
	}
	rgLiveFile(t, dir, fmt.Sprintf("%08x-0000-4000-8000-%012d", 0, 0), time.Now())
	all, _ := Scan(Options{ClaudeDir: dir})
	res, err := PlanDeleteBatch(dir, all, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || len(res.Entries) != len(all)-1 {
		t.Fatalf("skipped %d entries %d of %d", len(res.Skipped), len(res.Entries), len(all))
	}
	i := 0
	for _, s := range all {
		if s.Live {
			continue
		}
		want, err := PlanDelete(dir, s, all)
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Entries[i].Plan; !reflect.DeepEqual(got, want) {
			t.Errorf("session %s:\nbatch  %+v\nsingle %+v", s.ID[:8], got, want)
		}
		i++
	}
}

// One bad id fails the whole batch, as a single plan would.
func TestPlanDeleteBatchRefusesBadID(t *testing.T) {
	dir := t.TempDir()
	if _, err := PlanDeleteBatch(dir, []Session{{ID: "../x"}}, nil); err == nil {
		t.Error("bad id accepted")
	}
}
