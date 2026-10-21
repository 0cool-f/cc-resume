package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	idK = "55555555-0000-4000-8000-000000000005"
	idR = "44444444-0000-4000-8000-0000000000aa"
)

// keyHarness is a harness over the fixtures plus a session whose prompt and
// titles hold a generated key.
type keyHarness struct {
	*harness
	dir, key, cwd string
	runs          [][]string
}

func newKeyHarness(t *testing.T) *keyHarness {
	t.Helper()
	dir := copyFixtures(t)
	k := &keyHarness{dir: dir, key: "AKIA" + fakeStr(91, 16, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"), cwd: t.TempDir()}
	proj := filepath.Join(dir, "projects", "-tmp-demo")
	writeJSONL(t, filepath.Join(proj, idK+".jsonl"),
		rec("user", tsAt(1), "deploy with "+k.key, map[string]any{"cwd": k.cwd}),
		rec("assistant", tsAt(2), textBlocks("ok"), map[string]any{"cwd": k.cwd}),
		map[string]any{"type": "last-prompt", "lastPrompt": "again " + k.key})
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true,
		Now:       func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) },
		ExportDir: filepath.Join(t.TempDir(), "exports"),
		Run: func(name string, args ...string) error {
			k.runs = append(k.runs, append([]string{name}, args...))
			return nil
		},
		Getenv: func(n string) string {
			if n == "TMUX" {
				return "/tmp/tmux-1000/default,1,0"
			}
			return ""
		},
		LookPath: func(n string) (string, error) { return "/usr/bin/" + n, nil },
	}
	k.harness = &harness{t: t, m: New(cfg, sessions)}
	k.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	return k
}

func TestTitlesNeverShowSecrets(t *testing.T) {
	t.Parallel()
	k := newKeyHarness(t)
	k.goTo(idK)
	check := func(what string) {
		t.Helper()
		if strings.Contains(k.screen(), k.key) || strings.Contains(k.screen(), k.key[4:]) {
			t.Errorf("%s shows the key:\n%s", what, k.screen())
		}
	}
	check("list")
	k.press("d")
	if k.model().mode != modeConfirm {
		t.Fatalf("mode = %v", k.model().mode)
	}
	check("delete dialog")
	k.press("esc")
	k.press("e")
	check("export dialog")
	k.press("esc")
	k.press("R")
	if strings.Contains(k.model().input.Value(), k.key) {
		t.Error("the rename prompt is prefilled with the key")
	}
	check("rename prompt")
	k.press("esc")
	if runtime.GOOS != "windows" { // no tmux resume on Windows
		k.press("o")
		if len(k.runs) != 1 {
			t.Fatalf("runs = %v", k.runs)
		}
		for _, a := range k.runs[0] {
			if a != idK && strings.Contains(a, k.key) {
				t.Errorf("tmux argument %q holds the key", a)
			}
		}
	}
	if s := k.model().sessionByID(idK); strings.Contains(s.Title+s.FirstPrompt+s.LastPrompt, k.key) {
		t.Error("session fields hold the key")
	}
}

func TestRenameTargetsTheSessionWhoseRowOpenedThePrompt(t *testing.T) {
	t.Parallel()
	k := newKeyHarness(t)
	k.goTo(idK)
	k.press("R")
	m := k.model()
	m.cursor = (m.cursor + 1) % len(m.view) // the cursor moves while the prompt is open
	k.m = *m
	k.special('u', tea.ModCtrl)
	k.typeText("Renamed one")
	k.press("enter")
	if got := k.model().sessionByID(idK).Title; got != "Renamed one" {
		t.Errorf("target title = %q", got)
	}
	for _, s := range k.model().all {
		if s.ID != idK && s.Title == "Renamed one" {
			t.Errorf("session %s was renamed instead", s.ID)
		}
	}
}

