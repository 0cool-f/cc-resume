package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"cc-resume/internal/safeio"
	"cc-resume/internal/secrets"
	"cc-resume/internal/textsafe"
)

// Session is the metadata of one stored conversation.
type Session struct {
	ID          string
	JSONLPath   string
	ProjectDir  string // directory under projects/ holding the jsonl
	Cwd         string // directory that maps to ProjectDir
	LastCwd     string // cwd of the last record; differs from Cwd after a mid-session cd
	GitBranch   string
	Version     string
	Title       string
	FirstPrompt string
	LastPrompt  string
	Started     time.Time
	LastActive  time.Time
	Messages    int
	Prompts     int // real user prompts, excluding tool results and injected text
	CostUSD     float64
	PR          string
	Compactions int
	Subagents   int
	Bytes       int64 // total size of everything deleting the session removes
	Live        bool
	// LiveFile is set for a Live session whose pid file names a process on
	// another host or in a container, which cannot be checked from here.
	LiveFile    string
	Secrets     int      // distinct secret values found; set by the secret scan
	ContinuedIn []string // sessions this one continues in (continued-in records)
	ForkOf      []string // sessions referenced by fork-context-ref records
	Stub        bool     // the jsonl has no user, assistant, system or attachment record
	MetaTypes   []string // record types of a stub, in order of first appearance
	Continued   bool     // a continued-in target exists; set by MarkContinued
}

// parsed is the part of Session derived from the jsonl alone; it is what the
// index cache stores.
type parsed struct {
	Cwds        []string // distinct record cwds, in order of first appearance
	LastCwd     string
	GitBranch   string
	Version     string
	CustomTitle string
	AITitle     string
	FirstPrompt string
	LastPrompt  string
	Started     time.Time
	LastActive  time.Time
	Messages    int
	Prompts     int
	CostUSD     float64
	PR          string
	Compactions int
	ContinuedIn []string
	ForkOf      []string
	Stub        bool
	MetaTypes   []string
	// TeamRefs are the 8-character prefixes of the tasks and teams entries the
	// transcript references (see teamRefsIn).
	TeamRefs []string
	// TeamRefsPartial is set when lines over MaxLine were not searched for
	// references; such a transcript is never memoized as having known ones.
	TeamRefsPartial bool
}

func parseFile(path string) (parsed, error) {
	var p parsed
	var meta []string
	conversation := false
	refs := map[string]bool{}
	skipped, err := ReadLinesCounted(path, func(line []byte) bool {
		teamRefsIn(line, func(prefix string) { refs[prefix] = true })
		var rec Record
		if json.Unmarshal(line, &rec) != nil {
			return true
		}
		r := &rec
		switch r.Type {
		case "user", "assistant", "system", "attachment":
			conversation = true
		default:
			meta = appendUnique(meta, r.Type)
		}
		switch r.Type {
		case "custom-title":
			if r.CustomTitle != "" {
				p.CustomTitle = r.CustomTitle
			}
		case "ai-title":
			if r.AITitle != "" {
				p.AITitle = r.AITitle
			}
		case "last-prompt":
			if r.LastPrompt != "" {
				p.LastPrompt = r.LastPrompt
			}
		case "cost-state":
			p.CostUSD = r.TotalCostUSD
		case "pr-link":
			if r.PRURL != "" {
				p.PR = r.PRURL
			}
		case "continued-in":
			p.ContinuedIn = appendUnique(p.ContinuedIn, r.ContinuedIn)
		case "fork-context-ref":
			p.ForkOf = appendUnique(p.ForkOf, r.ParentSessionID)
		case "system":
			if r.Subtype == "compact_boundary" {
				p.Compactions++
			}
		case "user", "assistant":
			if r.IsSidechain {
				return true
			}
			if r.Cwd != "" {
				p.LastCwd = r.Cwd
				p.Cwds = appendUnique(p.Cwds, r.Cwd)
			}
			if r.GitBranch != "" {
				p.GitBranch = r.GitBranch
			}
			if r.Version != "" {
				p.Version = r.Version
			}
			if t, err := time.Parse(time.RFC3339Nano, r.Timestamp); err == nil {
				if p.Started.IsZero() {
					p.Started = t
				}
				p.LastActive = t
			}
			if r.Type == "user" {
				if txt := r.PromptText(); txt != "" {
					p.Prompts++
					p.Messages++
					if p.FirstPrompt == "" {
						p.FirstPrompt = txt
					}
				}
			} else if r.Message != nil {
				for _, b := range r.Message.Blocks() {
					if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
						p.Messages++
						break
					}
				}
			}
		}
		return true
	})
	if !conversation {
		p.Stub, p.MetaTypes = true, meta
	}
	p.TeamRefs = sortedRefs(refs)
	p.TeamRefsPartial = skipped > 0
	p.GitBranch, p.Version, p.PR = cleanLine(p.GitBranch), cleanLine(p.Version), cleanLine(p.PR)
	p.FirstPrompt, p.LastPrompt = cleanText(p.FirstPrompt), cleanText(p.LastPrompt)
	p.CustomTitle, p.AITitle = cleanText(p.CustomTitle), cleanText(p.AITitle)
	p.LastCwd = cleanPath(p.LastCwd)
	for i := range p.Cwds {
		p.Cwds[i] = cleanPath(p.Cwds[i])
	}
	p.MetaTypes = cleanLines(p.MetaTypes)
	p.ContinuedIn, p.ForkOf = validIDs(p.ContinuedIn), validIDs(p.ForkOf)
	return p, err
}

