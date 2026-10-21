package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// claudeModel is a model whose environment and PATH lookup are fixed.
func claudeModel(flag string, env map[string]string, path string) Model {
	return Model{cfg: Config{
		ClaudeBin: flag,
		Getenv:    func(k string) string { return env[k] },
		LookPath: func(string) (string, error) {
			if path == "" {
				return "", fmt.Errorf("not found")
			}
			return path, nil
		},
	}}
}

// writeBin writes a file standing for a program: with an execute bit in mode
// it is executable, which on Windows (no permission bits) means an .exe name.
func writeBin(t *testing.T, name string, mode os.FileMode) string {
	t.Helper()
	if runtime.GOOS == "windows" && mode&0o111 != 0 {
		name += ".exe"
	}
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestClaudeBinPrecedence(t *testing.T) {
	t.Parallel()
	flagBin := writeBin(t, "flag-claude", 0o755)
	envBin := writeBin(t, "env-claude", 0o755)
	env := map[string]string{"CLAUDE_BIN": envBin}
	for _, c := range []struct {
		name string
		m    Model
		want string
	}{
		{"flag beats env and PATH", claudeModel(flagBin, env, "/usr/bin/claude"), flagBin},
		{"env beats PATH", claudeModel("", env, "/usr/bin/claude"), envBin},
		{"PATH last", claudeModel("", nil, "/usr/bin/claude"), "/usr/bin/claude"},
	} {
		got, err := c.m.claudeBin()
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestClaudeBinErrors(t *testing.T) {
	t.Parallel()
	plain := writeBin(t, "plain", 0o644)
	good := writeBin(t, "good", 0o755)
	for _, c := range []struct {
		name string
		m    Model
		want string
	}{
		{"nothing found", claudeModel("", nil, ""), "cannot resume: claude not found in PATH (set --claude-bin or CLAUDE_BIN)"},
		{"flag not executable", claudeModel(plain, nil, "/usr/bin/claude"), "cannot resume: --claude-bin does not point to an executable"},
		{"flag missing", claudeModel(filepath.Join(t.TempDir(), "absent"), nil, "/usr/bin/claude"), "cannot resume: --claude-bin does not point to an executable"},
		{"flag directory", claudeModel(t.TempDir(), nil, "/usr/bin/claude"), "cannot resume: --claude-bin does not point to an executable"},
		{"env not executable", claudeModel("", map[string]string{"CLAUDE_BIN": plain}, "/usr/bin/claude"), "cannot resume: CLAUDE_BIN does not point to an executable"},
		{"bad flag is not rescued by env", claudeModel(plain, map[string]string{"CLAUDE_BIN": good}, "/usr/bin/claude"), "cannot resume: --claude-bin does not point to an executable"},
	} {
		_, err := c.m.claudeBin()
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}

func TestResumeUsesResolvedClaude(t *testing.T) {
	t.Parallel()
	bin := writeBin(t, "claude", 0o755)
	h := newHarness(t, copyFixtures(t), 120, 40)
	m := h.model()
	m.cfg.ClaudeBin = bin
	for i := range m.all {
		m.all[i].Cwd = os.TempDir()
	}
	h.m = *m
	h.press("enter")
	if r := h.model().Resume; r == nil || r.Bin != bin {
		t.Fatalf("resume target = %+v", r)
	}
}

func TestResumeRefusedWithoutClaude(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 120, 40)
	m := h.model()
	m.cfg.ClaudeBin = writeBin(t, "plain", 0o644)
	for i := range m.all {
		m.all[i].Cwd = os.TempDir()
	}
	h.m = *m
	h.press("enter")
	if h.model().Resume != nil || !strings.Contains(h.model().message, "--claude-bin does not point to an executable") {
		t.Errorf("resume %v message %q", h.model().Resume, h.model().message)
	}
}

func TestTmuxResumeUsesClaudeBin(t *testing.T) {
	needTmux(t)
	t.Parallel()
	bin := writeBin(t, "claude", 0o755)
	p := newP5(t, func(p *p5, c *Config) {
		tmuxEnv(p, c)
		c.ClaudeBin = bin
	})
	p.goTo(idP)
	p.press("o")
	if len(p.runs) != 1 || p.runs[0][6] != bin {
		t.Errorf("runs = %q", p.runs)
	}
}
