package store

import (
	"fmt"
	"os"
	"path/filepath"

	"cc-resume/internal/safeio"
)

// regularFileInside returns nil when path is a regular file (not a symlink)
// whose symlink-resolved path lies inside one of roots, which are themselves
// resolved. With refuseLinks a file that has other hard links is refused too.
func regularFileInside(roots []string, path string, refuseLinks bool) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if !within(roots, real) {
		return fmt.Errorf("%s resolves outside the files it may touch", filepath.Base(path))
	}
	if refuseLinks && linkCount(path) > 1 {
		return fmt.Errorf("%s has other hard links", filepath.Base(path))
	}
	return nil
}

// resolvedRoots returns the symlink-resolved form of each existing path in
// paths; a path that is itself a symlink is dropped, because what lies below
// it is not owned by the name it is reached through.
func resolvedRoots(paths ...string) []string {
	var out []string
	for _, p := range paths {
		st, err := os.Lstat(p)
		if err != nil || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			out = append(out, real)
		}
	}
	return out
}

// Size limits of the files read whole: small JSON files (sessions, subagent
// metadata, team configs, the title file) and memory files with their index.
const (
	maxSmallJSON  = 1 << 20
	maxMemoryFile = 4 << 20
	maxCacheFile  = 512 << 20
)

// readRegular reads a regular, non-symlink file of at most max bytes; a FIFO,
// a device or a larger file is an error.
func readRegular(path string, max int64) ([]byte, error) {
	return safeio.ReadRegularLimited(path, max)
}
