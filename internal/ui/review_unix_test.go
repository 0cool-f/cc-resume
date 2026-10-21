//go:build !windows

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrphansTabShowsTheScanError(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	dir := copyFixtures(t)
	h := newHarness(t, dir, 140, 40)
	proj := filepath.Join(dir, "projects")
	os.Chmod(proj, 0)
	defer os.Chmod(proj, 0o755)
	h.press("3")
	if !strings.Contains(h.screen(), "cannot read projects/: orphans not computed") {
		t.Errorf("the Orphans tab does not show the error:\n%s", h.screen())
	}
	if len(h.model().orph.items) != 0 {
		t.Error("orphans were listed")
	}
}
