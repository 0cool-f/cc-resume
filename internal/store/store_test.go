package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	idA = "aaaaaaaa-0000-4000-8000-000000000001"
	idB = "bbbbbbbb-0000-4000-8000-000000000002"
	idC = "cccccccc-0000-4000-8000-000000000003"
	idD = "dddddddd-0000-4000-8000-000000000004"
)

// copyTree duplicates the fixture tree so tests can mutate it freely.
func copyTree(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir("testdata/claude", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("testdata/claude", p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	age(t, dst)
	return dst
}

func scan(t *testing.T, dir string) map[string]Session {
	t.Helper()
	list, err := Scan(Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]Session{}
	for _, s := range list {
		m[s.ID] = s
	}
	return m
}

func TestTitlePriority(t *testing.T) {
	s := scan(t, copyTree(t))
	cases := map[string]string{
		idA: "Last custom",                              // last custom-title beats ai-title
		idB: "Only AI title",                            // ai-title beats first prompt
		idC: "Untitled session prompt with second line", // first real prompt, injected one skipped
		idD: "File title wins",                          // custom-title.json beats jsonl record
	}
	for id, want := range cases {
		if got := s[id].Title; got != want {
			t.Errorf("%s title = %q, want %q", id[:8], got, want)
		}
	}
}

func TestMetadata(t *testing.T) {
	a := scan(t, copyTree(t))[idA]
	if a.Cwd != "/tmp/demo" {
		t.Errorf("cwd = %q (sidechain cwd must be ignored)", a.Cwd)
	}
	if a.FirstPrompt != "Real first prompt" {
		t.Errorf("first prompt = %q", a.FirstPrompt)
	}
	if a.Compactions != 1 {
		t.Errorf("compactions = %d", a.Compactions)
	}
	if a.CostUSD != 1.25 || a.PR != "https://example.com/pr/7" {
		t.Errorf("cost/pr = %v %q", a.CostUSD, a.PR)
	}
	if a.GitBranch != "main" || a.Version != "2.1.0" {
		t.Errorf("branch/version = %q %q", a.GitBranch, a.Version)
	}
	// real prompt, assistant text, second prompt; sidechain, meta, tool_result
	// and compact summary are not counted.
	if a.Messages != 3 {
		t.Errorf("messages = %d, want 3", a.Messages)
	}
	if a.LastActive.Format("15:04") != "10:05" && a.LastActive.UTC().Format("15:04") != "10:05" {
		t.Errorf("last active = %v", a.LastActive)
	}
}

func TestSessionDirData(t *testing.T) {
	d := scan(t, copyTree(t))[idD]
	if d.Subagents != 2 {
		t.Errorf("subagents = %d", d.Subagents)
	}
	if d.Bytes <= int64(len("backup\n")+len("result\n")) {
		t.Errorf("size %d does not include session dir and file-history", d.Bytes)
	}
}

func TestCacheInvalidation(t *testing.T) {
	dir := copyTree(t)
	cache := filepath.Join(t.TempDir(), "index.json")
	opt := Options{ClaudeDir: dir, CacheFile: cache}
	first, err := Scan(opt)
	if err != nil || len(first) != 4 {
		t.Fatalf("scan: %v %d", err, len(first))
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatal("cache not written")
	}
	p := filepath.Join(dir, "projects", "-tmp-demo", idB+".jsonl")
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintln(f, `{"type":"custom-title","customTitle":"Renamed","sessionId":"`+idB+`"}`)
	f.Close()
	second, _ := Scan(opt)
	for _, s := range second {
		if s.ID == idB && s.Title != "Renamed" {
			t.Errorf("stale cache: title %q", s.Title)
		}
	}
}

func TestLiveSessions(t *testing.T) {
	dir := copyTree(t)
	write := func(name string, pid int, id string) {
		b, _ := json.Marshal(map[string]any{"pid": pid, "sessionId": id})
		if err := os.WriteFile(filepath.Join(dir, "sessions", name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("alive.json", os.Getpid(), idA)
	write("dead.json", 2147483000, idB)
	s := scan(t, dir)
	if !s[idA].Live || s[idB].Live {
		t.Errorf("live flags: A=%v B=%v", s[idA].Live, s[idB].Live)
	}
	if _, err := PlanDelete(dir, s[idA], nil); err != nil {
		t.Fatal(err)
	}
	plan, _ := PlanDelete(dir, s[idA], nil)
	if err := Delete(dir, plan); err == nil {
		t.Error("deleting a live session must fail")
	}
	if _, err := os.Stat(s[idA].JSONLPath); err != nil {
		t.Error("live session file was removed")
	}
}

func TestPlanDelete(t *testing.T) {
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
	var got []string
	for _, tg := range plan.Targets {
		rel, _ := filepath.Rel(dir, tg.Path)
		got = append(got, filepath.ToSlash(rel))
	}
	want := []string{
		"projects/-tmp-demo/" + idD + ".jsonl",
		"projects/-tmp-demo/" + idD,
		"file-history/" + idD,
		"session-env/" + idD,
		"tasks/session-dddddddd",
		"teams/session-dddddddd",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("targets\n got %v\nwant %v", got, want)
	}

	// teams entry whose config names another lead session is left alone.
	planA, _ := PlanDelete(dir, all[idA], list)
	for _, tg := range planA.Targets {
		if strings.Contains(tg.Path, "teams") {
			t.Errorf("unconfirmed teams entry included: %s", tg.Path)
		}
	}

	// a prefix shared with another session makes tasks/teams ambiguous.
	clash := all[idD]
	clash.ID = "dddddddd-ffff-4000-8000-00000000ffff"
	planAmb, _ := PlanDelete(dir, all[idD], append(list, clash))
	for _, tg := range planAmb.Targets {
		if strings.Contains(tg.Path, "tasks") || strings.Contains(tg.Path, "teams") {
			t.Errorf("ambiguous prefix still included %s", tg.Path)
		}
	}
}

func TestDeleteRemovesOnlySessionData(t *testing.T) {
	dir := copyTree(t)
	all := scan(t, dir)
	var list []Session
	for _, s := range all {
		list = append(list, s)
	}
	plan, _ := PlanDelete(dir, all[idD], list)
	if err := Delete(dir, plan); err != nil {
		t.Fatal(err)
	}
	for _, tg := range plan.Targets {
		if _, err := os.Lstat(tg.Path); err == nil {
			t.Errorf("still exists: %s", tg.Path)
		}
	}
	for _, keep := range []string{
		"history.jsonl",
		"projects/-tmp-demo/" + idA + ".jsonl",
		"tasks/session-aaaaaaaa/1.json",
		"teams/session-aaaaaaaa/config.json",
	} {
		if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
			t.Errorf("collateral damage, missing %s", keep)
		}
	}
}

func TestCheckSafe(t *testing.T) {
	dir := t.TempDir()
	id := idD
	bad := []string{
		dir,
		filepath.Join(dir, ".."),
		filepath.Join(dir, "..", id),
		filepath.Join(dir, "projects"), // inside, but no session id
		filepath.Join(dir, "projects", id, "..", ".."), // escapes via ..
		"/etc/" + id,
	}
	for _, p := range bad {
		if err := CheckSafe(dir, p, id); err == nil {
			t.Errorf("CheckSafe accepted %s", p)
		}
	}
	good := []string{
		filepath.Join(dir, "projects", "p", id+".jsonl"),
		filepath.Join(dir, "file-history", id),
		filepath.Join(dir, "tasks", "session-dddddddd"),
	}
	for _, p := range good {
		if err := CheckSafe(dir, p, id); err != nil {
			t.Errorf("CheckSafe rejected %s: %v", p, err)
		}
	}
	if _, err := PlanDelete(dir, Session{ID: "../x"}, nil); err == nil {
		t.Error("PlanDelete accepted a malformed id")
	}
}

func TestSearchContent(t *testing.T) {
	s := scan(t, copyTree(t))
	var list []Session
	for _, x := range s {
		list = append(list, x)
	}
	hits := SearchContent(list, "NEEDLE-word")
	if len(hits) != 1 || !hits[s[idB].Key()] {
		t.Errorf("hits = %v", hits)
	}
	if h := SearchContent(list, "sidechain prompt"); len(h) != 0 {
		t.Errorf("sidechain text matched: %v", h)
	}
}

func planTotals(t *testing.T, dir string, list []Session) {
	t.Helper()
	for _, s := range list {
		p, err := PlanDelete(dir, s, list)
		if err != nil {
			t.Fatal(err)
		}
		if s.Bytes != p.Total() {
			t.Errorf("session %s: Bytes %d, delete plan %d", s.ID, s.Bytes, p.Total())
		}
	}
}

func TestBytesEqualDeletePlan(t *testing.T) {
	dir := copyTree(t)
	list, err := Scan(Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	planTotals(t, dir, list)
	var d Session
	for _, s := range list {
		if s.ID == idD {
			d = s
		}
	}
	if p, _ := PlanDelete(dir, d, list); len(p.Targets) != 6 {
		t.Fatalf("fixture must own session-env, tasks and teams: %d targets", len(p.Targets))
	}

	// a second session sharing the prefix makes tasks/teams ambiguous for both.
	writeSession(t, dir, "dddddddd-ffff-4000-8000-00000000ffff", userLine("clash"))
	list, _ = Scan(Options{ClaudeDir: dir})
	planTotals(t, dir, list)
	for _, s := range list {
		if s.ID == idD {
			if p, _ := PlanDelete(dir, s, list); len(p.Targets) != 4 {
				t.Errorf("ambiguous prefix: %d targets, want 4", len(p.Targets))
			}
		}
	}

	// removing the clash makes the entries owned again and Resize reflects it.
	var rest []Session
	for _, s := range list {
		if s.ID != "dddddddd-ffff-4000-8000-00000000ffff" {
			rest = append(rest, s)
		}
	}
	Resize(dir, rest, "dddddddd-ffff-4000-8000-00000000ffff")
	planTotals(t, dir, rest)
}
