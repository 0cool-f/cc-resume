package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	posixpath "path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"cc-resume/internal/safeio"
	"cc-resume/internal/textsafe"
)

// IndexFile is the name of the per-project memory index.
const IndexFile = "MEMORY.md"

// MemLink is one [[slug]] reference found in a memory body.
type MemLink struct {
	Slug   string
	Target string // file name inside the same memory directory when resolved
	OK     bool
}

// Memory is one entry of the memories view: a memory file, a project's
// MEMORY.md, or a pseudo-entry for an index row whose file does not exist.
type Memory struct {
	Path        string // empty for a broken index row
	ProjectDir  string // directory under projects/
	Project     string // working directory of the project, best effort
	File        string // base name inside the memory directory
	Name        string
	Description string
	Type        string
	Body        string
	ModTime     time.Time
	Size        int64
	IsIndex     bool
	Indexed     bool // referenced by an unambiguous or ambiguous index line
	Broken      bool // index row pointing at a missing file
	IndexLine   int  // 1-based line of the first referencing index row, 0 if none
	Links       []MemLink
	Backlinks   []string // files of other memories linking here
}

// Key identifies the entry across rescans.
func (m Memory) Key() string {
	if m.Broken {
		return fmt.Sprintf("%s|broken|%s", m.ProjectDir, m.File)
	}
	return m.Path
}

// IndexLine is one line of a MEMORY.md file.
type IndexLine struct {
	Line int // 1-based
	Text string
}

var (
	linkTarget = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	wikiLink   = regexp.MustCompile(`\[\[([^\[\]\n]+)\]\]`)
)

// lineRefs returns the distinct memory files an index line points at: markdown
// link targets and, for table rows, a bare file name in the first cell.
func lineRefs(line string) []string {
	var refs []string
	add := func(f string) {
		if f != "" && f != IndexFile && !contains(refs, f) {
			refs = append(refs, f)
		}
	}
	for _, m := range linkTarget.FindAllStringSubmatch(line, -1) {
		t := strings.Trim(m[1], "<>")
		if i := strings.IndexByte(t, '#'); i >= 0 {
			t = t[:i]
		}
		t = strings.TrimPrefix(t, "./")
		if strings.Contains(t, "/") || strings.Contains(t, ":") || !strings.HasSuffix(t, ".md") {
			continue
		}
		add(t)
	}
	if t := strings.TrimSpace(line); strings.HasPrefix(t, "|") {
		cells := strings.Split(t, "|")
		if len(cells) > 2 {
			c := strings.Trim(strings.TrimSpace(cells[1]), "`")
			if strings.HasSuffix(c, ".md") && !strings.ContainsAny(c, " /[]()") {
				add(c)
			}
		}
	}
	return refs
}

func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}

func splitLines(s string) []string {
	parts := strings.SplitAfter(s, "\n")
	if n := len(parts); n > 0 && parts[n-1] == "" {
		parts = parts[:n-1]
	}
	return parts
}

func trimEOL(s string) string { return strings.TrimRight(s, "\r\n") }

// parseFrontmatter reads the simple YAML header of a memory file. Keys nested
// one level are flattened as "parent.key"; the returned body follows the
// closing delimiter.
func parseFrontmatter(src string) (map[string]string, string) {
	fm := map[string]string{}
	src = strings.TrimPrefix(src, "\ufeff")
	lines := strings.Split(src, "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], "\r ") != "---" {
		return fm, src
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if t := strings.TrimRight(lines[i], "\r "); t == "---" || t == "..." {
			end = i
			break
		}
	}
	if end < 0 {
		return fm, src
	}
	cur, block := "", false
	for _, raw := range lines[1:end] {
		line := strings.TrimRight(raw, "\r")
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			k, v, ok := strings.Cut(t, ":")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			block = v == ">" || v == "|" || v == ">-" || v == "|-"
			if block {
				v = ""
			}
			fm[k] = unquote(v)
			cur = k
			continue
		}
		if cur == "" {
			continue
		}
		if k, v, ok := strings.Cut(t, ":"); ok && fm[cur] == "" && !block && k != "" && !strings.Contains(k, " ") {
			fm[cur+"."+strings.TrimSpace(k)] = unquote(strings.TrimSpace(v))
			continue
		}
		if fm[cur] == "" {
			fm[cur] = unquote(t)
		} else {
			fm[cur] += " " + t
		}
	}
	body := strings.Join(lines[end+1:], "\n")
	return fm, strings.TrimLeft(body, "\r\n")
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		v = v[1 : len(v)-1]
		if v != "" && strings.Contains(v, `\"`) {
			v = strings.ReplaceAll(v, `\"`, `"`)
		}
	}
	return v
}

