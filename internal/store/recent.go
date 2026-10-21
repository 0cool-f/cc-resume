package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// RecentWindow is how long the files of a session must have been untouched
// before it may be redacted or renamed (a delete only warns); the process that owns it may
// not be listed under sessions/. Zero disables the guard, and viewing is never
// refused.
var RecentWindow = 60 * time.Second

// ClockSkew is how far into the future a modification time may lie before it
// is taken for a wrong clock instead of a recent write: such a file does not
// make its session recent, and FutureTimestamps counts it.
const ClockSkew = 5 * time.Minute

// now is the clock of the recency guard.
var now = time.Now

// ErrRecent is returned for a session whose files changed within RecentWindow.
var ErrRecent = errors.New("modified less than a minute ago; try again shortly")

// recencyRoots lists the paths whose modification times the guard reads: the
// transcript and everything a delete of s may remove. The tasks and teams
// entries are included whatever the other sessions are, so the guard covers
// the superset of what any ownership decision can remove.
func recencyRoots(claudeDir string, s Session) []string {
	seen := map[string]bool{}
	var roots []string
	for _, p := range append([]string{s.JSONLPath}, ownedPaths(claudeDir, s, ownership{PrefixUnique: true})...) {
		if !seen[p] {
			seen[p] = true
			roots = append(roots, p)
		}
	}
	return roots
}

// RecentlyModified reports whether the transcript or any path s owns changed
// within RecentWindow; a modification time in the future (see ClockSkew) does
// not count.
func RecentlyModified(claudeDir string, s Session) bool {
	if RecentWindow <= 0 {
		return false
	}
	recent, _ := walkTimes(recencyRoots(claudeDir, s), true)
	return recent
}

// FutureTimestamps counts the files of s whose modification time lies more
// than ClockSkew in the future.
func FutureTimestamps(claudeDir string, s Session) int {
	_, n := walkTimes(recencyRoots(claudeDir, s), false)
	return n
}

// walkTimes walks the roots and reports whether a file changed within
// RecentWindow and how many have a modification time beyond ClockSkew ahead;
// with stopAtRecent it ends at the first recent file and the count is partial.
func walkTimes(roots []string, stopAtRecent bool) (recent bool, future int) {
	cut := now().Add(-RecentWindow)
	limit := now().Add(ClockSkew)
	for _, r := range roots {
		_ = filepath.WalkDir(r, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d == nil {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			switch mt := info.ModTime(); {
			case mt.After(limit):
				future++
			case mt.After(cut):
				recent = true
				if stopAtRecent {
					return filepath.SkipAll
				}
			}
			return nil
		})
		if recent && stopAtRecent {
			break
		}
	}
	return recent, future
}

// newestTime is the newest modification time under roots, ignoring times
// beyond ClockSkew ahead; the zero time when nothing exists.
func newestTime(roots []string) time.Time {
	var newest time.Time
	limit := now().Add(ClockSkew)
	for _, r := range roots {
		_ = filepath.WalkDir(r, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d == nil {
				return nil
			}
			if info, err := d.Info(); err == nil {
				if mt := info.ModTime(); mt.After(newest) && !mt.After(limit) {
					newest = mt
				}
			}
			return nil
		})
	}
	return newest
}

// fileRecent reports whether the file at path changed within RecentWindow; a
// modification time beyond ClockSkew ahead does not count.
func fileRecent(path string) bool {
	if RecentWindow <= 0 {
		return false
	}
	st, err := os.Lstat(path)
	if err != nil {
		return false
	}
	mt := st.ModTime()
	return mt.After(now().Add(-RecentWindow)) && !mt.After(now().Add(ClockSkew))
}

// RecentAge reports how long ago the newest file of s was modified when that
// lies within RecentWindow; a modification time beyond ClockSkew ahead does
// not count, and ok is false when the guard is off or nothing is recent.
func RecentAge(claudeDir string, s Session) (age time.Duration, ok bool) {
	if RecentWindow <= 0 {
		return 0, false
	}
	t := now()
	limit := t.Add(ClockSkew)
	newest := t.Add(-RecentWindow)
	for _, r := range recencyRoots(claudeDir, s) {
		_ = filepath.WalkDir(r, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d == nil {
				return nil
			}
			if info, err := d.Info(); err == nil {
				if mt := info.ModTime(); !mt.After(limit) && mt.After(newest) {
					newest, ok = mt, true
				}
			}
			return nil
		})
	}
	return max(t.Sub(newest), 0), ok
}
