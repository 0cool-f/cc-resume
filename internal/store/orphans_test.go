package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const idF = "ffffffff-0000-4000-8000-0000000000ff"

func rels(t *testing.T, dir string, list []Orphan) []string {
	t.Helper()
	var out []string
	for _, o := range list {
		r, _ := filepath.Rel(dir, o.Path)
		out = append(out, filepath.ToSlash(r))
	}
	return out
}

func TestScanOrphans(t *testing.T) {
	dir := copyTree(t)
	list, err := ScanOrphans(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"tasks/session-ffffffff",
		"teams/session-ffffffff",
		"file-history/" + idF,
		"session-env/" + idF,
		"projects/-tmp-demo/" + idF,
	}
	got := rels(t, dir, list)
	if len(got) != len(want) {
		t.Fatalf("orphans = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] || list[i].Kind != OrphanKind(i) {
			t.Errorf("orphan %d = %s (%v), want %s", i, got[i], list[i].Kind, want[i])
		}
	}
	if list[1].LeadSessionID != idF {
		t.Errorf("lead session id = %q", list[1].LeadSessionID)
	}
	if list[2].Files != 1 || list[2].Size != int64(len("edit history\n")) || list[2].ModTime.IsZero() {
		t.Errorf("file-history stats: %+v", list[2])
	}
	if list[4].ProjectDir != "-tmp-demo" {
		t.Errorf("project dir = %q", list[4].ProjectDir)
	}
}

func TestScanOrphansExcludesLiveAndOwned(t *testing.T) {
	dir := copyTree(t)
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": idF})
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	os.WriteFile(filepath.Join(dir, "sessions", "live.json"), b, 0o644)
	list, _ := ScanOrphans(dir)
	if len(list) != 0 {
		t.Errorf("live session's data listed: %v", rels(t, dir, list))
	}
	os.Remove(filepath.Join(dir, "sessions", "live.json"))
	// a transcript with the same 8-character prefix owns tasks and teams only.
	os.WriteFile(filepath.Join(dir, "projects/-tmp-demo/ffffffff-1111-4000-8000-000000000000.jsonl"), []byte("{}\n"), 0o644)
	list, _ = ScanOrphans(dir)
	if got := rels(t, dir, list); len(got) != 3 {
		t.Errorf("after adding a prefix-sharing session: %v", got)
	}
	// entries with unexpected names are never listed.
	os.MkdirAll(filepath.Join(dir, "file-history", "notes"), 0o755)
	os.MkdirAll(filepath.Join(dir, "tasks", "session-xyz"), 0o755)
	os.MkdirAll(filepath.Join(dir, "projects/-tmp-demo/memory-old"), 0o755)
	list, _ = ScanOrphans(dir)
	if got := rels(t, dir, list); len(got) != 3 {
		t.Errorf("odd names listed: %v", got)
	}
}

func TestDeleteOrphans(t *testing.T) {
	dir := copyTree(t)
	list, _ := ScanOrphans(dir)
	removed, freed, err := DeleteOrphans(dir, list)
	if err != nil || len(removed) != 5 || freed <= 0 {
		t.Fatalf("removed=%v freed=%d err=%v", removed, freed, err)
	}
	for _, p := range removed {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists", p)
		}
	}
	for _, keep := range []string{
		"tasks/session-aaaaaaaa/1.json",
		"teams/session-dddddddd/config.json",
		"file-history/" + idD + "/f1",
		"projects/-tmp-demo/" + idD + "/tool-results/r.txt",
		"projects/-tmp-demo/memory/MEMORY.md",
	} {
		if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
			t.Errorf("collateral damage, missing %s", keep)
		}
	}
}

func TestDeleteOrphansRechecks(t *testing.T) {
	dir := copyTree(t)
	list, _ := ScanOrphans(dir)
	// a session appearing after the scan protects its entries.
	os.WriteFile(filepath.Join(dir, "projects/-tmp-demo/"+idF+".jsonl"), []byte("{}\n"), 0o644)
	removed, _, err := DeleteOrphans(dir, list)
	if len(removed) != 0 || err == nil {
		t.Errorf("removed=%v err=%v", removed, err)
	}
	// a live session protects its entries.
	os.Remove(filepath.Join(dir, "projects/-tmp-demo/"+idF+".jsonl"))
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": idF})
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	os.WriteFile(filepath.Join(dir, "sessions", "live.json"), b, 0o644)
	if removed, _, _ := DeleteOrphans(dir, list); len(removed) != 0 {
		t.Errorf("live data removed: %v", removed)
	}
}

func TestCheckOrphanSafe(t *testing.T) {
	dir := t.TempDir()
	bad := []Orphan{
		{Kind: OrphanTasks, Path: dir},
		{Kind: OrphanTasks, Path: filepath.Join(dir, "tasks")},
		{Kind: OrphanTasks, Path: filepath.Join(dir, "tasks", "session-zzzzzzzz")},
		{Kind: OrphanTasks, Path: filepath.Join(dir, "teams", "session-ffffffff")},
		{Kind: OrphanTasks, Path: filepath.Join(dir, "tasks", "..", "..", "session-ffffffff")},
		{Kind: OrphanFileHistory, Path: filepath.Join(dir, "file-history", "nope")},
		{Kind: OrphanFileHistory, Path: filepath.Join(dir, "file-history", idF, "v1")},
		{Kind: OrphanProjectDir, Path: filepath.Join(dir, "projects", idF)},
		{Kind: OrphanProjectDir, Path: filepath.Join(dir, "projects", "..", idF)},
		{Kind: OrphanSessionEnv, Path: "/etc/" + idF},
	}
	for _, o := range bad {
		if err := CheckOrphanSafe(dir, o); err == nil {
			t.Errorf("accepted %v %s", o.Kind, o.Path)
		}
	}
	good := []Orphan{
		{Kind: OrphanTasks, Path: filepath.Join(dir, "tasks", "session-ffffffff")},
		{Kind: OrphanTeams, Path: filepath.Join(dir, "teams", "session-0123abcd")},
		{Kind: OrphanFileHistory, Path: filepath.Join(dir, "file-history", idF)},
		{Kind: OrphanSessionEnv, Path: filepath.Join(dir, "session-env", idF)},
		{Kind: OrphanProjectDir, Path: filepath.Join(dir, "projects", "-p", idF)},
	}
	for _, o := range good {
		if err := CheckOrphanSafe(dir, o); err != nil {
			t.Errorf("rejected %v %s: %v", o.Kind, o.Path, err)
		}
	}
}