// cleanPath is cleanText for a directory: control characters are removed and
// tabs and newlines become spaces, but runs of spaces stay, because resume
// changes into it.
func cleanPath(s string) string { return maskText(textsafe.Line(s)) }

// cleanLines is cleanLine for every element, dropping duplicates it creates.
func cleanLines(list []string) []string {
	var out []string
	for _, s := range list {
		out = appendUnique(out, cleanLine(s))
	}
	return out
}

// validIDs keeps the elements that have the shape of a session id; a linked
// id is shown, searched for and jumped to, so nothing else may pass.
func validIDs(list []string) []string {
	var out []string
	for _, id := range list {
		if ValidSessionID(id) {
			out = append(out, id)
		}
	}
	return out
}

var sentinels = strings.NewReplacer(secrets.MarkOpen, "", secrets.MarkClose, "")

// maskText replaces every secret in s with its masked form and drops the
// highlight sentinels. It is only meant to run on text that textsafe.Strip
// already cleaned, because a control character inside a key would otherwise
// hide it from the detector until the strip rejoined it; use cleanText or
// cleanLine for transcript-derived metadata.
func maskText(s string) string { return sentinels.Replace(secrets.Redact(s)) }

// cleanText strips terminal control characters and then masks secrets; every
// transcript-derived field that is cached or shown goes through it, so no
// later path can leak a value.
func cleanText(s string) string { return maskText(textsafe.Strip(s)) }

// cleanLine is cleanText for a single-line field: whitespace runs collapse
// into one space.
func cleanLine(s string) string { return maskText(textsafe.OneLine(s)) }

// Options controls Scan.
type Options struct {
	ClaudeDir string
	CacheFile string // empty disables the index cache
}

// ScanResult is the outcome of ScanDetailed.
type ScanResult struct {
	Sessions []Session
	// Unreadable counts the project directories that could not be listed; the
	// sessions in them are missing from the result.
	Unreadable int
}

// Scan lists every session under claudeDir/projects, newest first.
func Scan(opt Options) ([]Session, error) {
	r, err := ScanDetailed(opt)
	return r.Sessions, err
}

// ScanDetailed is Scan that also reports the project directories it could not
// read.
func ScanDetailed(opt Options) (ScanResult, error) {
	dirs, unreachable, err := projectDirsCounted(opt.ClaudeDir)
	if err != nil {
		return ScanResult{}, err
	}
	files, unreadable, _ := transcriptsInCounted(dirs)
	unreadable += unreachable
	since := forgetMark()
	cache := loadCache(opt.CacheFile)
	live := LiveState(opt.ClaudeDir)

	type job struct{ path string }
	jobs := make(chan job)
	var mu sync.Mutex
	var out []Session
	newEntries := make(map[string]cacheEntry, len(files))
	var wg sync.WaitGroup
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Go(func() {
			for j := range jobs {
				st, err := safeio.StatRegular(j.path)
				if err != nil {
					continue
				}
				entry, ok := cache[j.path]
				if !ok || entry.Size != st.Size() || !entry.ModTime.Equal(st.ModTime()) {
					p, err := parseFile(j.path)
					if err != nil {
						continue
					}
					entry = cacheEntry{Size: st.Size(), ModTime: st.ModTime(), Parsed: p}
				}
				if !entry.Parsed.TeamRefsPartial {
					rememberTeamRefs(j.path, st, entry.Parsed.TeamRefs)
				}
				s := build(opt.ClaudeDir, j.path, st, entry.Parsed)
				live.ApplyLive(&s)
				mu.Lock()
				out = append(out, s)
				newEntries[j.path] = entry
				mu.Unlock()
			}
		})
	}
	for _, f := range files {
		jobs <- job{f}
	}
	close(jobs)
	wg.Wait()
	saveScanCache(opt.CacheFile, since, newEntries)
	sort.Slice(out, func(i, j int) bool { return sessionBefore(out[i], out[j]) })
	Resize(opt.ClaudeDir, out)
	MarkContinued(out)
	return ScanResult{Sessions: out, Unreadable: unreadable}, nil
}

