package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"
)

func TestMain(m *testing.M) {
	store.RecentWindow = 0
	os.Exit(m.Run())
}

func TestListShowsOnlyMaskedTitles(t *testing.T) {
	dir, key := cliDir(t)
	out := captureStdout(t, func() { printList(scanDir(t, dir)) })
	if strings.Contains(out, key) || strings.Contains(out, key[4:]) {
		t.Errorf("--list shows the key: %q", out)
	}
	if !strings.Contains(out, "AKIA…") {
		t.Errorf("--list lost the masked title: %q", out)
	}
}

// twinDir is cliDir plus a copy of the session under a second project.
func twinDir(t *testing.T) (dir, key string) {
	t.Helper()
	dir, key = cliDir(t)
	b, _ := os.ReadFile(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl"))
	os.MkdirAll(filepath.Join(dir, "projects", "-tmp-y"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "projects", "-tmp-y", cliSession+".jsonl"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, key
}

func TestCLIRefusesAnAmbiguousIDAndAcceptsProjectSlashID(t *testing.T) {
	dir, key := twinDir(t)
	sessions := scanDir(t, dir)
	for name, run := range map[string]func(arg string) error{
		"delete": func(a string) error { return deleteCLI(t.Context(), dir, sessions, []string{a}, "", false, true) },
		"redact": func(a string) error {
			return redactCLI(t.Context(), dir, sessions, []string{a}, "", false, true, "", "")
		},
	} {
		err := run(cliSession)
		if err == nil || !strings.Contains(err.Error(), "-tmp-x") || !strings.Contains(err.Error(), "-tmp-y") || !strings.Contains(err.Error(), "<projectdir>/<id>") {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, e := os.Stat(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl")); e != nil {
			t.Fatalf("%s: an ambiguous id removed a copy", name)
		}
	}
	if err := redactCLI(t.Context(), dir, sessions, []string{"-tmp-x/" + cliSession}, "", false, true, "", ""); err != nil {
		t.Fatal(err)
	}
	if mainHolds(t, dir, key) {
		t.Error("the named copy still holds the key")
	}
	other, _ := os.ReadFile(filepath.Join(dir, "projects", "-tmp-y", cliSession+".jsonl"))
	if !strings.Contains(string(other), key) {
		t.Error("the other copy was redacted")
	}
	if err := deleteCLI(t.Context(), dir, sessions, []string{"-tmp-y/" + cliSession}, "", false, true); err != nil {
		t.Fatal(err)
	}
	if _, e := os.Stat(filepath.Join(dir, "projects", "-tmp-y", cliSession+".jsonl")); e == nil {
		t.Error("the named copy was not deleted")
	}
	if _, e := os.Stat(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl")); e != nil {
		t.Error("the other copy was deleted")
	}
}

func TestCLIDeleteWarnsAboutRecentlyModifiedSessionsButRedactRefuses(t *testing.T) {
	old := store.RecentWindow
	store.RecentWindow = time.Minute
	defer func() { store.RecentWindow = old }()
	dir, key := cliDir(t)
	path := filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl")
	os.Chtimes(path, time.Now().Add(-5*time.Second), time.Now().Add(-5*time.Second))
	s := scanDir(t, dir)
	if err := redactCLI(t.Context(), dir, s, []string{cliSession}, "", false, true, "", ""); err == nil || !strings.Contains(err.Error(), "modified less than a minute ago") {
		t.Errorf("redact err = %v", err)
	}
	if !mainHolds(t, dir, key) {
		t.Error("a recent session was rewritten")
	}
	var derr error
	dout := captureStdout(t, func() { derr = deleteCLI(t.Context(), dir, s, []string{cliSession}, "", false, true) })
	if derr != nil {
		t.Errorf("delete err = %v", derr)
	}
	if !strings.Contains(dout, "1 session was modified less than a minute ago; make sure no claude process is still using it") || !strings.Contains(dout, "modified ") {
		t.Errorf("delete output = %q", dout)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Error("a recent session was not deleted")
	}
	out := captureStdout(t, func() { printList(s) })
	if !strings.Contains(out, cliSession) {
		t.Error("--list must still show it")
	}
}

func TestClaudeDirFlag(t *testing.T) {
	if _, err := claudeDirFlag("", true); err == nil {
		t.Error("an empty --claude-dir must be refused")
	}
	rel, err := claudeDirFlag("some/dir", true)
	if err != nil || !filepath.IsAbs(rel) {
		t.Errorf("relative dir = %q, %v", rel, err)
	}
	if d, err := claudeDirFlag("", false); err != nil || !filepath.IsAbs(d) {
		t.Errorf("default = %q, %v", d, err)
	}
}

func TestExportDirInsideTheClaudeDirectoryIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := checkExportDir(dir, filepath.Join(dir, "projects")); err == nil || !strings.Contains(err.Error(), "export directory is inside the Claude directory") {
		t.Errorf("err = %v", err)
	}
	if err := checkExportDir(dir, t.TempDir()); err != nil {
		t.Errorf("outside dir refused: %v", err)
	}
	if err := checkExportDir(dir, ""); err != nil {
		t.Errorf("default refused: %v", err)
	}
}
