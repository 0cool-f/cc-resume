package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"cc-resume/internal/safeio"
	"cc-resume/internal/secrets"
)

const secretsCacheVersion = 7

// SecretWhere is one file of a session in which a secret value occurs.
type SecretWhere struct {
	File  string // path relative to the session: "" for the main transcript
	Line  int
	UUID  string
	Count int
}

// SecretFinding is one distinct secret value of a session; it carries the
// masked form and the hash, never the value.
type SecretFinding struct {
	Rule   string
	Masked string
	Hash   string
	Count  int
	Where  []SecretWhere
}

// InMain reports whether the value occurs in the main transcript.
func (f SecretFinding) InMain() bool {
	for _, w := range f.Where {
		if w.File == "" {
			return true
		}
	}
	return false
}

// SecretFileCount is the number of secret occurrences per rule in one file of
// a session.
type SecretFileCount struct {
	File  string // path relative to the session, as in SecretWhere
	Rules map[string]int
}

// SecretReport is the scan result of one session.
type SecretReport struct {
	Findings []SecretFinding
	Files    []SecretFileCount // files holding findings, in scan order
	Total    int               // occurrences of all findings
	// TooLarge counts the lines left unscanned because they exceed the line
	// size limit.
	TooLarge int
	// Unscanned counts the files that could not be scanned: unreadable or
	// over the size limit.
	Unscanned int
}

// RuleCount is the number of distinct findings of one rule.
type RuleCount struct {
	Rule  string
	Count int
}

// RuleCounts lists the rules with findings, most findings first.
func (r SecretReport) RuleCounts() []RuleCount {
	idx := map[string]int{}
	var out []RuleCount
	for _, f := range r.Findings {
		i, ok := idx[f.Rule]
		if !ok {
			i = len(out)
			idx[f.Rule] = i
			out = append(out, RuleCount{Rule: f.Rule})
		}
		out[i].Count++
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Count > out[b].Count })
	return out
}

// WhereLabel describes a session-relative file for display.
func WhereLabel(file string) string {
	switch {
	case file == "":
		return "main"
	case strings.HasPrefix(file, "subagents/"):
		return "subagent " + strings.TrimSuffix(strings.TrimPrefix(file, "subagents/"), ".jsonl")
	case strings.HasPrefix(file, "tool-results/"):
		return "tool-result " + strings.TrimPrefix(file, "tool-results/")
	}
	return file
}

type secretFile struct {
	rel  string
	path string
	text bool // scanned as plain text even if the name ends in .jsonl
}

// jsonl reports whether the file is scanned as a jsonl transcript.
func (f secretFile) jsonl() bool { return !f.text && strings.HasSuffix(f.path, ".jsonl") }

// historyPrefix labels the files of file-history/<id>/ in SecretWhere.File.
const historyPrefix = "file-history/"

// claudeDirOf is the Claude directory a session lives in:
// <claude dir>/projects/<project dir>/<id>.jsonl.
func claudeDirOf(s Session) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(s.JSONLPath)))
}

// Reasons a file of a session is left out of a scan or a redaction.
const (
	SkipOutsideOwned = "resolves outside the session's own files"
	SkipNotRegular   = "not a regular file (symlink)"
	SkipHardLinked   = "hard-linked"
	// SkipChanged is a file that is no longer the planned one when it is
	// written, SkipLive one whose session became live after planning, and
	// SkipCancelled one the redaction did not reach because it was cancelled.
	SkipChanged   = "changed since planning"
	SkipLive      = "belongs to a session that became live"
	SkipCancelled = "not processed (cancelled)"
	// SkipRecent is a file modified within RecentWindow at write time.
	SkipRecent = "modified less than a minute ago"
)

// secretFiles lists the files of a session that the scan reads: the main
// jsonl, the subagent jsonls, the tool-result files and the file-history
// snapshots. A file is listed only when it resolves, symlinks followed, inside
// a directory the session itself owns, so a symlinked subdirectory never
// attributes another session's files to it.
func secretFiles(s Session) []secretFile {
	files, _ := checkedSecretFiles(s)
	return files
}

// checkedSecretFiles is secretFiles plus the number of files left out per
// reason.
func checkedSecretFiles(s Session) ([]secretFile, map[string]int) {
	roots := resolvedRoots(ownedPaths(claudeDirOf(s), s, ownership{})...)
	var out []secretFile
	var skipped map[string]int
	for i, f := range listSecretFiles(s) {
		if i > 0 {
			if real, err := filepath.EvalSymlinks(f.path); err != nil || !within(roots, real) {
				if skipped == nil {
					skipped = map[string]int{}
				}
				skipped[SkipOutsideOwned]++
				continue
			}
		}
		out = append(out, f)
	}
	return out, skipped
}

