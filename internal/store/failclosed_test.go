package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// bigRefLine is a record over MaxLine that references the team of rgLead.
func bigRefLine() string {
	return `{"type":"assistant","team_name":"session-1955e2fb","pad":"` + strings.Repeat("x", MaxLine) + `"}` + "\n"
}

func TestTeamRefsOfFailsClosedOnOversizedLine(t *testing.T) {
	dir := t.TempDir()
	p := rgTranscript(t, dir, "-p", rgLive, bigRefLine())
	if _, err := teamRefsOf([]string{p}); !errors.Is(err, errRefsSkipped) {
		t.Fatalf("err = %v, want errRefsSkipped", err)
	}
	if _, err := teamRefsOf([]string{p}); !errors.Is(err, errRefsSkipped) {
		t.Fatalf("second call err = %v, want errRefsSkipped", err)
	}
	parsed, err := parseFile(p)
	if err != nil || !parsed.TeamRefsPartial {
		t.Fatalf("partial = %v, err = %v", parsed.TeamRefsPartial, err)
	}
}

func TestDeleteKeepsTeamWhenTranscriptHasOversizedLine(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-p", rgLead, "")
	rgTranscript(t, dir, "-p", rgLive, bigRefLine())
	team, tasks := teamTree(t, dir)
	all, _ := Scan(Options{ClaudeDir: dir})
	for _, s := range all {
		if s.ID != rgLead {
			continue
		}
		plan, err := PlanDelete(dir, s, all)
		if err != nil {
			t.Fatal(err)
		}
		if err := Delete(dir, plan); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{team, tasks} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed although a transcript line was not searched", filepath.Base(p))
		}
	}
}

func TestAggregateCountsUnreadableFilesAndSkipsCache(t *testing.T) {
	list := []secretFile{{rel: "a", path: "/a"}, {rel: "b", path: "/b"}, {rel: "c", path: "/c"}}
	rep, entries := aggregate(list, []fileResult{
		{ok: true, failed: true},
		{entry: secretCacheEntry{Size: 1, Unscanned: true}, ok: true},
		{},
	})
	if rep.Unscanned != 2 {
		t.Errorf("Unscanned = %d, want 2", rep.Unscanned)
	}
	if _, ok := entries["/a"]; ok {
		t.Error("a failed file was cached")
	}
	if !entries["/b"].Unscanned {
		t.Error("an oversized file is not cached as such")
	}
	if _, ok := entries["/c"]; ok {
		t.Error("an ignored file was cached")
	}
}

func TestScanFileOversizedTextIsUnscanned(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.txt")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(128<<20 + 1)
	f.Close()
	if err != nil {
		t.Skip(err)
	}
	sf := secretFile{rel: "big.txt", path: p, text: true}
	r := scanFile(sf, nil)
	if !r.ok || r.failed || !r.entry.Unscanned {
		t.Fatalf("result = %+v", r)
	}
	rep, entries := aggregate([]secretFile{sf}, []fileResult{r})
	if rep.Unscanned != 1 || !entries[p].Unscanned {
		t.Errorf("report = %+v", rep)
	}
	if !scanFile(sf, entries).entry.Unscanned {
		t.Error("cached entry lost the unscanned mark")
	}
}

func TestClearReadOnlyFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	clearReadOnly(f)
	st, err := os.Stat(f)
	if err != nil || st.Mode().Perm()&0o200 == 0 {
		t.Fatalf("file still read-only: %v, %v", st, err)
	}
	if err := removeFile(f); err != nil {
		t.Errorf("removeFile after clearing: %v", err)
	}
}

func TestClearReadOnlyFileLeavesLinkTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	target := filepath.Join(t.TempDir(), "target")
	os.WriteFile(target, []byte("x"), 0o444)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	clearReadOnly(link)
	st, _ := os.Stat(target)
	if st.Mode().Perm() != 0o444 {
		t.Errorf("target mode changed to %v", st.Mode().Perm())
	}
}
