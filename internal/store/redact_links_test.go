package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	linkIDA = "aaaaaaaa-0000-4000-8000-00000000000a"
	linkIDB = "bbbbbbbb-0000-4000-8000-00000000000b"
	linkIDC = "cccccccc-0000-4000-8000-00000000000c"
)

// linkedFixture is a claude dir with sessions A, B and C; one file-history
// snapshot holding a key is hard-linked into A and B, and C stands apart.
type linkedFixture struct {
	dir      string
	key      string
	pathA    string
	pathB    string
	sessions map[string]Session
}

func newLinkedFixture(t *testing.T) linkedFixture {
	t.Helper()
	skipOnWindows(t)
	dir := t.TempDir()
	f := linkedFixture{dir: dir, key: fakeAWS(31)}
	for _, id := range []string{linkIDA, linkIDB, linkIDC} {
		writeRec(t, filepath.Join(dir, "projects", "-tmp-x", id+".jsonl"), "hello "+id[:1])
	}
	f.pathA = filepath.Join(dir, "file-history", linkIDA, "snap@v1")
	f.pathB = filepath.Join(dir, "file-history", linkIDB, "snap@v1")
	os.MkdirAll(filepath.Dir(f.pathA), 0o755)
	os.MkdirAll(filepath.Dir(f.pathB), 0o755)
	if err := os.WriteFile(f.pathA, []byte("K="+f.key+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f.pathA, f.pathB); err != nil {
		t.Skipf("hard links are not supported here: %v", err)
	}
	f.sessions = map[string]Session{}
	for _, s := range scanSessions(t, dir) {
		f.sessions[s.ID] = s
	}
	return f
}

func (f linkedFixture) batch(ids ...string) []Session {
	var out []Session
	for _, id := range ids {
		out = append(out, f.sessions[id])
	}
	return out
}

func (f linkedFixture) all() []Session { return f.batch(linkIDA, linkIDB, linkIDC) }

func changedFiles(rs []RedactResult) (files, values int) {
	for _, r := range rs {
		files += len(r.Changed)
		values += r.Values()
	}
	return
}

func TestRedactBatchWithAllLinksRewritesEveryLinkOnce(t *testing.T) {
	f := newLinkedFixture(t)
	idBefore, _ := fileIdentity(f.pathA)
	plan := PlanRedact(f.dir, f.batch(linkIDA, linkIDB), f.all())
	if plan.FileCount() != 3 { // two transcripts and the shared file once
		t.Errorf("FileCount = %d, want 3", plan.FileCount())
	}
	calls := 0
	opt := defaultOpt()
	opt.Progress = func() { calls++ }
	rs := plan.Run(t.Context(), opt)
	if files, values := changedFiles(rs); files != 1 || values != 1 {
		t.Errorf("changed %d files, %d values, want 1 and 1: %+v", files, values, rs)
	}
	if calls != 3 {
		t.Errorf("Progress called %d times", calls)
	}
	for _, r := range rs {
		if r.Skipped[SkipHardLinked] != 0 || len(r.Failed) != 0 || r.Err != "" {
			t.Errorf("result = %+v", r)
		}
	}
	for _, p := range []string{f.pathA, f.pathB} {
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), f.key) || !strings.Contains(string(b), "[REDACTED:aws-access-key-id]") {
			t.Errorf("%s was not redacted", filepath.Base(filepath.Dir(p)))
		}
	}
	idA, _ := fileIdentity(f.pathA)
	idB, _ := fileIdentity(f.pathB)
	if idA == idBefore || idB == idBefore || idA == idB {
		t.Error("every link must become its own new file")
	}
	if n := linkCount(f.pathA); n != 1 {
		t.Errorf("link count after the rewrite = %d", n)
	}
	if left := leftoverTemps(t, f.dir); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func leftoverTemps(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".cc-resume-redact-") {
			out = append(out, d.Name())
		}
		return nil
	})
	return out
}

func TestRedactBatchOrderDoesNotMatter(t *testing.T) {
	f := newLinkedFixture(t)
	rs := PlanRedact(f.dir, f.batch(linkIDB, linkIDA), f.all()).Run(t.Context(), defaultOpt())
	if files, _ := changedFiles(rs); files != 1 || len(rs[0].Changed) != 1 {
		t.Errorf("results = %+v", rs)
	}
}

func TestRedactSingleSessionSkipsSharedFileWithHint(t *testing.T) {
	f := newLinkedFixture(t)
	before, _ := os.ReadFile(f.pathB)
	plan := PlanRedact(f.dir, f.batch(linkIDA), f.all())
	rs := plan.Run(t.Context(), defaultOpt())
	r := rs[0]
	if r.Skipped[SkipHardLinked] != 1 || r.OutsideLinks != 1 || len(r.Changed) != 0 {
		t.Errorf("result = %+v", r)
	}
	if got := SkipText(r.Skipped, r.OutsideLinks); got != "1 hard-linked (1 link outside the selection)" {
		t.Errorf("SkipText = %q", got)
	}
	hint := plan.Hint()
	want := "1 file is shared with sessions not selected; select them too to redact these files (" + linkIDB[:8] + ")"
	if hint != want {
		t.Errorf("hint = %q", hint)
	}
	if strings.Contains(hint, f.dir) || strings.Contains(hint, linkIDC[:8]) {
		t.Errorf("hint names a path or an unrelated session: %q", hint)
	}
	if after, _ := os.ReadFile(f.pathB); string(after) != string(before) {
		t.Error("the shared file changed")
	}
}

