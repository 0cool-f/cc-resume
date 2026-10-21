package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestPlatformPathFacts logs how this platform resolves the temporary
// directory, the input of every containment check in the tests; it fails when
// a path inside a resolved directory is not found inside it.
func TestPlatformPathFacts(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "file-history", "x")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	ev, everr := filepath.EvalSymlinks(dir)
	rd, _ := resolveDir(dir)
	pd, _ := resolveDir(filepath.Dir(sub))
	t.Logf("%s: TempDir=%s EvalSymlinks=%s (err %v) resolveDir=%s parent=%s roots=%v", runtime.GOOS, dir, ev, everr, rd, pd, containmentRoots(dir))
	if _, ok := strictlyInside(dir, sub, foldCase); !ok {
		t.Errorf("%s is not strictly inside %s", sub, dir)
	}
}
