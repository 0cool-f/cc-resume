package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"cc-resume/internal/safeio"
	"cc-resume/internal/secrets"
)

// RedactOptions controls Redact.
type RedactOptions struct {
	// Rules is the set of enabled rule names; a rule absent from it is left
	// alone.
	Rules  map[string]bool
	DryRun bool // run every check but write nothing
	// IndexCache and SecretsCache are the cache files whose entries for the
	// rewritten files are dropped; empty names are skipped.
	IndexCache, SecretsCache string
	// Progress, when set, is called once after each file is processed; the
	// total number of calls is RedactPlan.FileCount at most.
	Progress func()
}

// RedactFileResult is the outcome for one file of a session. It never holds
// a secret value.
type RedactFileResult struct {
	File   string // path relative to the session, as in SecretWhere
	Values int    // replaced values (would-be replaced in a dry run)
	ByRule map[string]int
	Err    string // set when the file was left untouched
}

// RedactResult is the outcome for one session: the files that changed (or
// would), the files that failed, and a session-level refusal.
type RedactResult struct {
	ID      string
	Changed []RedactFileResult
	Failed  []RedactFileResult
	// Skipped counts files left out per reason (see the Skip constants); it
	// never names a file.
	Skipped map[string]int
	// OutsideLinks counts the links of the skipped hard-linked files that are
	// not files of the redacted batch.
	OutsideLinks int
	// Warnings are checks that could not be confirmed on files that were
	// redacted nonetheless; they name no file.
	Warnings []string
	// Checked is the number of files examined: every file of the session that
	// was not left unprocessed by a cancel, whatever its outcome.
	Checked int
	Err     string
}

// Values is the number of values replaced in the changed files.
func (r RedactResult) Values() int {
	n := 0
	for _, f := range r.Changed {
		n += f.Values
	}
	return n
}

// ByRule is the replaced values per rule over the changed files.
func (r RedactResult) ByRule() map[string]int {
	out := map[string]int{}
	for _, f := range r.Changed {
		for rule, n := range f.ByRule {
			out[rule] += n
		}
	}
	return out
}

// redactCandidates lists the files of s that redaction may consider: those the
// scan reads that lie inside a path s owns, are regular files and resolve,
// symlinks followed, inside a directory s owns. The returned map counts the
// files left out per reason.
func redactCandidates(claudeDir string, s Session) ([]secretFile, map[string]int, error) {
	if !idPattern.MatchString(s.ID) {
		return nil, nil, fmt.Errorf("refusing unusual session id %q", s.ID)
	}
	owned := ownedPaths(claudeDir, s, ownership{})
	for _, o := range owned {
		if err := CheckSafe(claudeDir, o, s.ID); err != nil {
			return nil, nil, err
		}
	}
	cands, skipped := checkedSecretFiles(s)
	if skipped == nil {
		skipped = map[string]int{}
	}
	var out []secretFile
	for _, f := range cands {
		if !within(owned, f.path) {
			continue
		}
		if st, err := os.Lstat(f.path); err != nil {
			continue
		} else if !st.Mode().IsRegular() {
			skipped[SkipNotRegular]++
			continue
		}
		out = append(out, f)
	}
	return out, skipped, nil
}

// within reports whether path equals one of the roots or lies below it.
func within(roots []string, path string) bool {
	for _, r := range roots {
		if insideOrEqual(r, path, foldCase) {
			return true
		}
	}
	return false
}

// plannedFile is a file the redaction rewrites; links lists every path of the
// batch that is a hard link of it (empty for a file with one link). id is its
// identity when planned, and sessions the ids of the sessions that own it or
// one of its links.
type plannedFile struct {
	secretFile
	links    []string
	id       fileID
	sessions []string
}

// sessionPlan is what the redaction does for one session of the batch.
type sessionPlan struct {
	files   []plannedFile
	skipped map[string]int
	outside int // links of skipped files that lie outside the batch
	err     string
}

// RedactPlan is the redaction of a batch of sessions. A hard-linked file is
// rewritten only when all its links are files of non-live sessions of the
// batch, and then once, in the first session that lists it.
type RedactPlan struct {
	claudeDir string
	batch     []Session
	per       map[string]*sessionPlan
	// SharedFiles is the number of skipped hard-linked files that have a link
	// in a session outside the batch; SharedWith lists those sessions' ids.
	SharedFiles int
	SharedWith  []string
}