// Resize recomputes Bytes of the sessions in all as the total size of the
// paths a delete would remove. With ids it only touches sessions sharing an
// id prefix with one of them, which is what a deletion can change; it must be
// called with the full session list because tasks/teams ownership depends on
// the other sessions.
func Resize(claudeDir string, all []Session, ids ...string) {
	ix := newIDIndex(claudeDir, all)
	var touched map[string]bool
	if len(ids) > 0 {
		touched = make(map[string]bool, len(ids))
		for _, id := range ids {
			touched[idPrefix(id)] = true
		}
	}
	idx := make(chan int)
	var wg sync.WaitGroup
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Go(func() {
			for i := range idx {
				s := &all[i]
				s.Bytes = ownedBytes(claudeDir, *s, ix.ownership(*s))
			}
		})
	}
	for i, s := range all {
		if touched == nil || touched[idPrefix(s.ID)] {
			idx <- i
		}
	}
	close(idx)
	wg.Wait()
}

func build(claudeDir, path string, st os.FileInfo, p parsed) Session {
	id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	dir := filepath.Dir(path)
	s := Session{
		ID: id, JSONLPath: path, ProjectDir: filepath.Base(dir),
		Cwd: textsafe.Line(resolveCwd(p.Cwds, filepath.Base(dir))), LastCwd: textsafe.Line(p.LastCwd),
		GitBranch: textsafe.Line(p.GitBranch), Version: textsafe.Line(p.Version),
		FirstPrompt: textsafe.Strip(p.FirstPrompt), LastPrompt: textsafe.Strip(p.LastPrompt),
		Started: p.Started, LastActive: p.LastActive,
		Messages: p.Messages, Prompts: p.Prompts, CostUSD: p.CostUSD, PR: textsafe.Line(p.PR), Compactions: p.Compactions,
		ContinuedIn: p.ContinuedIn, ForkOf: p.ForkOf, Stub: p.Stub, MetaTypes: p.MetaTypes,
	}
	if s.LastActive.IsZero() {
		s.LastActive = st.ModTime()
	}
	sessDir := filepath.Join(dir, id)
	if subs := matchingPaths(filepath.Join(sessDir, "subagents"), "agent-*.jsonl"); subs != nil {
		s.Subagents = len(subs)
	}
	s.Title = oneLine(pickTitle(p, cleanText(readCustomTitleFile(sessDir))))
	return s
}

// pickTitle applies the priority custom title > AI title > first prompt.
func pickTitle(p parsed, fileTitle string) string {
	switch {
	case fileTitle != "":
		return fileTitle
	case p.CustomTitle != "":
		return p.CustomTitle
	case p.AITitle != "":
		return p.AITitle
	}
	return oneLine(p.FirstPrompt)
}

func readCustomTitleFile(sessDir string) string {
	b, err := readRegular(filepath.Join(sessDir, "custom-title.json"), maxSmallJSON)
	if err != nil {
		return ""
	}
	var v struct {
		CustomTitle string `json:"customTitle"`
	}
	if json.Unmarshal(b, &v) != nil {
		return ""
	}
	return v.CustomTitle
}

// oneLine collapses whitespace and strips terminal control characters.
func oneLine(s string) string { return textsafe.OneLine(s) }

func dirSize(root string) int64 {
	var n int64
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			n += info.Size()
		}
		return nil
	})
	return n
}

// Refresh re-reads one session from disk, keeping its live and secret-scan
// state; it is used after the session files were modified.
func Refresh(claudeDir string, s Session, all []Session) (Session, error) {
	st, err := safeio.StatRegular(s.JSONLPath)
	if err != nil {
		return s, err
	}
	p, err := parseFile(s.JSONLPath)
	if err != nil {
		return s, err
	}
	if !p.TeamRefsPartial {
		rememberTeamRefs(s.JSONLPath, st, p.TeamRefs)
	}
	n := build(claudeDir, s.JSONLPath, st, p)
	n.Bytes = ownedBytes(claudeDir, n, newIDIndex(claudeDir, all).ownership(n))
	n.Live, n.LiveFile, n.Secrets, n.Continued = s.Live, s.LiveFile, s.Secrets, s.Continued
	return n, nil
}

// Key identifies one stored copy of a session: the same id can exist in
// several project directories, so selection and plans use project and id.
func (s Session) Key() string { return s.ProjectDir + "/" + s.ID }

// sessionBefore is the order of a scan: newest activity first, then project
// directory and id, so equal timestamps list the same way in every process.
func sessionBefore(a, b Session) bool {
	if !a.LastActive.Equal(b.LastActive) {
		return a.LastActive.After(b.LastActive)
	}
	return TieBefore(a, b)
}

// TieBefore orders two sessions by project directory and then id; every sort
// uses it as the last criterion.
func TieBefore(a, b Session) bool {
	if a.ProjectDir != b.ProjectDir {
		return a.ProjectDir < b.ProjectDir
	}
	return a.ID < b.ID
}