// listSecretFiles lists the candidates, the main transcript first.
func listSecretFiles(s Session) []secretFile {
	files := []secretFile{{rel: "", path: s.JSONLPath}}
	sessDir := filepath.Join(filepath.Dir(s.JSONLPath), s.ID)
	subs := matchingPaths(filepath.Join(sessDir, "subagents"), "*.jsonl")
	sort.Strings(subs)
	for _, p := range subs {
		if safeio.IsRegular(p) {
			files = append(files, secretFile{rel: "subagents/" + filepath.Base(p), path: p})
		}
	}
	walk := func(root, base, prefix string, text bool) {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				rel, _ := filepath.Rel(base, p)
				files = append(files, secretFile{rel: prefix + filepath.ToSlash(rel), path: p, text: text})
			}
			return nil
		})
	}
	trDir := filepath.Join(sessDir, "tool-results")
	walk(trDir, trDir, "tool-results/", false)
	histDir := filepath.Join(claudeDirOf(s), "file-history", s.ID)
	walk(histDir, histDir, historyPrefix, true)
	return files
}

type secretCacheEntry struct {
	Size     int64             `json:"size"`
	ModTime  time.Time         `json:"mtime"`
	Findings []secrets.Finding `json:"findings"`
	TooLarge int               `json:"tooLarge,omitempty"`
	// Unscanned marks a file over the size limit, a result fixed by its size
	// and modification time.
	Unscanned bool `json:"unscanned,omitempty"`
}

type secretCacheFile struct {
	Version int `json:"version"`
	// KeyID identifies the hash key of the entries; Rules is secrets.RuleSetID,
	// because the rule names and masks of the findings follow the rule set.
	KeyID   string                      `json:"keyId"`
	Rules   string                      `json:"rules"`
	Entries map[string]secretCacheEntry `json:"entries"`
}

// DefaultSecretsCacheFile returns secrets.json in the per-user cache directory.
func DefaultSecretsCacheFile() string { return cachePath("secrets.json") }

func loadSecretCache(path string) map[string]secretCacheEntry {
	out := map[string]secretCacheEntry{}
	if path == "" {
		return out
	}
	id := useHashKey(path)
	if id == "" {
		return out
	}
	b, err := readRegular(path, maxCacheFile)
	if err != nil {
		return out
	}
	var c secretCacheFile
	if json.Unmarshal(b, &c) != nil || c.Version != secretsCacheVersion || c.KeyID != id || c.Rules != secrets.RuleSetID() || c.Entries == nil {
		return out
	}
	return c.Entries
}

// saveSecretCache is saveSecretCacheAs under the key installed for path.
func saveSecretCache(path string, entries map[string]secretCacheEntry) {
	if path == "" {
		return
	}
	saveSecretCacheAs(path, entries, installedKeyID(path))
}

// saveSecretCacheAs writes the entries labelled with keyID, the key they were
// hashed under. It writes nothing when the key file now holds another key or
// none, because the entries would be labelled with a key that did not make
// them.
func saveSecretCacheAs(path string, entries map[string]secretCacheEntry, keyID string) {
	if path == "" || keyID == "" || keyFileID(path) != keyID {
		return
	}
	b, err := json.Marshal(secretCacheFile{Version: secretsCacheVersion, KeyID: keyID, Rules: secrets.RuleSetID(), Entries: entries})
	if err != nil || ensurePrivateDir(filepath.Dir(path)) != nil {
		return
	}
	_ = writeCacheFile(path, b, 0o600)
}

// SecretOptions controls ScanSecrets.
type SecretOptions struct {
	CacheFile string // empty disables the cache
	// Merge keeps the cache entries of files outside the scanned sessions; a
	// scan of the whole list leaves it off so stale entries are dropped.
	Merge   bool
	Workers int // <= 0 picks three quarters of the CPUs, leaving room for the interface
}

// SecretEvent reports the result of one session; Done counts the sessions
// finished so far, this one included.
type SecretEvent struct {
	ID          string
	Key         string // project directory and id, see Session.Key
	Report      SecretReport
	Done, Total int
}

// maxWhere bounds the locations kept per finding.
const maxWhere = 8

// ScanSecrets scans every session with a bounded worker pool and calls emit
// once per session as it finishes, newest sessions first. emit may be called
// from several goroutines; per-file results are cached by path, mtime and
// size. Once ctx is done no further file is started; the sessions already
// reported stay in the cache, which is saved merged with the old entries so
// nothing scanned before is lost.
func ScanSecrets(ctx context.Context, sessions []Session, opt SecretOptions, emit func(SecretEvent)) {
	workers := opt.Workers
	if workers <= 0 {
		workers = max(runtime.NumCPU()*3/4, 1)
	}
	keyID := ""
	// Every scan pins the hash key, so one scan hashes all its values under
	// one key even while scans for other cache directories start.
	keyID, unpin := pinHashKey(opt.CacheFile)
	defer unpin()
	since := forgetMark()
	old := loadSecretCache(opt.CacheFile)
	var mu sync.Mutex
	fresh := map[string]secretCacheEntry{}
	done := 0
	scanned := 0

	// Files, not sessions, are the unit of work, so one large session is
	// spread over every worker; a session is reported once its last file is
	// done, in the order its files finish being collected.
	type sessionJob struct {
		s       Session
		files   []secretFile
		results []fileResult
		left    int
	}
	type fileJob struct {
		sj *sessionJob
		i  int
	}
	finish := func(sj *sessionJob) {
		rep, entries := aggregate(sj.files, sj.results)
		mu.Lock()
		maps.Copy(fresh, entries)
		done++
		scanned++
		ev := SecretEvent{ID: sj.s.ID, Key: sj.s.Key(), Report: rep, Done: done, Total: len(sessions)}
		if scanned%25 == 0 {
			saveScanSecretCache(opt.CacheFile, since, mergeEntries(old, fresh), keyID)
		}
		mu.Unlock()
		emit(ev)
	}
	jobs := make(chan fileJob, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for j := range jobs {
				j.sj.results[j.i] = scanFile(j.sj.files[j.i], old)
				mu.Lock()
				j.sj.left--
				last := j.sj.left == 0
				mu.Unlock()
				if last {
					finish(j.sj)
				}
			}
		})
	}
