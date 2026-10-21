package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestClaudeDirFromRefusesRelativeAndEmptyResults(t *testing.T) {
	noHome := func() (string, error) { return "", errors.New("no home") }
	home := func() (string, error) { return absRoot("home", "u"), nil }
	env := func(v string) func(string) string { return func(string) string { return v } }
	if _, err := claudeDirFrom(env(""), noHome); err == nil {
		t.Error("a failed home lookup must be refused")
	}
	if d, err := claudeDirFrom(env(""), home); err != nil || d != absRoot("home", "u", ".claude") {
		t.Errorf("default = %q, %v", d, err)
	}
	if d, err := claudeDirFrom(env("rel/dir"), home); err != nil || !filepath.IsAbs(d) {
		t.Errorf("relative env = %q, %v", d, err)
	}
	if d, err := claudeDirFrom(env("~/cfg"), home); err != nil || d != absRoot("home", "u", "cfg") {
		t.Errorf("tilde env = %q, %v", d, err)
	}
}

func TestNormalizeClaudeDir(t *testing.T) {
	home := func() (string, error) { return absRoot("home", "u"), nil }
	noHome := func() (string, error) { return "", errors.New("no home") }
	if _, err := NormalizeClaudeDir("", home); err == nil {
		t.Error("empty must be refused")
	}
	if _, err := NormalizeClaudeDir("~/x", noHome); err == nil {
		t.Error("a tilde without a home must be refused")
	}
	wd, _ := os.Getwd()
	if d, err := NormalizeClaudeDir("a/b", home); err != nil || d != filepath.Join(wd, "a", "b") {
		t.Errorf("relative = %q, %v", d, err)
	}
	if d, err := NormalizeClaudeDir("~", home); err != nil || d != absRoot("home", "u") {
		t.Errorf("~ = %q, %v", d, err)
	}
}

func TestPathInside(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	link := filepath.Join(t.TempDir(), "ln")
	if os.Symlink(root, link) != nil {
		link = ""
	}
	cases := []struct {
		p    string
		want bool
	}{
		{root, true},
		{filepath.Join(root, "sub"), true},
		{filepath.Join(root, "sub", "not", "yet"), true},
		{filepath.Join(root, "..", "elsewhere"), false},
		{filepath.Dir(root), false},
	}
	if link != "" {
		cases = append(cases, struct {
			p    string
			want bool
		}{filepath.Join(link, "sub"), true})
	}
	for _, c := range cases {
		if got := PathInside(root, c.p); got != c.want {
			t.Errorf("PathInside(%q) = %v", strings.TrimPrefix(c.p, root), got)
		}
	}
	if !pathInside("/Home/U/.Claude", "/home/u/.claude/x", true) {
		t.Error("case folding is not applied")
	}
	// filepath.Rel itself ignores case on Windows, so fold=false only means
	// "case sensitive" elsewhere.
	if runtime.GOOS != "windows" && pathInside("/Home/U/.Claude", "/home/u/.claude/x", false) {
		t.Error("case folding is applied with fold=false")
	}
}
