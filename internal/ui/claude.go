package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// claudeBinEnv is the environment variable that names the claude executable.
const claudeBinEnv = "CLAUDE_BIN"

// errNoClaude is the resume refusal when no claude executable is configured
// and none is in PATH.
const errNoClaude = "cannot resume: claude not found in PATH (set --claude-bin or CLAUDE_BIN)"

// defaultPathExt is the Windows executable extension list when %PATHEXT% is unset.
const defaultPathExt = ".COM;.EXE;.BAT;.CMD"

// claudeBin resolves the claude executable: Config.ClaudeBin (--claude-bin),
// then $CLAUDE_BIN, then claude in PATH (which honours PATHEXT on Windows). A
// configured path must name an executable file; it is never searched for
// elsewhere.
func (m *Model) claudeBin() (string, error) {
	path, source := m.cfg.ClaudeBin, "--claude-bin"
	if path == "" {
		path, source = m.getenv(claudeBinEnv), claudeBinEnv
	}
	if path != "" {
		bin, ok := resolveExecutable(m.goos(), path, m.getenv("PATHEXT"))
		if !ok {
			return "", errors.New("cannot resume: " + source + " does not point to an executable")
		}
		return bin, nil
	}
	bin, err := m.lookPath("claude")
	if err != nil {
		return "", errors.New(errNoClaude)
	}
	return bin, nil
}

// resolveExecutable returns the file a configured path names. Elsewhere than
// Windows it must exist, not be a directory and carry an execute permission
// bit. On Windows, which has no such bits, it must have an extension listed in
// pathext, which is appended when the path has none that matches.
func resolveExecutable(goos, path, pathext string) (string, bool) {
	if goos != "windows" {
		st, err := os.Stat(path)
		return path, err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0
	}
	if pathext == "" {
		pathext = defaultPathExt
	}
	exts := strings.Split(strings.ToLower(pathext), ";")
	isFile := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext != "" && slices.Contains(exts, ext) && isFile(path) {
		return path, true
	}
	for _, e := range exts {
		if e != "" && isFile(path+e) {
			return path + e, true
		}
	}
	return "", false
}
