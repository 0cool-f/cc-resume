package store

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GroupStat aggregates the sessions of one project or month.
type GroupStat struct {
	Key      string
	Sessions int
	Bytes    int64
	CostUSD  float64
}

func (g *GroupStat) add(s Session) {
	g.Sessions++
	g.Bytes += s.Bytes
	g.CostUSD += s.CostUSD
}

// GroupSort orders project groups.
type GroupSort int

// The orderings of SortGroups.
const (
	SortBySize GroupSort = iota
	SortByCost
	SortBySessions
)

// String names the ordering.
func (s GroupSort) String() string { return [...]string{"size", "cost", "sessions"}[s] }

// SortGroups orders groups descending by the chosen metric, then by key.
func SortGroups(g []GroupStat, by GroupSort) {
	sort.SliceStable(g, func(i, j int) bool {
		a, b := g[i], g[j]
		switch by {
		case SortByCost:
			if a.CostUSD != b.CostUSD {
				return a.CostUSD > b.CostUSD
			}
		case SortBySessions:
			if a.Sessions != b.Sessions {
				return a.Sessions > b.Sessions
			}
		default:
			if a.Bytes != b.Bytes {
				return a.Bytes > b.Bytes
			}
		}
		return a.Key < b.Key
	})
}

// StatsByProject groups sessions by ProjectKey, largest first.
func StatsByProject(sessions []Session) []GroupStat {
	idx := map[string]int{}
	var out []GroupStat
	for _, s := range sessions {
		k := ProjectKey(s)
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, GroupStat{Key: k})
		}
		out[i].add(s)
	}
	SortGroups(out, SortBySize)
	return out
}

// StatsByMonth groups sessions by the local month of their last activity.
// It returns the months calendar months ending with now's, newest first and
// including empty ones, and one group for everything older.
func StatsByMonth(sessions []Session, now time.Time, months int) (list []GroupStat, earlier GroupStat) {
	now = now.Local()
	idx := map[string]int{}
	for i := range months {
		k := time.Date(now.Year(), now.Month()-time.Month(i), 1, 0, 0, 0, 0, time.Local).Format("2006-01")
		idx[k] = len(list)
		list = append(list, GroupStat{Key: k})
	}
	earlier.Key = "earlier"
	for _, s := range sessions {
		k := s.LastActive.Local().Format("2006-01")
		if i, ok := idx[k]; ok {
			list[i].add(s)
		} else if k < list[len(list)-1].Key {
			earlier.add(s)
		}
	}
	return list, earlier
}

// CategoryStat is the disk usage of one kind of data under the claude directory.
type CategoryStat struct {
	Name     string
	Files    int
	Bytes    int64
	Included bool // already counted in the rows above, so excluded from the total
}

// ScanCategories sizes every kind of data under claudeDir; orphans are
// reported last as a subset of the other categories.
func ScanCategories(claudeDir string) []CategoryStat {
	var transcripts, subagents, results, other, memories CategoryStat
	projDirs, _ := projectDirs(claudeDir)
	for _, pd := range projDirs {
		entries, _ := os.ReadDir(pd)
		for _, e := range entries {
			p := filepath.Join(pd, e.Name())
			switch {
			case !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl"):
				if info, err := e.Info(); err == nil {
					transcripts.Files++
					transcripts.Bytes += info.Size()
				}
			case !e.IsDir():
				addFile(&other, e)
			case e.Name() == "memory":
				addTree(&memories, p)
			default:
				_ = filepath.WalkDir(p, func(fp string, d os.DirEntry, err error) error {
					if err != nil || d.IsDir() {
						return nil
					}
					dst := &other
					if rel, err := filepath.Rel(p, fp); err == nil {
						switch strings.SplitN(rel, string(filepath.Separator), 2)[0] {
						case "subagents":
							dst = &subagents
						case "tool-results":
							dst = &results
						}
					}
					addFile(dst, d)
					return nil
				})
			}
		}
	}
	var fh, env, tt CategoryStat
	addTree(&fh, filepath.Join(claudeDir, "file-history"))
	addTree(&env, filepath.Join(claudeDir, "session-env"))
	addTree(&tt, filepath.Join(claudeDir, "tasks"))
	addTree(&tt, filepath.Join(claudeDir, "teams"))
	orph := CategoryStat{Name: "orphans (included above)", Included: true}
	list, _ := ScanOrphans(claudeDir)
	for _, o := range list {
		orph.Files += o.Files
		orph.Bytes += o.Size
	}
	transcripts.Name, subagents.Name, results.Name = "transcripts", "subagent transcripts", "tool-results"
	fh.Name, env.Name, tt.Name = "file-history", "session-env", "tasks / teams"
	memories.Name, other.Name = "memories", "other session files"
	return []CategoryStat{transcripts, subagents, results, fh, env, tt, memories, other, orph}
}

func addFile(c *CategoryStat, e os.DirEntry) {
	if info, err := e.Info(); err == nil {
		c.Files++
		c.Bytes += info.Size()
	}
}

func addTree(c *CategoryStat, root string) {
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			addFile(c, d)
		}
		return nil
	})
}