func TestRedactLiveSessionInBatchBlocksSharedFile(t *testing.T) {
	f := newLinkedFixture(t)
	live := f.sessions[linkIDB]
	live.Live = true
	before, _ := os.ReadFile(f.pathA)
	rs := PlanRedact(f.dir, []Session{f.sessions[linkIDA], live}, nil).Run(t.Context(), defaultOpt())
	if rs[1].Err != "session is live" {
		t.Errorf("live result = %+v", rs[1])
	}
	if rs[0].Skipped[SkipHardLinked] != 1 || len(rs[0].Changed) != 0 {
		t.Errorf("result = %+v", rs[0])
	}
	if after, _ := os.ReadFile(f.pathA); string(after) != string(before) {
		t.Error("a file linked into a live session was rewritten")
	}
}

func TestRedactDryRunCountsSharedFileOnce(t *testing.T) {
	f := newLinkedFixture(t)
	before, _ := os.ReadFile(f.pathA)
	opt := defaultOpt()
	opt.DryRun = true
	rs := PlanRedact(f.dir, f.batch(linkIDA, linkIDB), f.all()).Run(t.Context(), opt)
	if files, values := changedFiles(rs); files != 1 || values != 1 {
		t.Errorf("dry run counted %d files, %d values", files, values)
	}
	if after, _ := os.ReadFile(f.pathB); string(after) != string(before) {
		t.Error("a dry run changed the file")
	}
}

func TestRedactLinkOutsideAnySessionStaysSkippedInBatch(t *testing.T) {
	f := newLinkedFixture(t)
	if err := os.Link(f.pathA, filepath.Join(t.TempDir(), "twin")); err != nil {
		t.Skip(err)
	}
	plan := PlanRedact(f.dir, f.batch(linkIDA, linkIDB), f.all())
	rs := plan.Run(t.Context(), defaultOpt())
	if files, _ := changedFiles(rs); files != 0 {
		t.Error("a file with a link outside the batch was rewritten")
	}
	if rs[0].Skipped[SkipHardLinked] != 1 || rs[0].OutsideLinks != 1 || plan.Hint() != "" {
		t.Errorf("result = %+v hint = %q", rs[0], plan.Hint())
	}
}

func TestRedactBatchInvalidatesCachesOfEveryLink(t *testing.T) {
	f := newLinkedFixture(t)
	sc := filepath.Join(t.TempDir(), "secrets.json")
	scanAll(t, f.dir, sc)
	if len(loadSecretCache(sc)) == 0 {
		t.Fatal("the scan wrote no cache entries")
	}
	opt := defaultOpt()
	opt.SecretsCache = sc
	PlanRedact(f.dir, f.batch(linkIDA, linkIDB), f.all()).Run(t.Context(), opt)
	entries := loadSecretCache(sc)
	for _, p := range []string{f.pathA, f.pathB} {
		if _, ok := entries[p]; ok {
			t.Errorf("a cache entry of %s survived", filepath.Base(filepath.Dir(p)))
		}
	}
}

func TestRedactPartialLinkFailureIsRerunnable(t *testing.T) {
	f := newLinkedFixture(t)
	if os.Geteuid() == 0 {
		t.Skip("directory permissions do not stop root")
	}
	dirB := filepath.Dir(f.pathB)
	os.Chmod(dirB, 0o500) // the second link's directory refuses a new file
	t.Cleanup(func() { os.Chmod(dirB, 0o755) })
	rs := PlanRedact(f.dir, f.batch(linkIDA, linkIDB), f.all()).Run(t.Context(), defaultOpt())
	failed := 0
	for _, r := range rs {
		failed += len(r.Failed)
	}
	if failed != 1 {
		t.Fatalf("results = %+v", rs)
	}
	a, _ := os.ReadFile(f.pathA)
	b, _ := os.ReadFile(f.pathB)
	if strings.Contains(string(a), f.key) || !strings.Contains(string(b), f.key) {
		t.Fatalf("expected the first link redacted and the second intact: %q %q", a, b)
	}
	os.Chmod(dirB, 0o755)
	rs = PlanRedact(f.dir, f.batch(linkIDA, linkIDB), f.all()).Run(t.Context(), defaultOpt())
	if files, values := changedFiles(rs); files != 1 || values != 1 {
		t.Errorf("rerun changed %d files, %d values: %+v", files, values, rs)
	}
	if b, _ := os.ReadFile(f.pathB); strings.Contains(string(b), f.key) {
		t.Error("the rerun left the key")
	}
	if left := leftoverTemps(t, f.dir); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