// DecodeProjectDir turns an encoded projects/ directory name back into a path
// by preferring directories that exist; names containing dashes are ambiguous,
// so unmatched parts fall back to one path component each. A name starting
// with '-' encodes a Unix path, so the result uses '/' on every OS (it is
// shown, and on Windows it names the session of another machine).
func DecodeProjectDir(name string) string {
	parts := strings.Split(strings.TrimPrefix(name, "-"), "-")
	cur := "/"
	for i := 0; i < len(parts); {
		next := i + 1
		for j := len(parts); j > i+1; j-- {
			if st, err := os.Stat(posixpath.Join(cur, strings.Join(parts[i:j], "-"))); err == nil && st.IsDir() {
				next = j
				break
			}
		}
		cur = posixpath.Join(cur, strings.Join(parts[i:next], "-"))
		i = next
	}
	return cur
}

// ScanMemories lists the memory files of every project under claudeDir,
// each project's MEMORY.md, and one pseudo-entry per index row whose file is
// missing. Sessions supply the real working directory of a project.
func ScanMemories(claudeDir string, sessions []Session) ([]Memory, error) {
	cwds := map[string]string{}
	newest := map[string]time.Time{}
	for _, s := range sessions {
		if s.Cwd != "" && !s.LastActive.Before(newest[s.ProjectDir]) {
			cwds[s.ProjectDir], newest[s.ProjectDir] = s.Cwd, s.LastActive
		}
	}
	projects, err := projectDirs(claudeDir)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, p := range projects {
		dirs = append(dirs, filepath.Join(p, "memory"))
	}
	sort.Strings(dirs)
	var out []Memory
	for _, dir := range dirs {
		if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
			continue
		}
		out = append(out, scanMemoryDir(dir, cwds)...)
	}
	return out, nil
}

func scanMemoryDir(dir string, cwds map[string]string) []Memory {
	projDir := filepath.Base(filepath.Dir(dir))
	project := cwds[projDir]
	if project == "" {
		project = DecodeProjectDir(projDir)
	}
	project = textsafe.Line(project)
	entries, _ := os.ReadDir(dir)
	var idxLines []string
	var idxMem *Memory
	var mems []Memory
	exists := map[string]bool{}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		exists[e.Name()] = true
		path := filepath.Join(dir, e.Name())
		b, err := readRegular(path, maxMemoryFile)
		if err != nil {
			continue
		}
		st, err := os.Stat(path)
		if err != nil {
			continue
		}
		m := Memory{Path: path, ProjectDir: projDir, Project: project, File: e.Name(), ModTime: st.ModTime(), Size: st.Size()}
		if e.Name() == IndexFile {
			m.IsIndex, m.Name, m.Type, m.Body = true, IndexFile, "index", cleanText(string(b))
			idxLines = splitLines(string(b))
			idxMem = &m
			continue
		}
		fm, body := parseFrontmatter(string(b))
		m.Name, m.Description, m.Body = cleanLine(fm["name"]), cleanLine(fm["description"]), cleanText(body)
		m.Type = cleanLine(fm["type"])
		if m.Type == "" {
			m.Type = cleanLine(fm["metadata.type"])
		}
		mems = append(mems, m)
	}

	first := map[string]int{}
	var order []string
	rows := 0
	for i, l := range idxLines {
		for _, f := range lineRefs(trimEOL(l)) {
			if _, ok := first[f]; !ok {
				first[f] = i + 1
				order = append(order, f)
			}
			rows++
		}
	}
	for i := range mems {
		mems[i].IndexLine = first[mems[i].File]
		mems[i].Indexed = mems[i].IndexLine > 0
	}
	resolveLinks(mems, exists)

	var out []Memory
	if idxMem != nil {
		idxMem.Indexed = true
		idxMem.Description = fmt.Sprintf("%d index rows", rows)
		out = append(out, *idxMem)
	}
	out = append(out, mems...)
	for _, f := range order {
		if !exists[f] {
			out = append(out, Memory{ProjectDir: projDir, Project: project, File: f, Name: f, Type: "broken",
				Description: "index row points to a missing file", Broken: true, IndexLine: first[f]})
		}
	}
	return out
}

