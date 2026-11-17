package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"cc-resume/internal/safeio"
	"cc-resume/internal/textsafe"
)

// OrphanKind classifies an orphaned directory.
type OrphanKind int

// The kinds of orphan, in display order.
const (
	OrphanTasks OrphanKind = iota
	OrphanTeams
	OrphanFileHistory
	OrphanSessionEnv
	OrphanProjectDir
	OrphanTemp // a temporary file of an interrupted redaction
)

// String returns the directory the kind lives in.
func (k OrphanKind) String() string {
	return [...]string{"tasks", "teams", "file-history", "session-env", "projects", "temp"}[k]
}

var (
	sessionPrefixDir = regexp.MustCompile(`^session-[0-9a-f]{8}$`)
	uuidName         = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// Orphan is a directory whose session no longer exists, or (OrphanTemp) a
// temporary file an interrupted redaction left behind, which may still hold
// cleartext secrets.
type Orphan struct {
	Kind          OrphanKind
	Path          string
	Name          string
	ProjectDir    string // only for OrphanProjectDir
	Size          int64
	Files         int
	ModTime       time.Time
	LeadSessionID string // teams: leadSessionId from config.json
}

// Key identifies the orphan across rescans.
func (o Orphan) Key() string { return o.Path }

// ErrProjectsUnreadable means the transcripts could not be listed, so no
// orphan can be told from live data.
var ErrProjectsUnreadable = errors.New("cannot read projects/: orphans not computed")

// ErrNoSessions refuses an orphan delete while projects/ holds no transcript:
// every entry would count as orphan, which is what a wrong or unmounted Claude
// directory looks like.
var ErrNoSessions = errors.New("no sessions exist under projects/; orphans are not deleted")

// orphanOwners is what decides whether an entry still belongs to a session:
// the transcript ids, the tasks and teams prefixes the transcripts reference,
// and the running claude processes.
type orphanOwners struct {
	ids  []string
	refs map[string]map[string]bool
	live Liveness
}

// loadOwners reads the transcripts and the live state. It fails when a
// project directory or a transcript cannot be read, or when the live state is
// uncertain, because an entry could then be wrongly taken for an orphan.
func loadOwners(claudeDir string) (orphanOwners, error) {
	files, err := transcriptPaths(claudeDir)
	if err != nil {
		return orphanOwners{}, fmt.Errorf("%w (%w)", ErrProjectsUnreadable, err)
	}
	refs, err := teamRefsOf(files)
	if err != nil {
		return orphanOwners{}, fmt.Errorf("%w (%w)", ErrProjectsUnreadable, err)
	}
	live, err := LiveCheck(claudeDir)
	if err != nil {
		return orphanOwners{}, err
	}
	o := orphanOwners{ids: make([]string, 0, len(files)), refs: refs, live: live}
	for _, f := range files {
		o.ids = append(o.ids, transcriptID(f))
	}
	return o, nil
}

// sessionPrefix is the tasks/teams directory name for a session id, the same
// convention PlanDelete uses.
func sessionPrefix(id string) string { return "session-" + id[:min(8, len(id))] }

// owns reports whether an existing or live session owns the entry at path of
// the given kind. A tasks or teams entry is also owned by the session its
// teams config.json names as the lead, by any transcript that references it,
// and by a running process when it was modified after that process started
// (after /clear a process keeps using the entries of its former id).
func (o orphanOwners) owns(kind OrphanKind, path string) bool {
	name := filepath.Base(path)
	prefixed := kind == OrphanTasks || kind == OrphanTeams
	match := func(id string) bool {
		if prefixed {
			return len(id) >= 8 && sessionPrefix(id) == name
		}
		return id == name
	}
	if slices.ContainsFunc(o.ids, match) {
		return true
	}
	for id := range o.live.IDs {
		if match(id) {
			return true
		}
	}
	if !prefixed {
		return false
	}
	if len(o.refs[strings.TrimPrefix(name, "session-")]) > 0 {
		return true
	}
	if o.live.InUse(newestTime([]string{path})) {
		return true
	}
	if kind == OrphanTeams {
		for _, lead := range teamIDs(path) {
			if o.live.IDs[lead] {
				return true
			}
			if slices.Contains(o.ids, lead) {
				return true
			}
		}
	}
	return false
}

func nameMatches(kind OrphanKind, name string) bool {
	if kind == OrphanTasks || kind == OrphanTeams {
		return sessionPrefixDir.MatchString(name)
	}
	return uuidName.MatchString(name)
}

// orphanMinAge is how long an entry must have been untouched before it is
// offered as an orphan; a younger one may belong to a session that is being
// created.
const orphanMinAge = 10 * time.Minute

// OrphanScan is the result of ScanOrphansInfo.
type OrphanScan struct {
	Orphans []Orphan
	Recent  int // candidates left out because they changed in the last 10 minutes
	// NoSessions is true when projects/ is readable but holds no transcript, so
	// every candidate is an orphan.
	NoSessions bool
}

// ScanOrphans lists directories without a session, excluding anything that
// belongs to a live session or changed recently, sorted by kind and then size.
func ScanOrphans(claudeDir string) ([]Orphan, error) {
	r, err := ScanOrphansInfo(claudeDir)
	return r.Orphans, err
}

// ScanOrphansInfo is ScanOrphans plus the number of recently modified
// candidates it left out.
func ScanOrphansInfo(claudeDir string) (OrphanScan, error) {
	owners, err := loadOwners(claudeDir)
	if err != nil {
		return OrphanScan{}, err
	}
	now := time.Now()
	var out []Orphan
	recent := 0
	add := func(kind OrphanKind, path, projDir string) {
		name := filepath.Base(path)
		if !nameMatches(kind, name) {
			return
		}
		if owners.owns(kind, path) {
			return
		}
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() {
			return
		}
		o := Orphan{Kind: kind, Path: path, Name: name, ProjectDir: textsafe.Line(projDir), ModTime: st.ModTime()}
		o.Size, o.Files, o.ModTime = walkStats(path, o.ModTime)
		if now.Sub(o.ModTime) < orphanMinAge {
			recent++
			return
		}
		if kind == OrphanTeams {
			o.LeadSessionID = teamLead(path)
		}
		out = append(out, o)
	}
	for _, k := range []OrphanKind{OrphanTasks, OrphanTeams, OrphanFileHistory, OrphanSessionEnv} {
		dirs, _ := childPaths(filepath.Join(claudeDir, k.String()))
		for _, d := range dirs {
			add(k, d, "")
		}
	}
	projects, _ := projectDirs(claudeDir)
	for _, pd := range projects {
		dirs, _ := childPaths(pd)
		for _, d := range dirs {
			add(OrphanProjectDir, d, filepath.Base(pd))
		}
	}
	for _, p := range RedactTemps(claudeDir) {
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if now.Sub(st.ModTime()) < orphanMinAge {
			recent++
			continue
		}
		out = append(out, Orphan{Kind: OrphanTemp, Path: p, Name: filepath.Base(p), Size: st.Size(), Files: 1, ModTime: st.ModTime()})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Size != out[j].Size {
			return out[i].Size > out[j].Size
		}
		return out[i].Path < out[j].Path
	})
	return OrphanScan{Orphans: out, Recent: recent, NoSessions: len(owners.ids) == 0}, nil
}