// PlanRedact decides what redacting the sessions of batch together does. All
// is every known session; it is only used to name the sessions outside the
// batch that share a hard-linked file with it.
func PlanRedact(claudeDir string, batch, all []Session) RedactPlan {
	p := RedactPlan{claudeDir: claudeDir, per: map[string]*sessionPlan{}}
	for _, s := range batch {
		if _, dup := p.per[s.Key()]; !dup {
			p.per[s.Key()] = nil
			p.batch = append(p.batch, s)
		}
	}
	batch = p.batch
	live, liveErr := LiveCheck(claudeDir)

	// The per-session work (recency walk, ownership and path checks, and the
	// link count and identity of every file) is independent and runs in
	// parallel; the merge below runs in batch order, so the plan does not
	// depend on the schedule.
	type candFile struct {
		f     secretFile
		links uint64
		id    fileID
		idOK  bool
	}
	type sessionCands struct {
		files   []candFile
		skipped map[string]int
		err     string
	}
	prep := make([]sessionCands, len(batch))
	forEach(len(batch), func(i int) {
		s := batch[i]
		c := &prep[i]
		switch {
		case liveErr != nil:
			c.err = ShortErr(liveErr)
			return
		case s.Live || live.IDs[s.ID]:
			c.err = "session is live"
			return
		case RecentlyModified(claudeDir, s):
			c.err = ErrRecent.Error()
			return
		}
		files, skipped, err := redactCandidates(claudeDir, s)
		if err != nil {
			c.err = ShortErr(err)
			return
		}
		c.skipped = skipped
		for _, f := range files {
			cf := candFile{f: f, links: linkCount(f.path)}
			cf.id, cf.idOK = fileIdentity(f.path)
			c.files = append(c.files, cf)
		}
	})

	owners := map[fileID][]string{}
	ownerIDs := map[fileID][]string{}
	for i, s := range batch {
		sp := &sessionPlan{}
		p.per[s.Key()] = sp
		if prep[i].err != "" {
			sp.err = prep[i].err
			continue
		}
		sp.skipped = prep[i].skipped
		for _, cf := range prep[i].files {
			if cf.links > 1 && cf.idOK && !containsString(owners[cf.id], cf.f.path) {
				owners[cf.id] = append(owners[cf.id], cf.f.path)
				if !containsString(ownerIDs[cf.id], s.ID) {
					ownerIDs[cf.id] = append(ownerIDs[cf.id], s.ID)
				}
			}
		}
	}
	claimed := map[fileID]bool{}
	planned := map[string]bool{} // single-link files, which two copies of one id share
	blocked := map[fileID]bool{}
	for i, s := range batch {
		sp := p.per[s.Key()]
		if sp.err != "" {
			continue
		}
		for _, cf := range prep[i].files {
			f, n := cf.f, cf.links
			if n <= 1 {
				if planned[f.path] {
					continue
				}
				planned[f.path] = true
				sp.files = append(sp.files, plannedFile{secretFile: f, id: cf.id, sessions: []string{s.ID}})
				continue
			}
			id, ok := cf.id, cf.idOK
			if !ok || uint64(len(owners[id])) < n {
				sp.skipped[SkipHardLinked]++
				if ok {
					sp.outside += int(n) - len(owners[id]) //nolint:gosec // a link count fits an int
					blocked[id] = true
				}
				continue
			}
			if claimed[id] {
				continue
			}
			claimed[id] = true
			sp.files = append(sp.files, plannedFile{secretFile: f, links: owners[id], id: id, sessions: ownerIDs[id]})
		}
	}
	p.findSharers(blocked, all)
	return p
}

// findSharers names the sessions outside the batch that own a link of one of
// the blocked files.
func (p *RedactPlan) findSharers(blocked map[fileID]bool, all []Session) {
	if len(blocked) == 0 {
		return
	}
	inBatch := map[string]bool{}
	for _, s := range p.batch {
		inBatch[s.ID] = true
	}
	with := map[string]bool{}
	shared := map[fileID]bool{}
	for _, s := range all {
		if inBatch[s.ID] || s.Live {
			continue // a live session cannot be selected, so it is not suggested
		}
		for _, f := range listSecretFiles(s) {
			if id, ok := fileIdentity(f.path); ok && blocked[id] {
				with[s.ID] = true
				shared[id] = true
			}
		}
	}
	p.SharedFiles = len(shared)
	for id := range with {
		p.SharedWith = append(p.SharedWith, id)
	}
	sort.Strings(p.SharedWith)
}