// resolveLinks fills Links and Backlinks of the memories of one directory.
func resolveLinks(mems []Memory, exists map[string]bool) {
	byName := map[string]string{}
	for _, m := range mems {
		if m.Name != "" {
			byName[m.Name] = m.File
		}
	}
	back := map[string][]string{}
	for i := range mems {
		for _, sm := range wikiLink.FindAllStringSubmatch(mems[i].Body, -1) {
			slug := strings.TrimSpace(sm[1])
			if j := strings.IndexAny(slug, "|#"); j >= 0 {
				slug = strings.TrimSpace(slug[:j])
			}
			l := MemLink{Slug: slug}
			switch {
			case exists[slug+".md"]:
				l.Target, l.OK = slug+".md", true
			case exists[slug]:
				l.Target, l.OK = slug, true
			case byName[slug] != "":
				l.Target, l.OK = byName[slug], true
			}
			mems[i].Links = append(mems[i].Links, l)
			if l.OK && l.Target != mems[i].File && !contains(back[l.Target], mems[i].File) {
				back[l.Target] = append(back[l.Target], mems[i].File)
			}
		}
	}
	for i := range mems {
		mems[i].Backlinks = back[mems[i].File]
	}
}

// MemoryProjectPlan is what deleting memories removes from one project.
type MemoryProjectPlan struct {
	ProjectDir string
	Project    string
	Dir        string
	Files      []Target    // existing memory files to remove
	Names      []string    // every file name whose index rows go away
	IndexPath  string      // MEMORY.md, empty when the project has none
	Removed    []IndexLine // index lines that will be removed
	Kept       []IndexLine // lines naming a removed file next to other files; left untouched
}

// MemoryPlan is the full effect of a memory deletion.
type MemoryPlan struct{ Projects []MemoryProjectPlan }

// Total returns the combined size of the memory files to remove.
func (p MemoryPlan) Total() int64 {
	var n int64
	for _, pp := range p.Projects {
		for _, t := range pp.Files {
			n += t.Size
		}
	}
	return n
}

// Count returns the number of entries (files or broken rows) in the plan.
func (p MemoryPlan) Count() int {
	n := 0
	for _, pp := range p.Projects {
		n += len(pp.Names)
	}
	return n
}

// CheckMemoryPath verifies that path is a regular <name>.md file directly
// inside claudeDir/projects/<project>/memory and not the index itself.
func CheckMemoryPath(claudeDir, path string) error {
	return checkMemoryPath(claudeDir, path, foldCase)
}

