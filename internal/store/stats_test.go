package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func statSessions() []Session {
	at := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 10, 0, 0, 0, time.Local) }
	return []Session{
		{ID: "1", Cwd: "/p/a", Bytes: 100, CostUSD: 1.5, LastActive: at(2026, 7, 1)},
		{ID: "2", Cwd: "/p/a", Bytes: 50, CostUSD: 0.25, LastActive: at(2026, 6, 30)},
		{ID: "3", Cwd: "/p/b", Bytes: 500, CostUSD: 0, LastActive: at(2026, 6, 1)},
		{ID: "4", ProjectDir: "-p-c", Bytes: 10, CostUSD: 9, LastActive: at(2025, 8, 5)},
		{ID: "5", Cwd: "/p/b", Bytes: 1, CostUSD: 2, LastActive: at(2025, 7, 31)},
		{ID: "6", Cwd: "/p/a", Bytes: 2, CostUSD: 0.5, LastActive: at(2025, 1, 1)},
	}
}

func TestStatsByProject(t *testing.T) {
	got := StatsByProject(statSessions())
	want := []GroupStat{
		{Key: "/p/b", Sessions: 2, Bytes: 501, CostUSD: 2},
		{Key: "/p/a", Sessions: 3, Bytes: 152, CostUSD: 2.25},
		{Key: "-p-c", Sessions: 1, Bytes: 10, CostUSD: 9},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestSortGroups(t *testing.T) {
	g := StatsByProject(statSessions())
	for by, want := range map[GroupSort][]string{
		SortBySize:     {"/p/b", "/p/a", "-p-c"},
		SortByCost:     {"-p-c", "/p/a", "/p/b"},
		SortBySessions: {"/p/a", "/p/b", "-p-c"},
	} {
		SortGroups(g, by)
		for i, k := range want {
			if g[i].Key != k {
				t.Errorf("sort %s: row %d = %s, want %s", by, i, g[i].Key, k)
			}
		}
	}
}

func TestStatsByMonth(t *testing.T) {
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.Local)
	months, earlier := StatsByMonth(statSessions(), now, 12)
	if len(months) != 12 || months[0].Key != "2026-07" || months[11].Key != "2025-08" {
		t.Fatalf("window = %s .. %s (%d)", months[0].Key, months[len(months)-1].Key, len(months))
	}
	if months[0].Sessions != 1 || months[0].Bytes != 100 || months[0].CostUSD != 1.5 {
		t.Errorf("july: %+v", months[0])
	}
	if months[1].Sessions != 2 || months[1].Bytes != 550 || months[1].CostUSD != 0.25 {
		t.Errorf("june: %+v", months[1])
	}
	if months[5].Sessions != 0 {
		t.Errorf("empty month not zero: %+v", months[5])
	}
	if months[11].Sessions != 1 || months[11].CostUSD != 9 {
		t.Errorf("oldest window month: %+v", months[11])
	}
	if earlier.Sessions != 2 || earlier.Bytes != 3 || earlier.CostUSD != 2.5 {
		t.Errorf("earlier: %+v", earlier)
	}
}

func TestStatsByMonthYearWrap(t *testing.T) {
	now := time.Date(2026, 1, 31, 12, 0, 0, 0, time.Local)
	months, _ := StatsByMonth(nil, now, 3)
	if months[0].Key != "2026-01" || months[1].Key != "2025-12" || months[2].Key != "2025-11" {
		t.Errorf("keys: %v %v %v", months[0].Key, months[1].Key, months[2].Key)
	}
}

func TestScanCategories(t *testing.T) {
	dir := copyTree(t)
	cats := map[string]CategoryStat{}
	for _, c := range ScanCategories(dir) {
		cats[c.Name] = c
	}
	size := func(rel string) int64 {
		var n int64
		filepath.WalkDir(filepath.Join(dir, rel), func(_ string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				i, _ := d.Info()
				n += i.Size()
			}
			return nil
		})
		return n
	}
	projects := filepath.Join("projects", "-tmp-demo")
	var transcripts int64
	for _, id := range []string{idA, idB, idC, idD} {
		i, _ := os.Stat(filepath.Join(dir, projects, id+".jsonl"))
		transcripts += i.Size()
	}
	check := func(name string, files int, bytes int64) {
		t.Helper()
		if c := cats[name]; c.Files != files || c.Bytes != bytes {
			t.Errorf("%s: got %d files %d bytes, want %d files %d bytes", name, c.Files, c.Bytes, files, bytes)
		}
	}
	check("transcripts", 4, transcripts)
	check("subagent transcripts", 2, size(filepath.Join(projects, idD, "subagents")))
	check("tool-results", 2, size(filepath.Join(projects, idD, "tool-results"))+size(filepath.Join("projects", "-tmp-demo", "ffffffff-0000-4000-8000-0000000000ff", "tool-results")))
	check("file-history", 2, size("file-history"))
	check("session-env", 2, size("session-env"))
	check("tasks / teams", 6, size("tasks")+size("teams"))
	check("memories", 8, size(filepath.Join(projects, "memory"))+size(filepath.Join("projects", "-nonexistent-table", "memory")))
	if c := cats["other session files"]; c.Files != 1 {
		t.Errorf("other session files: %+v", c)
	}
	orph := cats["orphans (included above)"]
	if !orph.Included || orph.Files == 0 || orph.Bytes == 0 {
		t.Errorf("orphans: %+v", orph)
	}
}
