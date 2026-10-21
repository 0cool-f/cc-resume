package store

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// markSessionLive registers id as owned by this running test process.
func markSessionLive(t *testing.T, dir, id string) {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	body := `{"sessionId":"` + id + `","pid":` + strconv.Itoa(os.Getpid()) + `}`
	if err := os.WriteFile(filepath.Join(dir, "sessions", "1.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRedactSkipsSessionThatBecameLiveAfterPlanning(t *testing.T) {
	f := newRedactFixture(t)
	plan := PlanRedact(f.dir, f.sessions, f.sessions)
	markSessionLive(t, f.dir, f.id)
	snap := snapshotTree(t, f.dir)
	res := plan.Run(t.Context(), defaultOpt())[0]
	if len(res.Changed) != 0 || res.Skipped[SkipLive] == 0 {
		t.Errorf("result = %+v", res)
	}
	if snapshotTree(t, f.dir) != snap {
		t.Error("a file of a live session was rewritten")
	}
}

func TestRedactSkipsFileThatGotAHardLinkAfterPlanning(t *testing.T) {
	skipOnWindows(t)
	f := newRedactFixture(t)
	plan := PlanRedact(f.dir, f.sessions, f.sessions)
	hist := filepath.Join(f.dir, "file-history", f.id, "abc123@v1")
	twin := filepath.Join(t.TempDir(), "twin")
	if err := os.Link(hist, twin); err != nil {
		t.Skip(err)
	}
	before, _ := os.ReadFile(twin)
	res := plan.Run(t.Context(), defaultOpt())[0]
	if res.Skipped[SkipChanged] != 1 {
		t.Errorf("skipped = %v", res.Skipped)
	}
	if after, _ := os.ReadFile(twin); string(after) != string(before) {
		t.Error("the file with a new link was rewritten")
	}
	if len(res.Changed) != 3 || len(res.Failed) != 0 {
		t.Errorf("the other files must still be redacted: %+v", res)
	}
}

func TestRedactSkipsFileSwappedForSymlinkAfterPlanning(t *testing.T) {
	skipOnWindows(t)
	f := newRedactFixture(t)
	plan := PlanRedact(f.dir, f.sessions, f.sessions)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	content := "k " + fakeAWS(50)
	os.WriteFile(outside, []byte(content), 0o644)
	hist := filepath.Join(f.dir, "file-history", f.id, "abc123@v1")
	os.Remove(hist)
	if err := os.Symlink(outside, hist); err != nil {
		t.Fatal(err)
	}
	res := plan.Run(t.Context(), defaultOpt())[0]
	if st, err := os.Lstat(hist); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced")
	}
	if b, _ := os.ReadFile(outside); string(b) != content {
		t.Error("the file behind the symlink was rewritten")
	}
	if res.Skipped[SkipChanged]+res.Skipped[SkipNotRegular] == 0 {
		t.Errorf("skipped = %v", res.Skipped)
	}
}

func TestRedactSkipsFileReplacedByAnotherFileAfterPlanning(t *testing.T) {
	f := newRedactFixture(t)
	plan := PlanRedact(f.dir, f.sessions, f.sessions)
	hist := filepath.Join(f.dir, "file-history", f.id, "abc123@v1")
	content := "AWS=" + fakeAWS(51) + "\n"
	repl := hist + ".new"
	os.WriteFile(repl, []byte(content), 0o640)
	if err := os.Rename(repl, hist); err != nil {
		t.Fatal(err)
	}
	res := plan.Run(t.Context(), defaultOpt())[0]
	if res.Skipped[SkipChanged] != 1 {
		t.Errorf("skipped = %v", res.Skipped)
	}
	if b, _ := os.ReadFile(hist); string(b) != content {
		t.Error("a file that is not the planned one was rewritten")
	}
}

func TestRedactCancelStopsBetweenFilesAndLeavesNoTemps(t *testing.T) {
	f := newRedactFixture(t)
	plan := PlanRedact(f.dir, f.sessions, f.sessions)
	total := plan.FileCount()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opt := defaultOpt()
	opt.Progress = cancel
	res := plan.Run(ctx, opt)[0]
	if len(res.Changed) != 1 || res.Skipped[SkipCancelled] != total-1 {
		t.Errorf("changed %d, skipped %v, files %d", len(res.Changed), res.Skipped, total)
	}
	if left := leftoverTemps(t, f.dir); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
	// The unprocessed files are intact and a rerun finishes the job.
	res = PlanRedact(f.dir, f.sessions, f.sessions).Run(t.Context(), defaultOpt())[0]
	if len(res.Changed) != 3 { // subagent, tool result and snapshot; the binary file has nothing to change
		t.Errorf("rerun changed %d files", len(res.Changed))
	}
	for _, p := range []string{filepath.Join(f.proj, f.id+".jsonl")} {
		if b, _ := os.ReadFile(p); strings.Contains(string(b), f.aws) {
			t.Error("a key remains")
		}
	}
}
