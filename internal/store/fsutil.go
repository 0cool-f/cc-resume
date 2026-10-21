package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Directory listings walk os.ReadDir instead of filepath.Glob, because the
// Claude directory may contain glob metacharacters ([ ] * ?) that a pattern
// would interpret.

// childPaths lists the entries of dir by full path; a missing directory is
// empty, any other read failure is returned.
func childPaths(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(ents))
	for _, e := range ents {
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out, nil
}

// matchingPaths lists the entries of dir whose name matches the glob pattern
// (which applies to the name only), ignoring read failures.
func matchingPaths(dir, pattern string) []string {
	var out []string
	names, _ := childPaths(dir)
	for _, p := range names {
		if ok, _ := filepath.Match(pattern, filepath.Base(p)); ok {
			out = append(out, p)
		}
	}
	return out
}

// projectDirs lists the directories directly under claudeDir/projects, a
// symlink to a directory included. A missing projects/ is empty; any other
// failure to read it is returned, and so is a projects/ that is a symlink to
// nothing (an unmounted disk). A symlink below it whose target cannot be
// reached is not listed; projectDirsCounted counts it.
func projectDirs(claudeDir string) ([]string, error) {
	out, _, err := projectDirsCounted(claudeDir)
	return out, err
}

// projectDirsCounted is projectDirs that also counts the entries that may be
// project directories but cannot be reached: symlinks whose target is missing
// or unreadable. Sessions may hide behind them, so callers treat them as
// unreadable directories, never as empty ones.
func projectDirsCounted(claudeDir string) (out []string, unreachable int, err error) {
	root := filepath.Join(claudeDir, "projects")
	all, err := childPaths(root)
	if err != nil {
		return nil, 0, err
	}
	if all == nil {
		if st, lerr := os.Lstat(root); lerr == nil && st.Mode()&os.ModeSymlink != 0 {
			if _, serr := os.Stat(root); serr != nil {
				return nil, 0, fmt.Errorf("projects/ is a symbolic link that cannot be followed: %w", serr)
			}
		}
	}
	for _, p := range all {
		st, serr := os.Stat(p)
		switch {
		case serr == nil && st.IsDir():
			out = append(out, p)
		case serr != nil:
			if lst, lerr := os.Lstat(p); lerr == nil && lst.Mode()&os.ModeSymlink != 0 {
				unreachable++
			}
		}
	}
	return out, unreachable, nil
}

// transcriptsIn lists the *.jsonl entries of the project directories; the
// error is the first directory that could not be read, and the list holds
// what was readable.
func transcriptsIn(dirs []string) ([]string, error) {
	var out []string
	var first error
	for _, d := range dirs {
		ents, err := os.ReadDir(d)
		if err != nil && first == nil {
			first = err
		}
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), ".jsonl") {
				out = append(out, filepath.Join(d, e.Name()))
			}
		}
	}
	return out, first
}

// transcriptPaths lists every projects/*/*.jsonl; the list is whatever could
// be read and the error says that something could not.
func transcriptPaths(claudeDir string) ([]string, error) {
	files, _, err := transcriptListing(claudeDir)
	return files, err
}

// transcriptListing is transcriptPaths that also counts the project
// directories that could not be listed or reached; the error is set whenever
// that count is not zero.
func transcriptListing(claudeDir string) (files []string, unreadable int, err error) {
	dirs, unreachable, err := projectDirsCounted(claudeDir)
	if err != nil {
		return nil, 0, err
	}
	files, unreadable, err = transcriptsInCounted(dirs)
	if unreachable > 0 {
		unreadable += unreachable
		if err == nil {
			err = fmt.Errorf("%d project %s cannot be reached", unreachable, pluralWord(unreachable, "directory link", "directory links"))
		}
	}
	return files, unreadable, err
}

// transcriptsInCounted is transcriptsIn that also counts the directories that
// could not be listed.
func transcriptsInCounted(dirs []string) (files []string, unreadable int, err error) {
	for _, d := range dirs {
		f, derr := transcriptsIn([]string{d})
		files = append(files, f...)
		if derr != nil {
			unreadable++
			if err == nil {
				err = derr
			}
		}
	}
	return files, unreadable, err
}
