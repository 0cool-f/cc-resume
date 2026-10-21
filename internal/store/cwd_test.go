package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEncodeProjectDir(t *testing.T) {
	cases := map[string]string{
		"/home/me":               "-home-me",
		"/home/me/log GP":        "-home-me-log-GP",
		"/home/me/my.app_v2/x-y": "-home-me-my-app-v2-x-y",
		"/home/me/.claude/proj":  "-home-me--claude-proj",
	}
	for in, want := range cases {
		if got := EncodeProjectDir(in); got != want {
			t.Errorf("EncodeProjectDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveCwd(t *testing.T) {
	cases := []struct {
		name string
		cwds []string
		dir  string
		want string
	}{
		{"changes mid-session", []string{"/home/me", "/home/me/.claude/projects"}, "-home-me", "/home/me"},
		{"later record matches", []string{"/tmp/x", "/home/a.b_c"}, "-home-a-b-c", "/home/a.b_c"},
		{"no match falls back to first", []string{"/x/y", "/x/z"}, "-other", "/x/y"},
		{"no cwd decodes dir", nil, "-home-me", "/home/me"},
		{"no cwd, odd name", nil, "plain", ""},
	}
	for _, c := range cases {
		if got := resolveCwd(c.cwds, c.dir); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestScanCwdChangesMidSession(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "projects", "-home-me")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec := func(cwd, ts string) string {
		return `{"type":"user","cwd":"` + cwd + `","timestamp":"` + ts + `","message":{"role":"user","content":"hi"}}` + "\n"
	}
	body := rec("/home/me", "2026-01-01T00:00:00Z") + rec("/home/me/.claude/projects", "2026-01-01T00:01:00Z")
	if err := os.WriteFile(filepath.Join(dir, "s1.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := Scan(Options{ClaudeDir: root})
	if err != nil || len(list) != 1 {
		t.Fatalf("scan: %v, %d sessions", err, len(list))
	}
	if list[0].Cwd != "/home/me" || list[0].LastCwd != "/home/me/.claude/projects" {
		t.Errorf("Cwd=%q LastCwd=%q", list[0].Cwd, list[0].LastCwd)
	}
}