func checkMemoryPath(claudeDir, path string, fold bool) error {
	// Containment is decided against the Claude directory, whose own top-level
	// symlinks are the only ones accepted; a directory under projects/ that
	// happens to be called tasks or teams is not one of them.
	rel, ok := strictlyInside(claudeDir, path, fold)
	if !ok {
		return fmt.Errorf("path %s is outside %s", path, filepath.Join(claudeDir, "projects"))
	}
	p, _ := filepath.Abs(path)
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 4 || !sameName(parts[0], "projects", fold) || parts[1] == "" || parts[1] == ".." || !sameName(parts[2], "memory", fold) ||
		!strings.HasSuffix(parts[3], ".md") || sameName(parts[3], IndexFile, fold) || parts[3] == ".md" {
		return fmt.Errorf("path %s is not a memory file", path)
	}
	if st, err := os.Lstat(filepath.Dir(p)); err != nil || !st.IsDir() {
		return fmt.Errorf("memory directory of %s is not a plain directory", path)
	}
	if st, err := os.Lstat(p); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("path %s is not a regular file", path)
	}
	return nil
}

// removeRefs drops the lines whose only reference is one of names, keeping all
// other bytes untouched.
func removeRefs(content []byte, names map[string]bool) (out []byte, removed, kept []IndexLine) {
	for i, l := range splitLines(string(content)) {
		refs := lineRefs(trimEOL(l))
		hit := false
		for _, r := range refs {
			hit = hit || names[r]
		}
		switch {
		case hit && len(refs) == 1:
			removed = append(removed, IndexLine{Line: i + 1, Text: trimEOL(l)})
		case hit:
			kept = append(kept, IndexLine{Line: i + 1, Text: trimEOL(l)})
			out = append(out, l...)
		default:
			out = append(out, l...)
		}
	}
	return out, removed, kept
}

