package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// leftoverTree writes redaction temporaries in every place redaction can
// create one and returns their paths, plus files that must survive.
func leftoverTree(t *testing.T, dir string) (temps, keep []string) {
	t.Helper()
	write := func(rel, body string) string {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	temps = []string{
		write("projects/-p/.cc-resume-redact-111", "partial"),
		write("projects/-p/"+idA+"/subagents/.cc-resume-redact-222", "partial"),
		write("projects/-p/"+idA+"/tool-results/deep/er/.cc-resume-redact-333", "partial"),
		write("file-history/"+idA+"/x/y/.cc-resume-redact-444", "partial"),
	}
	keep = []string{
		write("projects/-p/"+idA+".jsonl", "{}\n"),
		write("projects/-p/"+idA+"/subagents/agent-1.jsonl", "{}\n"),
		write("projects/-p/"+idA+"/tool-results/r.txt", "r"),
		write("file-history/"+idA+"/f1", "h"),
		write("history.jsonl", "{}\n"),
		// not a place redaction writes to
		write("projects/-p/memory/.cc-resume-redact-555", "x"),
		write("tasks/session-aaaaaaaa/.cc-resume-redact-666", "x"),
	}
	return temps, keep
}

func TestTryLockSweepsLeftoverRedactTemps(t *testing.T) {
	dir := t.TempDir()
	temps, keep := leftoverTree(t, dir)
	outside := filepath.Join(t.TempDir(), "target")
	os.WriteFile(outside, []byte("keep me"), 0o600)
	link := filepath.Join(dir, "projects/-p/.cc-resume-redact-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	l, err := TryLock(LockPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if l.Swept() != len(temps) {
		t.Errorf("swept = %d, want %d", l.Swept(), len(temps))
	}
	for _, p := range temps {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s still exists", p)
		}
	}
	for _, p := range append(keep, link, outside) {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
	l.Release()
	again, err := TryLock(LockPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Release()
	if again.Swept() != 0 {
		t.Errorf("second lock swept %d", again.Swept())
	}
}

func TestProbeLockDoesNotSweepOrCreateTheLockFile(t *testing.T) {
	dir := t.TempDir()
	temps, _ := leftoverTree(t, dir)
	if err := ProbeLock(LockPath(dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(LockPath(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the probe created the lock file: %v", err)
	}
	held, err := TryLock(LockPath(dir)) // sweeps
	if err != nil {
		t.Fatal(err)
	}
	if err := ProbeLock(LockPath(dir)); !errors.Is(err, ErrLocked) {
		t.Errorf("probe while held: %v", err)
	}
	held.Release()
	leftoverTree(t, dir)
	if err := ProbeLock(LockPath(dir)); err != nil {
		t.Errorf("probe after release: %v", err)
	}
	if got := len(RedactTemps(dir)); got != len(temps) {
		t.Errorf("the probe removed temps: %d left, want %d", got, len(temps))
	}
}

func agedTemps(t *testing.T, temps []string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for _, p := range temps {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOrphansListAbandonedTempsAndDeleteThem(t *testing.T) {
	dir := copyTree(t)
	temps, _ := leftoverTree(t, dir)
	// a fresh temp may belong to a redaction that is running right now
	fresh := filepath.Join(dir, "projects/-p/.cc-resume-redact-fresh")
	os.WriteFile(fresh, []byte("x"), 0o600)
	agedTemps(t, temps[:3]) // the fourth stays fresh too
	r, err := ScanOrphansInfo(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []Orphan
	for _, o := range r.Orphans {
		if o.Kind == OrphanTemp {
			got = append(got, o)
		}
	}
	if len(got) != 3 {
		t.Fatalf("temp orphans = %d, want 3: %v", len(got), rels(t, dir, got))
	}
	if OrphanTemp.String() != "temp" || got[0].Files != 1 || got[0].Size != int64(len("partial")) {
		t.Errorf("orphan: %+v kind %s", got[0], OrphanTemp)
	}
	if r.Recent < 2 {
		t.Errorf("recent = %d, the fresh temps are counted", r.Recent)
	}
	res := DeleteOrphansResult(t.Context(), dir, got)
	if res.Err != nil || len(res.Removed) != 3 || res.Gone != 0 || res.Freed != int64(3*len("partial")) {
		t.Fatalf("result %+v", res)
	}
	for _, o := range got {
		if _, err := os.Lstat(o.Path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s still exists", o.Path)
		}
	}
	again := DeleteOrphansResult(t.Context(), dir, got)
	if again.Err != nil || again.Gone != 3 || again.Freed != 0 || len(again.Removed) != 3 {
		t.Errorf("second delete: %+v", again)
	}
}

func TestCheckOrphanSafeForTemps(t *testing.T) {
	dir := t.TempDir()
	temps, keep := leftoverTree(t, dir)
	if err := CheckOrphanSafe(dir, Orphan{Kind: OrphanTemp, Path: temps[0], Name: filepath.Base(temps[0])}); err != nil {
		t.Errorf("temp refused: %v", err)
	}
	bad := map[string]string{
		"a transcript":           keep[0],
		"outside the directory":  filepath.Join(t.TempDir(), ".cc-resume-redact-1"),
		"history.jsonl":          keep[4],
		"a task directory entry": filepath.Join(dir, "tasks/session-aaaaaaaa/.cc-resume-redact-666"),
	}
	for what, p := range bad {
		if err := CheckOrphanSafe(dir, Orphan{Kind: OrphanTemp, Path: p, Name: filepath.Base(p)}); err == nil {
			t.Errorf("%s accepted", what)
		}
	}
	link := filepath.Join(dir, "projects/-p/.cc-resume-redact-link")
	if err := os.Symlink(keep[0], link); err == nil {
		if err := CheckOrphanSafe(dir, Orphan{Kind: OrphanTemp, Path: link, Name: filepath.Base(link)}); err == nil {
			t.Error("symlink accepted")
		}
	}
}

func TestDeleteCheckedCountsWhatWasAlreadyGone(t *testing.T) {
	dir := copyTree(t)
	all := scan(t, dir)
	var list []Session
	for _, s := range all {
		list = append(list, s)
	}
	plan, err := PlanDelete(dir, all[idD], list)
	if err != nil {
		t.Fatal(err)
	}
	first, err := DeleteChecked(dir, plan)
	if err != nil || first.Gone || first.Freed <= 0 {
		t.Fatalf("first: %+v %v", first, err)
	}
	second, err := DeleteChecked(dir, plan)
	if err != nil {
		t.Fatalf("second delete of the same plan failed: %v", err)
	}
	if !second.Gone || second.Freed != 0 {
		t.Errorf("second: %+v", second)
	}
}

func TestMemoryDeleteOfAGoneFileIsNotAFailure(t *testing.T) {
	dir := copyTree(t)
	m := scanMems(t, dir)
	plan, err := PlanMemoryDelete(dir, []Memory{m["-tmp-demo/user_role.md"], m["-tmp-demo/gone.md"]})
	if err != nil {
		t.Fatal(err)
	}
	first := ApplyMemoryPlanResult(t.Context(), dir, plan)
	if len(first.Errs) != 0 || first.Removed != 2 || first.Gone != 0 || first.Failed != 0 || first.Freed <= 0 {
		t.Fatalf("first: %+v", first)
	}
	second := ApplyMemoryPlanResult(t.Context(), dir, plan)
	if len(second.Errs) != 0 || second.Removed != 0 || second.Gone != 2 || second.Failed != 0 || second.Freed != 0 {
		t.Errorf("second: %+v", second)
	}
}

func TestShortErrDropsFullPaths(t *testing.T) {
	_, err := os.Lstat(filepath.Join(t.TempDir(), "sub", "gone.jsonl"))
	if got := ShortErr(err); got != "gone.jsonl: file no longer exists" {
		t.Errorf("not exist: %q", got)
	}
	perm := &fs.PathError{Op: "open", Path: "/a/b/secret.md", Err: fs.ErrPermission}
	if got := ShortErr(perm); got != "secret.md: permission denied" {
		t.Errorf("permission: %q", got)
	}
	wrapped := errors.Join(errors.New("first"), &fs.PathError{Op: "unlinkat", Path: "/x/y/z", Err: fs.ErrNotExist})
	if got := ShortErr(wrapped); got != "first; z: file no longer exists" {
		t.Errorf("joined: %q", got)
	}
	if ShortErr(nil) != "" || ShortErr(errors.New("plain text")) != "plain text" {
		t.Error("plain errors change")
	}
}

func TestScanOrderIsDeterministicOnEqualTimestamps(t *testing.T) {
	now := time.Now()
	a := Session{ProjectDir: "-b", ID: "x", LastActive: now}
	b := Session{ProjectDir: "-a", ID: "z", LastActive: now}
	c := Session{ProjectDir: "-a", ID: "y", LastActive: now}
	if !sessionBefore(c, b) || !sessionBefore(b, a) || sessionBefore(a, c) {
		t.Error("ties are not ordered by project directory and id")
	}
}
