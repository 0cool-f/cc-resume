package store

import (
	"os"
	"path/filepath"
	"testing"
)

// The Claude directory under a symlinked parent (macOS: /var -> /private/var)
// still contains paths that do not exist yet: both sides are resolved through
// the same longest existing prefix.
func TestContainmentUnderALinkedParent(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "var")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	dir := filepath.Join(link, "claude")
	if err := os.MkdirAll(filepath.Join(dir, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := "dddddddd-0000-4000-8000-000000000004"
	for _, p := range []string{
		filepath.Join(dir, "file-history", id), // parent does not exist
		filepath.Join(dir, "tasks", "session-dddddddd"),
		filepath.Join(dir, "projects", "p", id+".jsonl"),
	} {
		if err := checkSafe(dir, p, id, foldCase); err != nil {
			t.Errorf("rejected %s: %v", p, err)
		}
	}
	if err := checkSafe(dir, filepath.Join(real, "..", "elsewhere", id), id, foldCase); err == nil {
		t.Error("accepted a path outside")
	}
}
