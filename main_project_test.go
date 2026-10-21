package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cc-resume/internal/store"
)

// runCLI runs the program with args against a fresh flag set and cache
// directory, and returns what it printed and the error of run.
func runCLI(t *testing.T, cache string, args ...string) (string, error) {
	t.Helper()
	old, oldArgs, oldOut, oldLock := flag.CommandLine, os.Args, stdout, lockPath
	defer func() { flag.CommandLine, os.Args, stdout, lockPath = old, oldArgs, oldOut, oldLock }()
	flag.CommandLine = flag.NewFlagSet("cc-resume", flag.ContinueOnError)
	var buf bytes.Buffer
	stdout = &buf
	flag.CommandLine.SetOutput(&buf)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	os.Args = append([]string{"cc-resume"}, args...)
	err := run()
	return buf.String(), err
}

func TestProjectFlagPicksTheCopyOfAnAmbiguousID(t *testing.T) {
	dir, key := twinDir(t)
	out, err := runCLI(t, t.TempDir(), "--claude-dir", dir, "--delete", "--dry-run", cliSession)
	if err == nil || !strings.Contains(err.Error(), "--project <dir>") {
		t.Fatalf("ambiguity error = %v, output %q", err, out)
	}
	out, err = runCLI(t, t.TempDir(), "--claude-dir", dir, "--project", "-tmp-x", "--delete", "--dry-run", cliSession)
	if err != nil || !strings.Contains(out, "dry run") {
		t.Errorf("--project -tmp-x: err = %v, output %q", err, out)
	}
	single, _ := cliDir(t)
	out, err = runCLI(t, t.TempDir(), "--claude-dir", single, "--project", "/tmp/x", "--delete", "--dry-run", cliSession)
	if err != nil || !strings.Contains(out, "dry run") {
		t.Errorf("--project /tmp/x: err = %v, output %q", err, out)
	}
	if _, err := runCLI(t, t.TempDir(), "--claude-dir", dir, "--project", "-tmp-nowhere", "--delete", "--dry-run", cliSession); err == nil {
		t.Error("a project without the session matched")
	}
	if _, err := runCLI(t, t.TempDir(), "--claude-dir", dir, "--project", "-tmp-y", "--redact", "--yes", cliSession); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "projects", "-tmp-y", cliSession+".jsonl"))
	if strings.Contains(string(b), key) {
		t.Error("--project -tmp-y did not redact that copy")
	}
	b, _ = os.ReadFile(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl"))
	if !strings.Contains(string(b), key) {
		t.Error("the other copy was redacted")
	}
}

func TestDoubleDashLetsAScopedIDStartWithADash(t *testing.T) {
	dir, _ := twinDir(t)
	out, err := runCLI(t, t.TempDir(), "--claude-dir", dir, "--delete", "--dry-run", "--", "-tmp-x/"+cliSession)
	if err != nil || !strings.Contains(out, "dry run") || strings.Contains(out, "flag provided but not defined") {
		t.Errorf("err = %v, output %q", err, out)
	}
}

func TestDryRunAndNoCacheCreateNothing(t *testing.T) {
	dir, _ := cliDir(t)
	cache := t.TempDir()
	before := listTree(t, dir)
	if _, err := runCLI(t, cache, "--claude-dir", dir, "--no-cache", "--delete", "--dry-run", cliSession); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, cache, "--claude-dir", dir, "--no-cache", "--redact", "--dry-run", cliSession); err != nil {
		t.Fatal(err)
	}
	if got := listTree(t, dir); strings.Join(got, "\n") != strings.Join(before, "\n") {
		t.Errorf("a dry run changed the Claude directory:\n%v\n%v", before, got)
	}
	if ents, _ := os.ReadDir(cache); len(ents) != 0 {
		t.Errorf("--no-cache created %d entries in the cache directory", len(ents))
	}
}

func TestDeleteLocksInsideTheClaudeDirectory(t *testing.T) {
	dir, _ := cliDir(t)
	held, err := store.TryLock(store.LockPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if _, err := runCLI(t, t.TempDir(), "--claude-dir", dir, "--delete", "--yes", cliSession); !errors.Is(err, store.ErrLocked) {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl")); err != nil {
		t.Error("the session was deleted while another process held the lock")
	}
}

func TestDeleteReportsFreedBytes(t *testing.T) {
	dir, _ := cliDir(t)
	out, err := runCLI(t, t.TempDir(), "--claude-dir", dir, "--delete", "--yes", cliSession)
	if err != nil || !strings.Contains(out, "deleted "+cliSession+", freed ") {
		t.Errorf("err = %v, output %q", err, out)
	}
}

func listTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		rel, _ := filepath.Rel(root, p)
		out = append(out, rel)
		return nil
	})
	return out
}
