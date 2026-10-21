package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// DefaultClaudeDir returns the Claude Code data directory: $CLAUDE_CONFIG_DIR
// when set, else .claude in the home directory. The result is always absolute;
// a missing home directory is an error.
func DefaultClaudeDir() (string, error) {
	return claudeDirFrom(os.Getenv, os.UserHomeDir)
}

func claudeDirFrom(getenv func(string) string, home func() (string, error)) (string, error) {
	if d := getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return NormalizeClaudeDir(d, home)
	}
	h, err := absHome(home)
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".claude"), nil
}

func absHome(home func() (string, error)) (string, error) {
	h, err := home()
	if err != nil || h == "" || !filepath.IsAbs(h) {
		return "", errors.New("cannot determine the home directory; pass --claude-dir")
	}
	return h, nil
}

// NormalizeClaudeDir validates a user-given Claude directory: it refuses the
// empty string, expands a leading ~ with the home directory and makes a
// relative path absolute.
func NormalizeClaudeDir(dir string, home func() (string, error)) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("the Claude directory is empty; pass a directory")
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~`+string(filepath.Separator)) {
		h, err := absHome(home)
		if err != nil {
			return "", err
		}
		dir = filepath.Join(h, dir[1:])
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return abs, nil
}

// PathInside reports whether p is root or lies below it, with symbolic links
// resolved and, where the file system ignores case, letters compared folded.
func PathInside(root, p string) bool { return pathInside(root, p, foldCase) }

func pathInside(root, p string, fold bool) bool {
	return insideOrEqual(resolveLoose(root), resolveLoose(p), fold)
}

// resolveLoose is the absolute form of p with symbolic links resolved in its
// longest existing prefix; the part that does not exist yet is appended as is.
func resolveLoose(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	cur, rest := abs, ""
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// cachePath returns name inside the per-user cache directory of the platform
// (XDG_CACHE_HOME or ~/.cache, ~/Library/Caches, %LocalAppData%), or "" when
// there is none.
func cachePath(name string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "cc-resume", name)
}
