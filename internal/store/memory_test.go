package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func scanMems(t *testing.T, dir string) map[string]Memory {
	t.Helper()
	list, err := Scan(Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	mems, err := ScanMemories(dir, list)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Memory{}
	for _, m := range mems {
		out[m.ProjectDir+"/"+m.File] = m
	}
	return out
}

func TestParseFrontmatter(t *testing.T) {
	cases := []struct {
		name, src, want, desc, typ, body string
	}{
		{"flat", "---\nname: a\ndescription: d\ntype: user\n---\nbody", "a", "d", "user", "body"},
		{"nested", "---\nname: a\nmetadata:\n  node_type: memory\n  type: feedback\n---\n\nbody\n", "a", "", "feedback", "body\n"},
		{"quoted", "---\nname: \"a b\"\ndescription: 'it''s'\n---\nx", "a b", "it''s", "", "x"},
		{"folded", "---\nname: a\ndescription: >\n  one\n  two\n---\nx", "a", "one two", "", "x"},
		{"crlf", "---\r\nname: a\r\ntype: project\r\n---\r\nbody", "a", "", "project", "body"},
		{"none", "just text", "", "", "", "just text"},
		{"unterminated", "---\nname: a\nno end", "", "", "", "---\nname: a\nno end"},
	}
	for _, c := range cases {
		fm, body := parseFrontmatter(c.src)
		typ := fm["type"]
		if typ == "" {
			typ = fm["metadata.type"]
		}
		if fm["name"] != c.want || fm["description"] != c.desc || typ != c.typ || body != c.body {
			t.Errorf("%s: got name=%q desc=%q type=%q body=%q", c.name, fm["name"], fm["description"], typ, body)
		}
	}
}

func TestLineRefs(t *testing.T) {
	cases := map[string][]string{
		"- [T](a.md) — hook":                  {"a.md"},
		"| a.md | x | y |":                    {"a.md"},
		"| `a.md` | x |":                      {"a.md"},
		"| File | Name |":                     nil,
		"|------|------|":                     nil,
		"- [A](a.md) and [B](b.md)":           {"a.md", "b.md"},
		"- [A](a.md) again [A](a.md)":         {"a.md"},
		"- [web](https://x.io/a.md)":          nil,
		"- [sub](dir/a.md)":                   nil,
		"- [anchor](a.md#top)":                {"a.md"},
		"- [self](MEMORY.md)":                 nil,
		"plain text mentioning a.md in prose": nil,
	}
	for in, want := range cases {
		got := lineRefs(in)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("lineRefs(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestScanMemories(t *testing.T) {
	m := scanMems(t, copyTree(t))
	demo := "-tmp-demo/"
	if len(m) != 5+5 { // demo: index + 3 files + 1 broken; table: index + 3 files + 1 broken
		t.Errorf("got %d entries", len(m))
		for k := range m {
			t.Log(k)
		}
	}
	role := m[demo+"user_role.md"]
	if role.Name != "user-role" || role.Type != "user" || !role.Indexed || role.Project != "/tmp/other" {
		t.Errorf("user_role: %+v", role)
	}
	if ft := m[demo+"feedback_testing.md"]; ft.Type != "feedback" || ft.Description != "Integration tests must hit a real database" {
		t.Errorf("feedback_testing: %+v", ft)
	}
	un := m[demo+"unindexed_note.md"]
	if un.Indexed || un.Type != "reference" || un.Description != "A note that the index does not mention" {
		t.Errorf("unindexed_note: %+v", un)
	}
	gone := m[demo+"gone.md"]
	if !gone.Broken || gone.Path != "" || gone.IndexLine != 5 {
		t.Errorf("gone: %+v", gone)
	}
	if !m[demo+IndexFile].IsIndex {
		t.Error("index entry missing")
	}

	// links: user_role -> feedback_testing resolves by file stem; feedback_testing
	// -> user-role resolves by name and -> missing-note does not resolve.
	if l := role.Links; len(l) != 1 || !l[0].OK || l[0].Target != "feedback_testing.md" {
		t.Errorf("user_role links: %+v", l)
	}
	ft := m[demo+"feedback_testing.md"]
	if len(ft.Links) != 2 || !ft.Links[0].OK || ft.Links[0].Target != "user_role.md" || ft.Links[1].OK {
		t.Errorf("feedback_testing links: %+v", ft.Links)
	}
	if strings.Join(role.Backlinks, ",") != "feedback_testing.md" {
		t.Errorf("user_role backlinks: %v", role.Backlinks)
	}

	tbl := "-nonexistent-table/"
	if a := m[tbl+"alpha.md"]; !a.Indexed || a.Type != "project" || a.Project != "/nonexistent/table" || len(a.Backlinks) != 1 {
		t.Errorf("alpha: %+v", a)
	}
	if !m[tbl+"ghost.md"].Broken || m[tbl+"loose.md"].Indexed {
		t.Error("table project: broken or unindexed row misclassified")
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMemoryDeleteBulletIndex(t *testing.T) {
	dir := copyTree(t)
	m := scanMems(t, dir)
	idx := filepath.Join(dir, "projects/-tmp-demo/memory", IndexFile)
	before := readFile(t, idx)

	plan, err := PlanMemoryDelete(dir, []Memory{m["-tmp-demo/user_role.md"], m["-tmp-demo/gone.md"]})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Projects) != 1 || len(plan.Projects[0].Files) != 1 || plan.Count() != 2 {
		t.Fatalf("plan: %+v", plan)
	}
	pp := plan.Projects[0]
	if len(pp.Removed) != 2 || pp.Removed[0].Line != 3 || pp.Removed[1].Line != 5 {
		t.Errorf("removed lines: %+v", pp.Removed)
	}
	if len(pp.Kept) != 1 || pp.Kept[0].Line != 6 {
		t.Errorf("ambiguous line must be kept: %+v", pp.Kept)
	}
	if readFile(t, idx) != before {
		t.Fatal("planning modified the index")
	}
	if _, err := ApplyMemoryPlan(dir, plan); err != nil {
		t.Fatal(err)
	}
	want := "# Memory Index\n\n" +
		"- [Testing feedback](feedback_testing.md) — integration tests must hit a real DB\n" +
		"- [Two files](user_role.md) and [again](feedback_testing.md) — ambiguous line naming two memories\n"
	if got := readFile(t, idx); got != want {
		t.Errorf("index after delete:\n%q\nwant\n%q", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "projects/-tmp-demo/memory/user_role.md")); !os.IsNotExist(err) {
		t.Error("memory file not removed")
	}
	if _, err := os.Stat(filepath.Join(dir, "projects/-tmp-demo/memory/unindexed_note.md")); err != nil {
		t.Error("collateral damage to another memory")
	}
}

func TestMemoryDeleteTableIndex(t *testing.T) {
	dir := copyTree(t)
	m := scanMems(t, dir)
	idx := filepath.Join(dir, "projects/-nonexistent-table/memory", IndexFile)
	if err := os.Chmod(idx, 0o640); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanMemoryDelete(dir, []Memory{m["-nonexistent-table/beta.md"], m["-nonexistent-table/ghost.md"], m["-nonexistent-table/loose.md"]})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Projects[0].Files) != 2 || len(plan.Projects[0].Removed) != 2 {
		t.Fatalf("plan: %+v", plan.Projects[0])
	}
	if _, err := ApplyMemoryPlan(dir, plan); err != nil {
		t.Fatal(err)
	}
	want := "# Memory Index\n\n| File | Name | Description |\n|------|------|-------------|\n| alpha.md | alpha | First table memory |\n\nTrailing note without a trailing newline"
	if got := readFile(t, idx); got != want {
		t.Errorf("index after delete:\n%q\nwant\n%q", got, want)
	}
	if st, _ := os.Stat(idx); st.Mode().Perm() != 0o640 {
		t.Errorf("index permissions changed to %v", st.Mode().Perm())
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(idx), ".MEMORY.md-*"))
	if len(left) != 0 {
		t.Errorf("temp files left behind: %v", left)
	}
	// the unindexed file has no index line to remove but is still deleted.
	if _, err := os.Stat(filepath.Join(filepath.Dir(idx), "loose.md")); !os.IsNotExist(err) {
		t.Error("unindexed file not removed")
	}
}

func TestMemoryDeleteRefusals(t *testing.T) {
	dir := copyTree(t)
	m := scanMems(t, dir)
	if _, err := PlanMemoryDelete(dir, []Memory{m["-tmp-demo/"+IndexFile]}); err == nil {
		t.Error("index deletion accepted")
	}
	bad := []string{
		filepath.Join(dir, "projects/-tmp-demo/memory", IndexFile),
		filepath.Join(dir, "projects/-tmp-demo/memory/../user_role.md"),
		filepath.Join(dir, "projects/-tmp-demo/memory/sub/x.md"),
		filepath.Join(dir, "projects/-tmp-demo/memory/user_role.txt"),
		filepath.Join(dir, "projects/-tmp-demo/aaaaaaaa-0000-4000-8000-000000000001.jsonl"),
		filepath.Join(dir, "history.jsonl"),
		filepath.Join(dir, "projects/memory/x.md"),
		"/etc/passwd",
	}
	for _, p := range bad {
		if err := CheckMemoryPath(dir, p); err == nil {
			t.Errorf("CheckMemoryPath accepted %s", p)
		}
	}
	if err := CheckMemoryPath(dir, filepath.Join(dir, "projects/-tmp-demo/memory/user_role.md")); err != nil {
		t.Error(err)
	}
	if _, err := PlanMemoryDelete(dir, []Memory{{Path: "/etc/passwd", ProjectDir: "x", File: "passwd"}}); err == nil {
		t.Error("plan accepted a path outside the memory directories")
	}
	if _, err := PlanMemoryDelete(dir, []Memory{{Broken: true, ProjectDir: "-tmp-demo", File: "../x.md"}}); err == nil {
		t.Error("plan accepted a traversing broken row")
	}
}

func TestDecodeProjectDir(t *testing.T) {
	if got := DecodeProjectDir("-nonexistent-a-b"); got != "/nonexistent/a/b" {
		t.Errorf("got %s", got)
	}
	if runtime.GOOS == "windows" {
		return // a '-'-prefixed name encodes a Unix path, which has no directory here
	}
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "my-proj"), 0o755)
	enc := strings.ReplaceAll(d, "/", "-") + "-my-proj"
	if got := DecodeProjectDir(enc); got != filepath.Join(d, "my-proj") {
		t.Errorf("got %s", got)
	}
}