queue:
	for _, s := range sessions {
		files := secretFiles(s)
		sj := &sessionJob{s: s, files: files, results: make([]fileResult, len(files)), left: len(files)}
		if len(files) == 0 {
			finish(sj)
			continue
		}
		for i := range files {
			// A session whose files are only partly queued is never reported,
			// because its count of files left does not reach zero.
			select {
			case jobs <- fileJob{sj, i}:
			case <-ctx.Done():
				break queue
			}
		}
	}
	close(jobs)
	wg.Wait()
	if opt.Merge || ctx.Err() != nil {
		fresh = mergeEntries(old, fresh)
	}
	saveScanSecretCache(opt.CacheFile, since, fresh, keyID)
}

// mergeEntries is the cache content to persist mid-scan: finished results
// plus the old entries not yet revisited.
func mergeEntries(old, fresh map[string]secretCacheEntry) map[string]secretCacheEntry {
	out := make(map[string]secretCacheEntry, len(old)+len(fresh))
	maps.Copy(out, old)
	maps.Copy(out, fresh)
	return out
}

// fileResult is the cache entry of one scanned file; ok is false when the
// file is gone or no longer regular, and failed when it could not be read,
// which is reported but never cached so the next scan retries it.
type fileResult struct {
	entry  secretCacheEntry
	ok     bool
	failed bool
}

// scanFile scans one file unless the cache holds it with the same size and
// modification time.
func scanFile(f secretFile, cache map[string]secretCacheEntry) fileResult {
	st, err := safeio.StatRegular(f.path)
	if err != nil {
		return fileResult{}
	}
	if e, ok := cache[f.path]; ok && e.Size == st.Size() && e.ModTime.Equal(st.ModTime()) {
		return fileResult{entry: e, ok: true}
	}
	var fs []secrets.Finding
	large := 0
	if f.jsonl() {
		fs, large, err = secrets.ScanJSONLCounted(f.path)
	} else {
		fs, err = secrets.ScanText(f.path)
	}
	e := secretCacheEntry{Size: st.Size(), ModTime: st.ModTime(), Findings: fs, TooLarge: large}
	switch {
	case errors.Is(err, secrets.ErrTooLarge):
		e.Unscanned = true
	case errors.Is(err, os.ErrNotExist):
		return fileResult{}
	case err != nil:
		return fileResult{ok: true, failed: true}
	}
	return fileResult{entry: e, ok: true}
}

// aggregate builds the session report from the results of its files, in file
// order, so the report does not depend on which file finished first.
func aggregate(list []secretFile, results []fileResult) (SecretReport, map[string]secretCacheEntry) {
	entries := map[string]secretCacheEntry{}
	byKey := map[string]*SecretFinding{}
	var order []*SecretFinding
	var files []SecretFileCount
	tooLarge, unscanned := 0, 0
	for i, f := range list {
		if !results[i].ok {
			continue
		}
		if results[i].failed {
			unscanned++
			continue
		}
		e := results[i].entry
		entries[f.path] = e
		tooLarge += e.TooLarge
		if e.Unscanned {
			unscanned++
		}
		if len(e.Findings) > 0 {
			fc := SecretFileCount{File: f.rel, Rules: map[string]int{}}
			for _, ff := range e.Findings {
				fc.Rules[ff.Rule] += ff.Count
			}
			files = append(files, fc)
		}
		for _, ff := range e.Findings {
			k := ff.Rule + "|" + ff.Hash
			sf := byKey[k]
			if sf == nil {
				sf = &SecretFinding{Rule: ff.Rule, Masked: ff.Masked, Hash: ff.Hash}
				byKey[k] = sf
				order = append(order, sf)
			}
			sf.Count += ff.Count
			if len(sf.Where) < maxWhere {
				sf.Where = append(sf.Where, SecretWhere{File: f.rel, Line: ff.Line, UUID: ff.UUID, Count: ff.Count})
			}
		}
	}
	rep := SecretReport{Files: files, TooLarge: tooLarge, Unscanned: unscanned}
	for _, sf := range order {
		rep.Findings = append(rep.Findings, *sf)
		rep.Total += sf.Count
	}
	sort.SliceStable(rep.Findings, func(a, b int) bool { return rep.Findings[a].Count > rep.Findings[b].Count })
	return rep, entries
}
