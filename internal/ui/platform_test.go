package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTildePath(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ p, home, want string }{
		{"/home/x", "/home/x", "~"},
		{"/home/x/proj", "/home/x", "~/proj"},
		{"/home/xy/proj", "/home/x", "/home/xy/proj"},
		{"/home/x/proj", "/home/x/", "~/proj"},
		{"/anything", "/", "/anything"},
		{"/home/x", "", "/home/x"},
		{`C:\Users\x\proj`, `C:\Users\x`, `~\proj`},
		{`c:\users\X\proj\sub`, `C:\Users\x`, `~\proj\sub`},
		{`C:\Users\x`, `C:\Users\x`, "~"},
		{`C:\Users\xy\proj`, `C:\Users\x`, `C:\Users\xy\proj`},
		{`C:/Users/x/proj`, `C:\Users\x`, `~\proj`},
		{`D:\proj`, `C:\Users\x`, `D:\proj`},
	} {
		if got := tildePath(c.p, c.home); got != c.want {
			t.Errorf("tildePath(%q, %q) = %q, want %q", c.p, c.home, got, c.want)
		}
	}
}

func TestDirRest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		p, dir, rest string
		ok           bool
	}{
		{"/a/b", "/a", "b", true},
		{"/a", "/a", "", true},
		{"/ab", "/a", "", false},
		{"/A/b", "/a", "", false},
		{"/a/b", "/", "a/b", true},
		{`C:\Work\App`, `c:\work`, "App", true},
		{`C:\Work\App`, `C:\Work\`, "App", true},
		{`C:\Workshop`, `C:\Work`, "", false},
		{`C:\Work`, `C:\Work`, "", true},
		{"/a", "", "", false},
	} {
		rest, ok := dirRest(c.p, c.dir)
		if rest != c.rest || ok != c.ok {
			t.Errorf("dirRest(%q, %q) = %q, %v; want %q, %v", c.p, c.dir, rest, ok, c.rest, c.ok)
		}
	}
}

func TestResolveExecutableWindows(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	touch := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil { // no execute bit: Windows has none
			t.Fatal(err)
		}
		return p
	}
	exe, cmd, txt := touch("claude.exe"), touch("tool.cmd"), touch("notes.txt")
	if got, ok := resolveExecutable("windows", exe, ""); !ok || got != exe {
		t.Errorf("exe: %q, %v", got, ok)
	}
	if got, ok := resolveExecutable("windows", strings.TrimSuffix(cmd, ".cmd"), ""); !ok || got != cmd {
		t.Errorf("extension search: %q, %v", got, ok)
	}
	if got, ok := resolveExecutable("windows", exe[:len(exe)-4]+".EXE", ".EXE"); ok && got == "" {
		t.Errorf("case: %q", got)
	}
	if _, ok := resolveExecutable("windows", txt, ""); ok {
		t.Error("a .txt file was accepted")
	}
	if _, ok := resolveExecutable("windows", dir, ""); ok {
		t.Error("a directory was accepted")
	}
	if _, ok := resolveExecutable("windows", exe, ".CMD"); ok {
		t.Error("an extension outside PATHEXT was accepted")
	}
	if _, ok := resolveExecutable("linux", exe, ""); ok {
		t.Error("a file without execute bit was accepted on Linux")
	}
}

func TestClaudeBinWindowsUsesLookPathAndPathExt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cmd := filepath.Join(dir, "claude.cmd")
	os.WriteFile(cmd, []byte("@echo off\r\n"), 0o644)
	m := claudeModel(filepath.Join(dir, "claude"), map[string]string{"PATHEXT": ".COM;.EXE;.BAT;.CMD"}, "")
	m.cfg.GOOS = "windows"
	if got, err := m.claudeBin(); err != nil || got != cmd {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestTmuxUnavailableOnWindows(t *testing.T) {
	t.Parallel()
	p := newP5(t, func(p *p5, c *Config) {
		tmuxEnv(p, c)
		c.GOOS = "windows"
	})
	p.goTo(idP)
	p.press("o")
	m := p.model()
	if len(p.runs) != 0 || m.notice != noticeInfo || m.message != "tmux is not available on Windows; press ⏎ to resume here" {
		t.Errorf("runs %v, notice %v, message %q", p.runs, m.notice, m.message)
	}
}
