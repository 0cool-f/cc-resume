package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"cc-resume/internal/safeio"
)

// RedactTempPrefix starts the name of every temporary file the redactor
// creates next to a file it rewrites; such a file holds a partly redacted copy
// and is abandoned when the process that made it died.
const RedactTempPrefix = ".cc-resume-redact-"

// IsRedactTempName reports whether name has the shape of a redaction temporary.
func IsRedactTempName(name string) bool {
	return strings.HasPrefix(name, RedactTempPrefix) && len(name) > len(RedactTempPrefix)
}

// eachRedactTemp calls fn with the path of every regular, non-symlink
// temporary file in the directories redaction writes to: the project
// directories, the subagents and tool-results directories of a session (the
// latter at any depth) and file-history/<id> at any depth. It lists only
// those directories, and only those that resolve inside the Claude directory
// (containmentRoots): a project directory linked to another place is never
// written by redaction, so nothing there is its temporary.
func eachRedactTemp(claudeDir string, fn func(path string)) {
	roots := containmentRoots(claudeDir)
	var scan func(dir string, deep bool)
	scan = func(dir string, deep bool) {
		if !resolvesInside(roots, dir) {
			return
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			p := filepath.Join(dir, e.Name())
			switch {
			case e.Type().IsRegular() && IsRedactTempName(e.Name()):
				fn(p)
			case deep && e.Type().IsDir():
				scan(p, true)
			}
		}
	}
	projects, _ := projectDirs(claudeDir)
	for _, pd := range projects {
		scan(pd, false)
		ents, err := os.ReadDir(pd)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if !e.Type().IsDir() {
				continue
			}
			sd := filepath.Join(pd, e.Name())
			scan(filepath.Join(sd, "subagents"), false)
			scan(filepath.Join(sd, "tool-results"), true)
		}
	}
	hist := filepath.Join(claudeDir, "file-history")
	ents, err := os.ReadDir(hist)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.Type().IsDir() {
			scan(filepath.Join(hist, e.Name()), true)
		}
	}
}

// resolvesInside reports whether dir, symbolic links resolved, lies inside
// one of roots; a path that cannot be resolved does not.
func resolvesInside(roots []string, dir string) bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	for _, r := range roots {
		if _, ok := relInside(r, real, foldCase); ok {
			return true
		}
	}
	return false
}

// RedactTemps lists the temporary files of interrupted redactions under
// claudeDir, sorted by path.
func RedactTemps(claudeDir string) []string {
	var out []string
	eachRedactTemp(claudeDir, func(p string) { out = append(out, p) })
	sort.Strings(out)
	return out
}

// SweepRedactTemps removes every temporary file of an interrupted redaction
// and returns how many it removed. Only a process that holds the write lock
// may call it: nobody else is redacting, so each such file is abandoned.
func SweepRedactTemps(claudeDir string) int {
	n := 0
	for _, p := range RedactTemps(claudeDir) {
		if safeio.IsRegular(p) && removeFile(p) == nil {
			n++
		}
	}
	return n
}

// Swept is the number of leftover redaction temporary files the lock removed
// when it was taken.
func (l *Lock) Swept() int {
	if l == nil {
		return 0
	}
	return l.swept
}

// sweepOnLock removes the leftovers of a killed redaction for the Claude
// directory that owns the lock file at path.
func sweepOnLock(path string) int {
	if filepath.Base(path) != lockName {
		return 0
	}
	return SweepRedactTemps(filepath.Dir(path))
}

// ProbeLock reports whether the write lock at path could be taken now: nil
// when it is free, ErrLocked while another process holds it. It takes the lock
// for an instant, creates no lock file and removes nothing: a missing lock file
// has no holder.
func ProbeLock(path string) error {
	if _, err := os.Lstat(path); path != "" && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	l, err := tryLock(path, false)
	l.Release()
	return err
}

// removeCounting removes path and returns the bytes of the files this call
// itself removed; existed is false when nothing was there, so two processes
// removing the same entry do not both claim its size.
func removeCounting(path string) (freed int64, existed bool, err error) {
	st, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, err
	}
	if !st.IsDir() {
		switch err := removeFile(path); {
		case err == nil:
			return st.Size(), true, nil
		case errors.Is(err, fs.ErrNotExist):
			return 0, false, nil
		default:
			return 0, true, err
		}
	}
	// The size is measured first and the tree is then removed only by
	// os.RemoveAll, which never follows a symbolic link, also one that replaced
	// a directory meanwhile; what is gone afterwards counts as freed.
	before := map[string]int64{}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, werr error) error {
		if werr == nil && d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				before[p] = info.Size()
			}
		}
		return nil
	})
	err = removeAll(path)
	for p, size := range before {
		if _, lerr := os.Lstat(p); errors.Is(lerr, fs.ErrNotExist) {
			freed += size
		}
	}
	return freed, true, err
}

// removeFile removes one file or empty directory; on Windows a failure caused
// by read-only attributes is retried once after clearing them.
func removeFile(path string) error {
	err := os.Remove(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && runtime.GOOS == "windows" {
		clearReadOnly(path)
		err = os.Remove(path)
	}
	return err
}
