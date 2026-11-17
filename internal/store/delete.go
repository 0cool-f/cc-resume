package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{7,}$`)

// ValidSessionID reports whether id has the shape of a session id: letters,
// digits, dashes and underscores, at least 8 characters. Anything else is never
// passed to a command line or used to name a path.
func ValidSessionID(id string) bool { return idPattern.MatchString(id) }

// Target is one filesystem path that belongs to a session or a memory plan.
type Target struct {
	Path string
	Size int64
	// ID is the device and inode of the file when it was planned; HasID tells
	// whether it could be read. Only memory files carry it.
	ID    fileID
	HasID bool
}

// Plan lists everything that deleting one session removes.
type Plan struct {
	Session Session
	Targets []Target
	// SharedKept is set when data the session may share was left out of
	// Targets: another copy of the same id exists (OtherCopy), a project
	// directory could not be read (Unreadable says how many), or another
	// session or a running claude process uses its tasks or teams entry.
	SharedKept bool
	Unreadable int
	OtherCopy  bool
	// Newest is the newest modification time of the session's files when it
	// was planned; DeleteChecked refuses a session whose files changed after
	// it.
	Newest time.Time
}

// Total returns the combined size of the plan's targets.
func (p Plan) Total() int64 {
	var n int64
	for _, t := range p.Targets {
		n += t.Size
	}
	return n
}

const idPrefixLen = 8

func idPrefix(id string) string { return id[:min(idPrefixLen, len(id))] }

// idIndex records the project directories that hold a transcript of each
// session id. It is built from the jsonl names on disk plus the given
// sessions, so a transcript that failed to parse still counts.
type idIndex struct {
	unreadable int                        // project directories whose transcripts could not be listed
	dirs       map[string]map[string]bool // id -> project directories
	prefixes   map[string]map[string]bool // id prefix -> ids
	// teamRefs maps a tasks or teams prefix to the ids whose transcript
	// references it; refsUnknown is set when a transcript could not be read.
	teamRefs    map[string]map[string]bool
	refsUnknown bool
}

func newIDIndex(claudeDir string, extra []Session) idIndex {
	ix := idIndex{dirs: map[string]map[string]bool{}, prefixes: map[string]map[string]bool{}}
	add := func(id, proj string) {
		if ix.dirs[id] == nil {
			ix.dirs[id] = map[string]bool{}
		}
		ix.dirs[id][proj] = true
		p := idPrefix(id)
		if ix.prefixes[p] == nil {
			ix.prefixes[p] = map[string]bool{}
		}
		ix.prefixes[p][id] = true
	}
	files, unreadable, _ := transcriptListing(claudeDir)
	ix.unreadable = unreadable
	refs, rerr := teamRefsOf(files)
	ix.teamRefs, ix.refsUnknown = refs, rerr != nil
	for _, f := range files {
		add(strings.TrimSuffix(filepath.Base(f), ".jsonl"), filepath.Base(filepath.Dir(f)))
	}
	for _, s := range extra {
		add(s.ID, s.ProjectDir)
	}
	return ix
}

// ownership says which of the data shared between transcripts a session owns.
type ownership struct {
	// PrefixUnique is true when no other id and no other copy of the same id
	// shares the 8-character id prefix and no other transcript references the
	// tasks or teams entry of that prefix; those entries follow it.
	PrefixUnique bool
	// SharedUnknown is true when a project directory could not be listed: a
	// transcript of the same session or of another one with the same id prefix
	// may hide there, so shared data is never owned.
	SharedUnknown bool
	// SameIDElsewhere is true when another project directory holds a
	// transcript with the same id; file-history, session-env, tasks and teams
	// then belong to both copies and are never owned by either.
	SameIDElsewhere bool
	otherID         bool // another id shares the prefix
	// referenced is true when another session's transcript references the
	// tasks or teams entry of the prefix (a process keeps using them after
	// /clear), or when a transcript could not be read to tell.
	referenced bool
}

func (ix idIndex) ownership(s Session) ownership {
	o := ownership{}
	for proj := range ix.dirs[s.ID] {
		if proj != s.ProjectDir {
			o.SameIDElsewhere = true
		}
	}
	for id := range ix.prefixes[idPrefix(s.ID)] {
		if id != s.ID {
			o.otherID = true
		}
	}
	for id := range ix.teamRefs[idPrefix(s.ID)] {
		if id != s.ID {
			o.referenced = true
		}
	}
	o.referenced = o.referenced || ix.refsUnknown
	o.SharedUnknown = ix.unreadable > 0
	o.PrefixUnique = !o.otherID && !o.SameIDElsewhere && !o.SharedUnknown && !o.referenced
	return o
}

// candidatePaths lists the existing paths that may belong to s: own are the
// transcript and the session directory; shared are file-history, session-env
// and, when tasksOK, the tasks and teams entries named session-<id prefix>
// (teams only when config.json names s as the lead session).
func candidatePaths(claudeDir string, s Session, tasksOK bool) (own, shared []string) {
	projDir := filepath.Join(claudeDir, "projects", s.ProjectDir)
	ownC := []string{filepath.Join(projDir, s.ID+".jsonl"), filepath.Join(projDir, s.ID)}
	sharedC := []string{filepath.Join(claudeDir, "file-history", s.ID), filepath.Join(claudeDir, "session-env", s.ID)}
	if tasksOK && len(s.ID) >= idPrefixLen {
		named := "session-" + idPrefix(s.ID)
		sharedC = append(sharedC, filepath.Join(claudeDir, "tasks", named))
		if team := filepath.Join(claudeDir, "teams", named); teamLeadIs(team, s.ID) {
			sharedC = append(sharedC, team)
		}
	}
	exist := func(c []string) []string {
		var out []string
		for _, p := range c {
			if _, err := os.Lstat(p); err == nil {
				out = append(out, p)
			}
		}
		return out
	}
	return exist(ownC), exist(sharedC)
}

// ownedPaths lists the existing paths that belong to s: the transcript, the
// session directory, and file-history, session-env, tasks and teams entries
// unless another copy of the same id exists (see ownership). It is the single
// definition of ownership shared by deletion and size accounting.
func ownedPaths(claudeDir string, s Session, o ownership) []string {
	own, shared := candidatePaths(claudeDir, s, o.PrefixUnique)
	if o.SameIDElsewhere || o.SharedUnknown {
		return own
	}
	return append(own, shared...)
}

// ownedBytes is the combined size of ownedPaths, which is what deleting s frees.
func ownedBytes(claudeDir string, s Session, o ownership) int64 {
	var n int64
	for _, p := range ownedPaths(claudeDir, s, o) {
		n += pathSize(p)
	}
	return n
}

// PlanDelete computes the paths owned by s; all adds sessions to the ids found
// on disk. See ownedPaths for the shared-data conditions; SharedKept reports
// that shared data exists but is left because another copy of the id exists.
func PlanDelete(claudeDir string, s Session, all []Session) (Plan, error) {
	if !idPattern.MatchString(s.ID) {
		return Plan{}, fmt.Errorf("refusing unusual session id %q", s.ID)
	}
	live, err := LiveCheck(claudeDir)
	if err != nil {
		return Plan{}, err
	}
	return planDelete(claudeDir, s, live, newIDIndex(claudeDir, all))
}

// planDelete is PlanDelete with the live state and the id index already read;
// it only reads them, so several sessions may be planned at once.
func planDelete(claudeDir string, s Session, live Liveness, ix idIndex) (Plan, error) {
	if !idPattern.MatchString(s.ID) {
		return Plan{}, fmt.Errorf("refusing unusual session id %q", s.ID)
	}
	plan := Plan{Session: s}
	o := ix.ownership(s)
	for _, c := range ownedPaths(claudeDir, s, o) {
		if err := CheckSafe(claudeDir, c, s.ID); err != nil {
			return Plan{}, err
		}
		if prefixEntryInUse(live, s.ID, c) {
			continue
		}
		plan.Targets = append(plan.Targets, Target{Path: c, Size: pathSize(c)})
	}
	own, shared := candidatePaths(claudeDir, s, !o.otherID)
	plan.SharedKept = len(plan.Targets) < len(own)+len(shared)
	plan.OtherCopy = plan.SharedKept && o.SameIDElsewhere
	if o.SharedUnknown {
		plan.Unreadable = ix.unreadable
	}
	plan.Newest = newestTime(recencyRoots(claudeDir, s))
	return plan, nil
}

// BatchEntry is the delete plan of one session of a batch together with what
// the confirmation shows about it.
type BatchEntry struct {
	Plan Plan
	// Future counts the files dated beyond ClockSkew (FutureTimestamps).
	Future int
	// Recent is set, with the age of the newest file, when the session changed
	// within RecentWindow (RecentAge).
	Recent bool
	Age    time.Duration
}

// BatchResult is PlanDeleteBatch's answer: the entries of the sessions that
// can be planned, in input order, and the live sessions left out.
type BatchResult struct {
	Entries []BatchEntry
	Skipped []Session
}

// PlanDeleteBatch plans the delete of every session of picked: the live state
// and the id index of all are read once for the batch, and the sessions are
// planned in parallel. A session marked live, or live now, goes to Skipped;
// the first planning error fails the whole batch, as a single PlanDelete
// would.
func PlanDeleteBatch(claudeDir string, picked, all []Session) (BatchResult, error) {
	return PlanDeleteBatchProgress(claudeDir, picked, all, nil)
}

// PlanDeleteBatchProgress is PlanDeleteBatch reporting the sessions planned so
// far: progress(done, total) runs on the planning goroutines after each
// session, so it must be safe for concurrent calls. A nil progress is ignored.
func PlanDeleteBatchProgress(claudeDir string, picked, all []Session, progress func(done, total int)) (BatchResult, error) {
	live, err := LiveCheck(claudeDir)
	if err != nil {
		return BatchResult{}, err
	}
	var res BatchResult
	var todo []Session
	for _, s := range picked {
		if s.Live || live.IDs[s.ID] {
			live.ApplyLive(&s)
			s.Live = true
			res.Skipped = append(res.Skipped, s)
			continue
		}
		todo = append(todo, s)
	}
	if len(todo) == 0 {
		return res, nil
	}
	ix := newIDIndex(claudeDir, all)
	entries := make([]BatchEntry, len(todo))
	errs := make([]error, len(todo))
	var planned atomic.Int64
	forEach(len(todo), func(i int) {
		s := todo[i]
		p, err := planDelete(claudeDir, s, live, ix)
		e := BatchEntry{Plan: p, Future: FutureTimestamps(claudeDir, s)}
		e.Age, e.Recent = RecentAge(claudeDir, s)
		entries[i], errs[i] = e, err
		if progress != nil {
			progress(int(planned.Add(1)), len(todo))
		}
	})
	if err := firstErr(errs); err != nil {
		return BatchResult{}, err
	}
	res.Entries = entries
	return res, nil
}

// firstErr is the first non-nil error of errs in order.
func firstErr(errs []error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// prefixEntryInUse reports whether path is the tasks or teams entry of id's
// prefix and a running claude process may be using it: something in it was
// modified after the earliest running process started (see Liveness.InUse).
func prefixEntryInUse(l Liveness, id, path string) bool {
	if filepath.Base(path) != "session-"+idPrefix(id) {
		return false
	}
	return l.InUse(newestTime([]string{path}))
}

// ErrChangedSincePlan is returned by DeleteChecked, before anything is
// removed, when files of the session were modified after it was planned.
var ErrChangedSincePlan = errors.New("modified after the delete was planned; nothing removed, try again")

func teamLeadIs(teamDir, id string) bool {
	b, err := readRegular(filepath.Join(teamDir, "config.json"), maxSmallJSON)
	if err != nil {
		return false
	}
	var v struct {
		LeadSessionID string `json:"leadSessionId"`
	}
	return json.Unmarshal(b, &v) == nil && v.LeadSessionID == id
}

// CheckSafe verifies that path lies strictly inside claudeDir and that its
// final component carries the session id (or its 8-character prefix for the
// tasks and teams entries).
func CheckSafe(claudeDir, path, id string) error {
	return checkSafe(claudeDir, path, id, foldCase)
}

func checkSafe(claudeDir, path, id string, fold bool) error {
	if _, ok := strictlyInside(claudeDir, path, fold); !ok {
		return fmt.Errorf("path %s is outside %s", path, claudeDir)
	}
	base := filepath.Base(path)
	if fold {
		base, id = strings.ToLower(base), strings.ToLower(id)
	}
	if !strings.Contains(base, id) && base != "session-"+id[:min(8, len(id))] {
		return fmt.Errorf("path %s does not contain session id %s", path, id)
	}
	return nil
}

func pathSize(p string) int64 {
	st, err := os.Lstat(p)
	if err != nil {
		return 0
	}
	if !st.IsDir() {
		return st.Size()
	}
	return dirSize(p)
}

// afterDeleteTarget, when set, runs after each target was removed; tests use
// it to change the world between two targets.
var afterDeleteTarget func(path string)

// DeleteResult carries the non-fatal outcome of DeleteChecked.
type DeleteResult struct {
	// SharedKept is true when shared data was left because another session
	// appeared after planning.
	SharedKept bool
	// Freed is the size of the files this call itself removed, so kept shared
	// data, a failed removal and what another process removed first do not
	// count.
	Freed int64
	// Gone is true when every target had already been removed (by another
	// process) before this call reached it: nothing was freed and nothing
	// failed.
	Gone bool
}

// Delete permanently removes the plan's targets; see DeleteChecked.
func Delete(claudeDir string, p Plan) error {
	_, err := DeleteChecked(claudeDir, p)
	return err
}

// DeleteChecked permanently removes the plan's targets. It refuses live sessions,
// re-checks every path and the liveness of the session before each target, and recomputes ownership of the shared data
// (file-history, session-env, tasks, teams) from a fresh listing of the
// transcripts before removing it: shared data that another session now
// claims is kept and reported in the result.
func DeleteChecked(claudeDir string, p Plan) (DeleteResult, error) {
	var res DeleteResult
	id := p.Session.ID
	live, err := LiveCheck(claudeDir)
	if err != nil {
		return res, err
	}
	if live.IDs[id] {
		return res, fmt.Errorf("session %s is live", id)
	}
	// A zero Newest means no dated file existed when planning, so any dated
	// file now has appeared since.
	if newestTime(recencyRoots(claudeDir, p.Session)).After(p.Newest) {
		return res, fmt.Errorf("session %s %w", idPrefix(id), ErrChangedSincePlan)
	}
	projDir := filepath.Dir(p.Session.JSONLPath)
	own := map[string]bool{filepath.Clean(p.Session.JSONLPath): true, filepath.Join(projDir, id): true}
	var fresh *ownership
	processed, anyExisted := 0, false
	var errs []error
	for _, t := range p.Targets {
		if live, err = LiveCheck(claudeDir); err != nil {
			errs = append(errs, fmt.Errorf("%w; the rest was kept", err))
			break
		}
		if live.IDs[id] {
			errs = append(errs, fmt.Errorf("session %s became live; the rest was kept", id))
			break
		}
		if err := CheckSafe(claudeDir, t.Path, id); err != nil {
			errs = append(errs, err)
			continue
		}
		if !own[filepath.Clean(t.Path)] {
			if prefixEntryInUse(live, id, t.Path) {
				res.SharedKept = true
				continue
			}
			if fresh == nil {
				o := newIDIndex(claudeDir, nil).ownership(p.Session)
				fresh = &o
			}
			if !stillOwnsShared(*fresh, id, t.Path) {
				res.SharedKept = true
				continue
			}
		}
		freed, existed, err := removeCounting(t.Path)
		if err != nil {
			errs = append(errs, err)
		}
		res.Freed += freed
		processed++
		anyExisted = anyExisted || existed
		if afterDeleteTarget != nil {
			afterDeleteTarget(t.Path)
		}
	}
	res.Gone = processed > 0 && !anyExisted && len(errs) == 0
	return res, errors.Join(errs...)
}

// stillOwnsShared reports whether the session id still exclusively owns the
// shared entry at path: a tasks or teams entry (named by the id prefix) needs
// a unique prefix, file-history and session-env entries (named by the id) need
// that no other copy of the id exists.
func stillOwnsShared(o ownership, id, path string) bool {
	if filepath.Base(path) == "session-"+idPrefix(id) {
		return o.PrefixUnique
	}
	return !o.SameIDElsewhere && !o.SharedUnknown
}
