//go:build !windows

package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
}

func TestScanOrphansRefusesUnreadableProjects(t *testing.T) {
	skipIfRoot(t)
	dir, hist := orphanFixture(t)
	proj := filepath.Join(dir, "projects")
	os.Chmod(proj, 0)
	defer os.Chmod(proj, 0o755)
	list, err := ScanOrphans(dir)
	if err == nil || !strings.Contains(err.Error(), "cannot read projects/: orphans not computed") || len(list) != 0 {
		t.Fatalf("list=%v err=%v", list, err)
	}
	if _, e := os.Lstat(hist); e != nil {
		t.Error("history vanished")
	}
}

func TestScanOrphansRefusesUnreadableProjectDirectory(t *testing.T) {
	skipIfRoot(t)
	dir, _ := orphanFixture(t)
	p := filepath.Join(dir, "projects", "-p")
	os.Chmod(p, 0)
	defer os.Chmod(p, 0o755)
	if list, err := ScanOrphans(dir); err == nil || len(list) != 0 {
		t.Fatalf("list=%v err=%v", list, err)
	}
}

func TestDeleteOrphansRefusesUnreadableProjects(t *testing.T) {
	skipIfRoot(t)
	dir, hist := orphanFixture(t)
	proj := filepath.Join(dir, "projects")
	os.Chmod(proj, 0)
	defer os.Chmod(proj, 0o755)
	o := Orphan{Kind: OrphanFileHistory, Path: hist, Name: idLive}
	removed, _, err := DeleteOrphans(dir, []Orphan{o})
	if err == nil || len(removed) != 0 {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if _, e := os.Lstat(hist); e != nil {
		t.Error("the history of a live session was removed")
	}
}
