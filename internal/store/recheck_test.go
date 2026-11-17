package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ctxHook is a context that runs hook on every Err call, which orphan deletion
// makes once per entry.
type ctxHook struct {
	context.Context
	hook func(call int)
	n    int
}

func (c *ctxHook) Err() error {
	c.n++
	c.hook(c.n)
	return c.Context.Err()
}

// A session that starts using an orphan while the deletion runs protects the
// entries not yet removed.
func TestOrphanDeleteRechecksLivenessPerEntry(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-p", "bbbbbbbb-0000-4000-8000-000000000001", "")
	rgWrite(t, filepath.Join(dir, "file-history", "aaaaaaaa-0000-4000-8000-000000000001", "f@v1"), "backup")
	rgWrite(t, filepath.Join(dir, "file-history", "aaaaaaaa-0000-4000-8000-000000000002", "f@v1"), "backup")
	rgAge(filepath.Join(dir, "file-history"), 2*time.Hour)
	scan, err := ScanOrphansInfo(dir)
	if err != nil || len(scan.Orphans) != 2 {
		t.Fatalf("scan %+v err %v", scan, err)
	}
	ctx := &ctxHook{Context: t.Context(), hook: func(call int) {
		if call == 2 {
			rgLiveFile(t, dir, filepath.Base(scan.Orphans[1].Path), time.Now())
		}
	}}
	r := DeleteOrphansResult(ctx, dir, scan.Orphans)
	if _, err := os.Stat(scan.Orphans[0].Path); err == nil {
		t.Error("the first orphan was not removed")
	}
	if _, err := os.Stat(scan.Orphans[1].Path); err != nil {
		t.Errorf("an orphan claimed by a session started during the run was removed: %+v", r)
	}
}

// A plan made when no dated file existed still notices files that appear.
func TestDeleteRefusesNewFilesWhenPlanSawNoDatedFile(t *testing.T) {
	dir := t.TempDir()
	id := "bbbbbbbb-0000-4000-8000-000000000001"
	path := rgTranscript(t, dir, "-p", id, "")
	future := time.Now().Add(24 * time.Hour)
	os.Chtimes(path, future, future)
	list, _ := Scan(Options{ClaudeDir: dir})
	plan, err := PlanDelete(dir, list[0], list)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Newest.IsZero() {
		t.Fatalf("Newest = %v, want zero", plan.Newest)
	}
	rgWrite(t, filepath.Join(dir, "projects", "-p", id, "subagents", "agent-x.jsonl"), "{}\n")
	if _, err := DeleteChecked(dir, plan); !errors.Is(err, ErrChangedSincePlan) {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("the transcript was removed")
	}
}

// Each broken index row is counted by what happened to it: removed, kept
// because its line names other files, or already gone.
func TestMemoryBrokenRowsAreCountedPerRow(t *testing.T) {
	dir := t.TempDir()
	mem := filepath.Join(dir, "projects", "-p", "memory")
	rgWrite(t, filepath.Join(mem, IndexFile), "- [Ghost](ghost.md) - gone file\n- [A](a.md) and [B](b.md) - shared line\n")
	pick := func(name string) Memory { return Memory{ProjectDir: "-p", Project: "p", File: name, Broken: true} }
	plan, err := PlanMemoryDelete(dir, []Memory{pick("ghost.md"), pick("a.md"), pick("lost.md")})
	if err != nil {
		t.Fatal(err)
	}
	r := ApplyMemoryPlanResult(t.Context(), dir, plan)
	if r.Removed != 1 || r.Failed != 1 || r.Gone != 1 {
		t.Errorf("result %+v", r)
	}
	if got := readFile(t, filepath.Join(mem, IndexFile)); got != "- [A](a.md) and [B](b.md) - shared line\n" {
		t.Errorf("index = %q", got)
	}
}
