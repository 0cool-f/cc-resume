package store

import (
	"path/filepath"
	"runtime"
	"testing"
)

// absRoot is an absolute path on this OS built from parts: "/" + parts on
// Unix, "C:\" + parts on Windows, where a path without a volume is relative.
func absRoot(parts ...string) string {
	root := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

// skipIfCaseInsensitivePaths skips a test of case-sensitive path comparison
// where filepath itself compares paths case-insensitively (Windows).
func skipIfCaseInsensitivePaths(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("filepath.Rel ignores case on Windows")
	}
}