// Hint tells the user which unselected sessions hold links of skipped files;
// it names session ids only, and is empty when no file is shared that way.
func (p RedactPlan) Hint() string {
	if p.SharedFiles == 0 {
		return ""
	}
	ids := make([]string, len(p.SharedWith))
	for i, id := range p.SharedWith {
		ids[i] = id[:min(len(id), 8)]
	}
	return fmt.Sprintf("%d %s shared with sessions not selected; select them too to redact these files (%s)",
		p.SharedFiles, pluralWord(p.SharedFiles, "file is", "files are"), strings.Join(ids, ", "))
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func containsString(list []string, s string) bool {
	return slices.Contains(list, s)
}

// FileCount is the number of files Run processes, which is the number of
// Progress calls it makes.
func (p RedactPlan) FileCount() int {
	n := 0
	for _, sp := range p.per {
		n += len(sp.files)
	}
	return n
}

// Redact redacts one session alone; see RedactPlan.Run.
func Redact(ctx context.Context, claudeDir string, s Session, opt RedactOptions) RedactResult {
	return PlanRedact(claudeDir, []Session{s}, nil).Run(ctx, opt)[0]
}

// liveCache reads the live sessions at most once per second, so the check
// before each file stays cheap.
type liveCache struct {
	dir string
	at  time.Time
	set map[string]bool
	err error
}

func (c *liveCache) get() (map[string]bool, error) {
	if c.set == nil || time.Since(c.at) > time.Second {
		l, err := LiveCheck(c.dir)
		c.set, c.err, c.at = l.IDs, err, time.Now()
	}
	return c.set, c.err
}

// Run replaces the secrets of the enabled rules in the planned files with
// [REDACTED:<rule>] tokens and returns one result per session of the batch, in
// order. It refuses live sessions, touches only files secrets.RedactTarget can
// rewrite completely, and reports per file; a file that fails any check stays
// unchanged. Before each file it re-checks that its sessions are still not live
// and that it is still the planned file (identity and link count), and skips it
// otherwise. A file with several links is replaced under every link name and
// reported for the first session that lists it; its links stop sharing an
// inode. Once ctx is done the remaining files are left untouched and counted
// as SkipCancelled; the file being rewritten is finished or left as it was.
func (p RedactPlan) Run(ctx context.Context, opt RedactOptions) []RedactResult {
	var out []RedactResult
	var rewritten []string
	live := &liveCache{dir: p.claudeDir}
	cancelled := false
	for _, s := range p.batch {
		sp := p.per[s.Key()]
		res := RedactResult{ID: s.ID}
		if sp.err != "" {
			res.Err = sp.err
			out = append(out, res)
			continue
		}
		skipped := map[string]int{}
		maps.Copy(skipped, sp.skipped)
		res.OutsideLinks = sp.outside
		for _, f := range sp.files {
			if cancelled = cancelled || ctx.Err() != nil; cancelled {
				skipped[SkipCancelled]++
				continue
			}
			r, err := redactFileChecked(ctx, f, opt, live)
			switch {
			case errors.Is(err, secrets.ErrCancelled):
				skipped[SkipCancelled]++
				cancelled = true
			case errors.Is(err, ErrRecent):
				skipped[SkipRecent]++
			case errors.Is(err, errBecameLive):
				skipped[SkipLive]++
			case errors.Is(err, safeio.ErrNotRegular):
				skipped[SkipNotRegular]++
			case errors.Is(err, secrets.ErrChanged):
				skipped[SkipChanged]++
			case err != nil:
				res.Failed = append(res.Failed, RedactFileResult{File: f.rel, Err: ShortErr(err)})
			case r.Replaced > 0:
				res.Changed = append(res.Changed, RedactFileResult{File: f.rel, Values: r.Replaced, ByRule: r.ByRule})
			}
			if r.Warning != "" && !containsString(res.Warnings, r.Warning) {
				res.Warnings = append(res.Warnings, r.Warning)
			}
			if !opt.DryRun && (r.Replaced > 0 || err != nil && len(f.links) > 0) {
				rewritten = append(rewritten, f.path)
				rewritten = append(rewritten, f.links...)
			}
			res.Checked++
			if opt.Progress != nil {
				opt.Progress()
			}
		}
		if len(skipped) > 0 {
			res.Skipped = skipped
		}
		out = append(out, res)
	}
	if !opt.DryRun && len(rewritten) > 0 {
		forgetSecretEntries(opt.SecretsCache, rewritten)
		forgetIndexEntries(opt.IndexCache, rewritten)
	}
	return out
}

var errBecameLive = errors.New("a session of the file became live")

// redactFileChecked redacts one planned file after re-checking that none of
// its sessions became live since planning.
func redactFileChecked(ctx context.Context, f plannedFile, opt RedactOptions, live *liveCache) (secrets.RedactResult, error) {
	set, err := live.get()
	if err != nil {
		return secrets.RedactResult{}, errBecameLive
	}
	for _, id := range f.sessions {
		if set[id] {
			return secrets.RedactResult{}, errBecameLive
		}
	}
	if fileRecent(f.path) {
		return secrets.RedactResult{}, ErrRecent
	}
	return redactPlanned(ctx, f, opt)
}

// redactPlanned redacts one planned file; links, when set, are all the names
// of a hard-linked file, which are replaced one by one. The file must still
// have the identity recorded when it was planned.
func redactPlanned(ctx context.Context, f plannedFile, opt RedactOptions) (secrets.RedactResult, error) {
	t := secrets.Target{Path: f.path, JSONL: f.jsonl(), Want: f.id, Links: f.links}
	return secrets.RedactTarget(ctx, t, !opt.DryRun, opt.Rules)
}

// forgetSecretEntries drops the secrets cache entries of paths; the cache
// keys by size and mtime, which a rewrite that keeps both would not change.
func forgetSecretEntries(cacheFile string, paths []string) {
	if cacheFile == "" {
		return
	}
	markForgotten(cacheFile, paths)
	entries := loadSecretCache(cacheFile)
	for _, p := range paths {
		delete(entries, p)
	}
	// The key is looked up before the lock: it can wait for a running scan,
	// which needs the lock to save.
	keyID := installedKeyID(cacheFile)
	forgets.mu.Lock()
	saveSecretCacheAs(cacheFile, entries, keyID)
	forgets.mu.Unlock()
}

// forgetIndexEntries drops the index cache entries of paths.
func forgetIndexEntries(cacheFile string, paths []string) {
	if cacheFile == "" {
		return
	}
	markForgotten(cacheFile, paths)
	entries := loadCache(cacheFile)
	if entries == nil {
		return
	}
	for _, p := range paths {
		delete(entries, p)
	}
	forgets.mu.Lock()
	saveCache(cacheFile, entries)
	forgets.mu.Unlock()
}

// RedactRules lists the rule names in detector order.
func RedactRules() []string {
	out := make([]string, len(secrets.Rules))
	for i, r := range secrets.Rules {
		out[i] = r.Name
	}
	return out
}

// DefaultRedactRules is the rule set a redaction starts with: every rule but
// generic-assignment, whose false-positive rate is the highest.
func DefaultRedactRules() map[string]bool {
	on := map[string]bool{}
	for _, r := range secrets.Rules {
		on[r.Name] = r.Name != "generic-assignment"
	}
	return on
}

// SortedRules returns the names set in on, in detector order.
func SortedRules(on map[string]bool) []string {
	var out []string
	for _, n := range RedactRules() {
		if on[n] {
			out = append(out, n)
		}
	}
	return out
}

// SkippedCount is the number of files left out of the redaction.
func (r RedactResult) SkippedCount() int {
	n := 0
	for _, c := range r.Skipped {
		n += c
	}
	return n
}

// SkipText describes skipped files per reason, such as "2 hard-linked (3 links
// outside the selection), 1 resolves outside the session's own files"; outside
// is the number of links of the hard-linked files that are not in the batch. It
// names no file.
func SkipText(skipped map[string]int, outside int) string {
	var parts []string
	for _, reason := range []string{SkipHardLinked, SkipNotRegular, SkipOutsideOwned, SkipChanged, SkipLive, SkipRecent, SkipCancelled} {
		if n := skipped[reason]; n > 0 {
			part := fmt.Sprintf("%d %s", n, reason)
			if reason == SkipHardLinked && outside > 0 {
				part += fmt.Sprintf(" (%d %s outside the selection)", outside, pluralWord(outside, "link", "links"))
			}
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", ")
}
