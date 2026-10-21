package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestRenameAppendsRecord(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("hello"))
	before, _ := os.ReadFile(path)
	s := scan(t, dir)[idParent]
	if err := Rename(dir, s, "  My   new\ttitle "); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	want := `{"type":"custom-title","customTitle":"My new title","sessionId":"` + idParent + `"}` + "\n"
	if string(after) != string(before)+want {
		t.Errorf("file tail = %q", strings.TrimPrefix(string(after), string(before)))
	}
	if got := scan(t, dir)[idParent].Title; got != "My new title" {
		t.Errorf("title after rescan = %q", got)
	}
}

func TestRenameMissingTrailingNewline(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("hello"))
	b, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.TrimRight(string(b), "\n")), 0o644)
	s := scan(t, dir)[idParent]
	if err := Rename(dir, s, `a "quoted" <t> & title`); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimRight(string(after), "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[1], `{"type":"custom-title"`) {
		t.Fatalf("lines = %q", lines)
	}
	var rec struct{ CustomTitle string }
	if err := json.Unmarshal([]byte(lines[1]), &rec); err != nil || rec.CustomTitle != `a "quoted" <t> & title` {
		t.Errorf("record = %q (%v)", lines[1], err)
	}
	if !strings.HasSuffix(string(after), "\n") {
		t.Error("appended record is not newline-terminated")
	}
}

func TestRenameRewritesTitleFile(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("hello"))
	sessDir := filepath.Join(filepath.Dir(path), idParent)
	os.MkdirAll(sessDir, 0o755)
	file := filepath.Join(sessDir, "custom-title.json")
	os.WriteFile(file, []byte(`{"customTitle":"old","extra":{"k":[1,2]}}`), 0o600)
	s := scan(t, dir)[idParent]
	if s.Title != "old" {
		t.Fatalf("title file not honored: %q", s.Title)
	}
	if err := Rename(dir, s, "fresh"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	var got map[string]json.RawMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if string(got["customTitle"]) != `"fresh"` || string(got["extra"]) != `{"k":[1,2]}` {
		t.Errorf("title file = %s", b)
	}
	if st, _ := os.Stat(file); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no permission bits
		t.Errorf("mode = %v", st.Mode())
	}
	if _, err := os.Stat(file + ".tmp"); err == nil {
		t.Error("temporary file left behind")
	}
	if got := scan(t, dir)[idParent].Title; got != "fresh" {
		t.Errorf("title = %q", got)
	}
}

func TestRenameNoTitleFileCreatesNone(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("hello"))
	if err := Rename(dir, scan(t, dir)[idParent], "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), idParent, "custom-title.json")); err == nil {
		t.Error("custom-title.json created")
	}
}

func TestRenameRefusesLive(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("hello"))
	before, _ := os.ReadFile(path)
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	live := `{"sessionId":"` + idParent + `","pid":` + strconv.Itoa(os.Getpid()) + `}`
	os.WriteFile(filepath.Join(dir, "sessions", "1.json"), []byte(live), 0o644)
	s := scan(t, dir)[idParent]
	if !s.Live {
		t.Fatal("session not live")
	}
	if err := Rename(dir, s, "x"); err != ErrLive {
		t.Errorf("err = %v", err)
	}
	// a stale Live flag is re-checked against sessions/
	s.Live = false
	if err := Rename(dir, s, "x"); err != ErrLive {
		t.Errorf("stale flag: err = %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Error("live session modified")
	}
}

func TestRenameEmptyTitle(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("hello"))
	if err := Rename(dir, scan(t, dir)[idParent], " \t "); err == nil {
		t.Error("empty title accepted")
	}
}

func TestRefreshKeepsState(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("hello"))
	s := scan(t, dir)[idParent]
	s.Secrets = 3
	if err := Rename(dir, s, "renamed"); err != nil {
		t.Fatal(err)
	}
	n, err := Refresh(dir, s, nil)
	if err != nil || n.Title != "renamed" || n.Secrets != 3 || n.Bytes <= s.Bytes {
		t.Errorf("refreshed = %+v (%v)", n, err)
	}
}
