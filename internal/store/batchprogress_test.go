package store

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
)

// The progress callback sees every planned session once, up to the batch size,
// and the plans equal those of a run without it.
func TestPlanDeleteBatchProgress(t *testing.T) {
	isolateDomains(t)
	dir := t.TempDir()
	for i := range 12 {
		rgTranscript(t, dir, "-p", fmt.Sprintf("%08x-0000-4000-8000-%012d", i, i), "")
	}
	all, _ := Scan(Options{ClaudeDir: dir})
	var mu sync.Mutex
	seen := map[int]bool{}
	total := 0
	res, err := PlanDeleteBatchProgress(dir, all, all, func(done, n int) {
		mu.Lock()
		defer mu.Unlock()
		seen[done], total = true, n
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != len(all) || len(seen) != len(all) {
		t.Fatalf("progress saw %d distinct counts of total %d, want %d", len(seen), total, len(all))
	}
	for i := 1; i <= len(all); i++ {
		if !seen[i] {
			t.Errorf("count %d never reported", i)
		}
	}
	plain, err := PlanDeleteBatch(dir, all, all)
	if err != nil || !reflect.DeepEqual(plain, res) {
		t.Errorf("progress run differs from the plain run (err %v)", err)
	}
}