func TestRenameOfAVanishedSessionSaysSo(t *testing.T) {
	t.Parallel()
	k := newKeyHarness(t)
	k.goTo(idK)
	k.press("R")
	m := k.model()
	kept := m.all[:0:0]
	for _, s := range m.all {
		if s.ID != idK {
			kept = append(kept, s)
		}
	}
	m.all = kept
	m.recompute()
	k.m = *m
	k.typeText("x")
	k.press("enter")
	if !strings.Contains(k.model().message, "session no longer exists") {
		t.Errorf("message = %q", k.model().message)
	}
}

func TestRecentSessionIsDeletedWithWarningButNotRenamed(t *testing.T) {
	old := store.RecentWindow
	store.RecentWindow = time.Minute
	defer func() { store.RecentWindow = old }()
	k := newKeyHarness(t)
	k.goTo(idK)
	path := filepath.Join(k.dir, "projects", "-tmp-demo", idK+".jsonl")
	os.Chtimes(path, time.Now().Add(-5*time.Second), time.Now().Add(-5*time.Second))
	k.press("d")
	if k.model().mode != modeConfirm || len(k.model().skipped) != 0 || len(k.model().plans) != 1 {
		t.Fatalf("delete: mode %v message %q", k.model().mode, k.model().message)
	}
	view := ansi.Strip(k.model().confirmView(newPalette(k.model().cfg.Dark)))
	if !strings.Contains(view, "1 session was modified less than a minute ago; make sure no claude process is still using it") || !strings.Contains(view, "· modified ") {
		t.Errorf("confirm view = %q", view)
	}
	k.press("n")
	k.press("R")
	if k.model().mode == modeRename || !strings.Contains(k.model().message, "modified less than a minute ago") {
		t.Errorf("rename: mode %v message %q", k.model().mode, k.model().message)
	}
	k.press("e") // viewing and exporting stay possible
	if k.model().mode != modeExport {
		t.Errorf("export: mode %v", k.model().mode)
	}
}

func TestSameIDInTwoProjectsIsSelectedPerCopy(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	b, _ := os.ReadFile(filepath.Join(dir, "projects", "-tmp-demo", idA+".jsonl"))
	os.MkdirAll(filepath.Join(dir, "projects", "-tmp-dup"), 0o755)
	os.WriteFile(filepath.Join(dir, "projects", "-tmp-dup", idA+".jsonl"), b, 0o644)
	h := newHarness(t, dir, 140, 40)
	var copies []store.Session
	for _, s := range h.model().all {
		if s.ID == idA {
			copies = append(copies, s)
		}
	}
	if len(copies) != 2 {
		t.Fatalf("copies = %d", len(copies))
	}
	for i, s := range h.model().all {
		if s.ID == idA {
			for j, v := range h.model().view {
				if v == i {
					m := h.model()
					m.cursor = j
					h.m = *m
				}
			}
			break
		}
	}
	h.press("space")
	m := h.model()
	n := 0
	for _, s := range m.all {
		if m.selected[s.Key()] {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d copies are selected after selecting one", n)
	}
	h.press("d")
	if len(h.model().plans) != 1 {
		t.Fatalf("plans = %d", len(h.model().plans))
	}
	h.press("y")
	left := 0
	for _, s := range h.model().all {
		if s.ID == idA {
			left++
		}
	}
	if left != 1 {
		t.Errorf("%d copies left, want 1", left)
	}
	if _, err := os.Stat(fmt.Sprint(filepath.Join(dir, "projects", "-tmp-dup", idA+".jsonl"))); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestExportRefusesADirectoryInsideTheClaudeDirectory(t *testing.T) {
	t.Parallel()
	k := newKeyHarness(t)
	m := k.model()
	m.cfg.ExportDir = filepath.Join(k.dir, "exports")
	k.m = *m
	k.goTo(idK)
	k.press("e", "enter")
	if !strings.Contains(k.model().message, "export directory is inside the Claude directory") {
		t.Errorf("message = %q", k.model().message)
	}
	if _, err := os.Stat(filepath.Join(k.dir, "exports")); err == nil {
		t.Error("an export directory was created inside the Claude directory")
	}
}

// isSelected reports whether the session with the given id is selected.
func (h *harness) isSelected(id string) bool {
	m := h.model()
	s := m.sessionByID(id)
	return s != nil && m.selected[s.Key()]
}
