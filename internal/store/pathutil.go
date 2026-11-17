package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// foldCase is true where the default file system ignores letter case (Windows
// and macOS); containment checks then compare paths case-insensitively.
var foldCase = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// relInside returns p relative to root when p lies strictly inside root; with
// fold the comparison ignores letter case, but the result keeps p's spelling.
func relInside(root, p string, fold bool) (string, bool) {
	root, p = filepath.Clean(root), filepath.Clean(p)
	if rel, err := filepath.Rel(root, p); err == nil && isDescendant(rel) {
		return rel, true
	}
	if !fold {
		return "", false
	}
	lr, lp := strings.ToLower(root), strings.ToLower(p)
	if len(lr) != len(root) || len(lp) != len(p) {
		return "", false
	}
	rel, err := filepath.Rel(lr, lp)
	if err != nil || !isDescendant(rel) {
		return "", false
	}
	return p[len(p)-len(rel):], true
}

func isDescendant(rel string) bool {
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// insideOrEqual reports whether p is root or lies below it.
func insideOrEqual(root, p string, fold bool) bool {
	root, p = filepath.Clean(root), filepath.Clean(p)
	if root == p || fold && strings.EqualFold(root, p) {
		return true
	}
	_, ok := relInside(root, p, fold)
	return ok
}

// sameName compares two path components, ignoring case when fold is set.
func sameName(a, b string, fold bool) bool {
	return a == b || fold && strings.EqualFold(a, b)
}

// resolveDir returns the absolute form of dir with symbolic links resolved in
// its longest existing prefix (resolveLoose), so a directory that does not
// exist yet is compared in the same terms as its resolved root: on macOS the
// temporary directory lives under the /var -> /private/var link.
func resolveDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return resolveLoose(abs), nil
}

// topLevelDirs are the directories of a Claude directory that may be symbolic
// links to another place; the resolved target of such a link counts as part of
// the Claude directory.
var topLevelDirs = []string{"projects", "file-history", "session-env", "tasks", "teams"}

// containmentRoots returns the resolved Claude directory followed by the
// resolved targets of those topLevelDirs that are symbolic links placed
// directly in it; a link anywhere deeper is never added.
func containmentRoots(claudeDir string) []string {
	rr, err := resolveDir(claudeDir)
	if err != nil {
		return nil
	}
	roots := []string{rr}
	for _, name := range topLevelDirs {
		l := filepath.Join(rr, name)
		if st, err := os.Lstat(l); err != nil || st.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if real, err := filepath.EvalSymlinks(l); err == nil {
			if st, err := os.Stat(real); err == nil && st.IsDir() {
				roots = append(roots, real)
			}
		}
	}
	return roots
}

// strictlyInside returns path relative to root when path lies strictly inside
// root both as written and after resolving symbolic links in the root and in
// the directory that holds path (containmentRoots decides what counts as
// inside); the final component itself is never resolved, because removing a
// link removes the link and not its target.
func strictlyInside(root, path string, fold bool) (string, bool) {
	r, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	p, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	rel, ok := relInside(r, p, fold)
	if !ok {
		return "", false
	}
	pd, err := resolveDir(filepath.Dir(p))
	if err != nil {
		return "", false
	}
	real := filepath.Join(pd, filepath.Base(p))
	for _, rr := range containmentRoots(r) {
		if _, ok := relInside(rr, real, fold); ok {
			return rel, true
		}
	}
	return "", false
}

// clearReadOnly makes a regular file, or every file and directory under a
// directory, writable; Windows refuses to delete read-only files. The changes
// go through an os.Root opened on the directory (the parent for a file), so a
// link never sends a chmod outside the tree.
func clearReadOnly(path string) {
	st, err := os.Lstat(path)
	if err != nil {
		return
	}
	if st.Mode().IsRegular() {
		root, err := os.OpenRoot(filepath.Dir(path))
		if err != nil {
			return
		}
		defer func() { _ = root.Close() }()
		_ = root.Chmod(filepath.Base(path), 0o666)
		return
	}
	if !st.IsDir() {
		return
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	_ = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.Type()&fs.ModeSymlink == 0 {
			perm := os.FileMode(0o666)
			if d.IsDir() {
				perm = 0o777
			}
			_ = root.Chmod(p, perm)
		}
		return nil
	})
}

// removeAll removes path and everything below it; on Windows a failure caused
// by read-only attributes is retried once after clearing them.
func removeAll(path string) error {
	err := os.RemoveAll(path)
	if err != nil && runtime.GOOS == "windows" {
		clearReadOnly(path)
		err = os.RemoveAll(path)
	}
	return err
}