// walkStats returns the total size, regular file count and newest mtime under root.
func walkStats(root string, newest time.Time) (size int64, files int, mod time.Time) {
	mod = newest
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.ModTime().After(mod) {
			mod = info.ModTime()
		}
		if !d.IsDir() {
			size += info.Size()
			files++
		}
		return nil
	})
	return size, files, mod
}

func teamLead(teamDir string) string {
	ids := teamIDs(teamDir)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// teamIDs returns the leadSessionId of a team's config.json first, followed
// by every other session id written in it (such as the scratchpad paths in
// the members' cwd, which name the session that runs the team).
func teamIDs(teamDir string) []string {
	b, err := readRegular(filepath.Join(teamDir, "config.json"), maxSmallJSON)
	if err != nil {
		return nil
	}
	var v struct {
		LeadSessionID string `json:"leadSessionId"`
	}
	var out []string
	if json.Unmarshal(b, &v) == nil && v.LeadSessionID != "" {
		out = append(out, cleanLine(v.LeadSessionID))
	}
	for _, m := range uuidInText.FindAll(b, -1) {
		out = appendUnique(out, string(m))
	}
	return out
}

var uuidInText = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// CheckOrphanSafe verifies that o lies at its canonical location inside
// claudeDir and that its name has the shape of its kind.
func CheckOrphanSafe(claudeDir string, o Orphan) error {
	return checkOrphanSafe(claudeDir, o, foldCase)
}

func checkOrphanSafe(claudeDir string, o Orphan, fold bool) error {
	if o.Kind == OrphanTemp {
		return checkTempSafe(claudeDir, o, fold)
	}
	rel, ok := strictlyInside(claudeDir, o.Path, fold)
	if !ok {
		return fmt.Errorf("path %s is outside %s", o.Path, claudeDir)
	}
	p, _ := filepath.Abs(o.Path)
	parts := strings.Split(rel, string(filepath.Separator))
	want := 2
	if o.Kind == OrphanProjectDir {
		want = 3
	}
	if len(parts) != want || !sameName(parts[0], o.Kind.String(), fold) || o.Kind < OrphanTasks || o.Kind > OrphanProjectDir {
		return fmt.Errorf("path %s is not a %s entry", o.Path, o.Kind)
	}
	if o.Kind == OrphanProjectDir && (parts[1] == "" || parts[1] == "..") {
		return fmt.Errorf("path %s has a bad project directory", o.Path)
	}
	name := parts[len(parts)-1]
	if !nameMatches(o.Kind, name) {
		return fmt.Errorf("path %s does not look like a %s entry", o.Path, o.Kind)
	}
	if st, err := os.Lstat(p); err == nil && !st.IsDir() {
		return fmt.Errorf("path %s is not a directory", o.Path)
	}
	return nil
}

// OrphanResult is the outcome of DeleteOrphansResult.
type OrphanResult struct {
	// Removed lists the entries that no longer exist afterwards, those another
	// process had already removed included.
	Removed []string
	// Gone counts the entries that were already missing when this call reached
	// them; they are in Removed too.
	Gone int
	// Freed is the size of the files this call itself removed.
	Freed int64
	Err   error
}

// DeleteOrphans permanently removes the given orphans. Every entry is checked
// for path safety and re-checked against the current sessions and live
// processes right before removal; the sizes of removed entries are summed.
func DeleteOrphans(claudeDir string, list []Orphan) (removed []string, freed int64, err error) {
	r := DeleteOrphansResult(context.Background(), claudeDir, list)
	return r.Removed, r.Freed, r.Err
}

// DeleteOrphansResult is DeleteOrphans with the entries that were already
// gone counted apart and only the bytes this call removed as freed. ctx is
// checked before each entry; once it is done the remaining entries are left
// untouched.
func DeleteOrphansResult(ctx context.Context, claudeDir string, list []Orphan) OrphanResult {
	var r OrphanResult
	owners, err := loadOwners(claudeDir)
	if err != nil {
		r.Err = err
		return r
	}
	var errs []string
	for i, o := range list {
		if ctx.Err() != nil {
			errs = append(errs, fmt.Sprintf("aborted: %d entries not processed", len(list)-i))
			break
		}
		if e := CheckOrphanSafe(claudeDir, o); e != nil {
			errs = append(errs, ShortErr(e))
			continue
		}
		if o.Kind != OrphanTemp {
			if len(owners.ids) == 0 {
				errs = append(errs, fmt.Sprintf("%s: %v", o.Name, ErrNoSessions))
				continue
			}
			live, le := LiveCheck(claudeDir)
			if le != nil {
				errs = append(errs, fmt.Sprintf("%s: %s; the rest was kept", o.Name, ShortErr(le)))
				break
			}
			owners.live = live
			if owners.owns(o.Kind, o.Path) {
				errs = append(errs, fmt.Sprintf("%s now belongs to a session; kept", o.Name))
				continue
			}
			if _, _, mod := walkStats(o.Path, time.Time{}); !o.ModTime.IsZero() && mod.After(o.ModTime) {
				errs = append(errs, fmt.Sprintf("%s changed since the scan; kept", o.Name))
				continue
			}
		}
		freed, existed, e := removeCounting(o.Path)
		r.Freed += freed
		if e != nil {
			errs = append(errs, ShortErr(e))
			continue
		}
		r.Removed = append(r.Removed, o.Path)
		if !existed {
			r.Gone++
		}
	}
	if len(errs) > 0 {
		r.Err = fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return r
}

// checkTempSafe verifies that o is a redaction temporary below projects/ or
// file-history/ of claudeDir, and a regular file when it exists.
func checkTempSafe(claudeDir string, o Orphan, fold bool) error {
	rel, ok := strictlyInside(claudeDir, o.Path, fold)
	if !ok {
		return fmt.Errorf("path %s is outside %s", o.Path, claudeDir)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 3 || !(sameName(parts[0], "projects", fold) || sameName(parts[0], "file-history", fold)) || slices.Contains(parts, "..") {
		return fmt.Errorf("%s is not where a redaction writes", o.Name)
	}
	if !IsRedactTempName(parts[len(parts)-1]) {
		return fmt.Errorf("%s is not a redaction temporary file", parts[len(parts)-1])
	}
	if st, err := os.Lstat(o.Path); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s: %w", parts[len(parts)-1], safeio.ErrNotRegular)
	}
	return nil
}