// PlanMemoryDelete computes the files and index lines removed with picked.
// The index entry itself cannot be deleted.
func PlanMemoryDelete(claudeDir string, picked []Memory) (MemoryPlan, error) {
	var plan MemoryPlan
	at := map[string]int{}
	for _, m := range picked {
		if m.IsIndex {
			return MemoryPlan{}, fmt.Errorf("%s cannot be deleted", IndexFile)
		}
		i, ok := at[m.ProjectDir]
		if !ok {
			dir := filepath.Join(claudeDir, "projects", m.ProjectDir, "memory")
			pp := MemoryProjectPlan{ProjectDir: m.ProjectDir, Project: m.Project, Dir: dir}
			if _, err := os.Lstat(filepath.Join(dir, IndexFile)); err == nil {
				pp.IndexPath = filepath.Join(dir, IndexFile)
			}
			plan.Projects = append(plan.Projects, pp)
			i = len(plan.Projects) - 1
			at[m.ProjectDir] = i
		}
		pp := &plan.Projects[i]
		if contains(pp.Names, m.File) {
			continue
		}
		pp.Names = append(pp.Names, m.File)
		if m.Broken {
			if m.File == "" || strings.ContainsAny(m.File, `/\`) {
				return MemoryPlan{}, fmt.Errorf("unsafe index entry %q", m.File)
			}
			continue
		}
		if err := CheckMemoryPath(claudeDir, m.Path); err != nil {
			return MemoryPlan{}, err
		}
		t := Target{Path: m.Path, Size: pathSize(m.Path)}
		t.ID, t.HasID = fileIdentity(m.Path)
		pp.Files = append(pp.Files, t)
	}
	for i := range plan.Projects {
		pp := &plan.Projects[i]
		if pp.IndexPath == "" {
			continue
		}
		b, err := readRegular(pp.IndexPath, maxMemoryFile)
		if err != nil {
			return MemoryPlan{}, err
		}
		_, pp.Removed, pp.Kept = removeRefs(b, nameSet(pp.Names))
	}
	return plan, nil
}

func nameSet(names []string) map[string]bool {
	s := map[string]bool{}
	for _, n := range names {
		s[n] = true
	}
	return s
}

// MemoryResult is the outcome of ApplyMemoryPlanResult, in entries (the unit
// of MemoryPlan.Count).
type MemoryResult struct {
	Removed int // entries this call removed
	Gone    int // entries that were already gone when this call reached them
	Failed  int // entries that could not be removed or were not processed
	// Freed is the size of the memory files this call itself removed.
	Freed int64
	Errs  []string
}

// ApplyMemoryPlan rewrites each affected MEMORY.md atomically from its current
// content and then removes the planned memory files; it returns the bytes
// freed by the removed files.
func ApplyMemoryPlan(claudeDir string, plan MemoryPlan) (int64, error) {
	r := ApplyMemoryPlanResult(context.Background(), claudeDir, plan)
	if len(r.Errs) > 0 {
		return r.Freed, fmt.Errorf("%s", strings.Join(r.Errs, "; "))
	}
	return r.Freed, nil
}

// ApplyMemoryPlanResult is ApplyMemoryPlan with a count per outcome: a memory
// file or an index row that is already gone is not a failure, it is counted
// in Gone and frees nothing. ctx is checked before each project and each
// file; once it is done the rest is left untouched and Errs says so.
func ApplyMemoryPlanResult(ctx context.Context, claudeDir string, plan MemoryPlan) MemoryResult {
	var r MemoryResult
	if _, err := LiveCheck(claudeDir); err != nil {
		for _, pp := range plan.Projects {
			r.Failed += len(pp.Names)
		}
		r.Errs = append(r.Errs, ShortErr(err))
		return r
	}
	stopped := false
	for _, pp := range plan.Projects {
		if stopped = stopped || ctx.Err() != nil; stopped {
			r.Failed += len(pp.Names)
			continue
		}
		// A running claude may be writing this memory right now; the files it
		// touched within RecentWindow are left alone, the index included, and
		// it is checked before anything is written so index and files agree.
		if memoryProjectRecent(pp) {
			r.Errs = append(r.Errs, fmt.Sprintf("memory of %s: %v", pp.Project, ErrRecent))
			r.Failed += len(pp.Names)
			continue
		}
		var rows indexRows
		if pp.IndexPath != "" {
			var err error
			if rows, err = rewriteIndex(pp); err != nil {
				r.Errs = append(r.Errs, ShortErr(err))
				r.Failed += len(pp.Names)
				continue
			}
		}
		for _, name := range pp.Names {
			t, ok := targetNamed(pp.Files, name)
			if !ok {
				switch {
				case rows.removed[name]:
					r.Removed++
				case rows.kept[name]:
					r.Errs = append(r.Errs, fmt.Sprintf("index row of %s shares a line with other files; kept", name))
					r.Failed++
				default:
					r.Gone++
				}
				continue
			}
			if stopped = stopped || ctx.Err() != nil; stopped {
				r.Failed++
				continue
			}
			if err := CheckMemoryPath(claudeDir, t.Path); err != nil {
				r.Errs = append(r.Errs, ShortErr(err))
				r.Failed++
				continue
			}
			size, err := removePlannedFile(t)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				r.Gone++
			case err != nil:
				r.Errs = append(r.Errs, ShortErr(err))
				r.Failed++
			default:
				r.Removed++
				r.Freed += size
			}
		}
	}
	if stopped {
		r.Errs = append(r.Errs, "aborted before the remaining entries")
	}
	return r
}

// memoryProjectRecent reports whether the index or a planned file of pp was
// modified within RecentWindow.
func memoryProjectRecent(pp MemoryProjectPlan) bool {
	if pp.IndexPath != "" && fileRecent(pp.IndexPath) {
		return true
	}
	for _, t := range pp.Files {
		if fileRecent(t.Path) {
			return true
		}
	}
	return false
}

// targetNamed returns the target whose file is called name.
func targetNamed(ts []Target, name string) (Target, bool) {
	for _, t := range ts {
		if filepath.Base(t.Path) == name {
			return t, true
		}
	}
	return Target{}, false
}

// beforeIndexRename, when set, runs just before rewriteIndex re-checks the
// index; tests use it to change the file at that point.
var beforeIndexRename func()

// indexRows names the planned files whose index row rewriteIndex removed and
// those whose row it left because the line names other files too.
type indexRows struct{ removed, kept map[string]bool }

// planned returns the planned names referenced by lines.
func planned(lines []IndexLine, names map[string]bool) map[string]bool {
	m := map[string]bool{}
	for _, l := range lines {
		for _, ref := range lineRefs(l.Text) {
			if names[ref] {
				m[ref] = true
			}
		}
	}
	return m
}

// rewriteIndex drops the plan's rows from the index as it is now and reports
// which names lost their row and which kept it; none left to remove is not an
// error.
func rewriteIndex(pp MemoryProjectPlan) (indexRows, error) {
	st, err := os.Lstat(pp.IndexPath)
	if errors.Is(err, fs.ErrNotExist) {
		return indexRows{}, nil
	}
	if err != nil {
		return indexRows{}, err
	}
	if !st.Mode().IsRegular() {
		return indexRows{}, fmt.Errorf("%s in %s is not a regular file (symlink); the index was left unchanged", IndexFile, pp.Project)
	}
	f, err := safeio.OpenRegular(pp.IndexPath)
	if err != nil {
		return indexRows{}, err
	}
	b, err := safeio.ReadAllLimited(f, maxMemoryFile)
	opened, serr := f.Stat()
	f.Close()
	if err = errors.Join(err, serr); err != nil {
		return indexRows{}, err
	}
	if !os.SameFile(st, opened) {
		return indexRows{}, fmt.Errorf("%s in %s changed while it was being rewritten; left unchanged", IndexFile, pp.Project)
	}
	names := nameSet(pp.Names)
	out, removed, kept := removeRefs(b, names)
	rows := indexRows{removed: planned(removed, names), kept: planned(kept, names)}
	if len(removed) == 0 {
		return rows, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(pp.IndexPath), ".MEMORY.md-*")
	if err != nil {
		return indexRows{}, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return indexRows{}, err
	}
	if err := tmp.Chmod(st.Mode().Perm()); err != nil && runtime.GOOS != "windows" { // permission bits are advisory on Windows
		tmp.Close()
		return indexRows{}, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return indexRows{}, err
	}
	if err := tmp.Close(); err != nil {
		return indexRows{}, err
	}
	if beforeIndexRename != nil {
		beforeIndexRename()
	}
	if now, err := os.Lstat(pp.IndexPath); err != nil || !now.Mode().IsRegular() || !os.SameFile(now, st) || now.Size() != st.Size() || !now.ModTime().Equal(st.ModTime()) {
		return indexRows{}, fmt.Errorf("%s in %s changed while it was being rewritten; left unchanged", IndexFile, pp.Project)
	}
	if err := os.Rename(tmp.Name(), pp.IndexPath); err != nil {
		return indexRows{}, err
	}
	return rows, nil
}

// AnnotateLinks appends ✓ or ✗ after each [[slug]] in body according to links,
// which must come from the same body.
func AnnotateLinks(body string, links []MemLink) string {
	i := 0
	return wikiLink.ReplaceAllStringFunc(body, func(s string) string {
		if i >= len(links) {
			return s
		}
		l := links[i]
		i++
		if l.OK {
			return s + "✓"
		}
		return s + "✗"
	})
}

// removePlannedFile removes the memory file of t after checking, right before
// the removal, that the name is still a regular non-symlink file with the
// device and inode recorded when it was planned. It returns the size of the
// file it removed; an error wrapping fs.ErrNotExist means the file was already
// gone.
func removePlannedFile(t Target) (int64, error) {
	st, err := os.Lstat(t.Path)
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, fmt.Errorf("%s is not a regular file; kept", filepath.Base(t.Path))
	}
	if t.HasID {
		if id, ok := fileIdentity(t.Path); !ok || id != t.ID {
			return 0, fmt.Errorf("%s changed since planning; kept", filepath.Base(t.Path))
		}
	}
	if err := removeFile(t.Path); err != nil {
		return 0, err
	}
	return st.Size(), nil
}
