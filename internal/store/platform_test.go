package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestEncodeProjectDirWindowsPaths(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\x\proj`:   "C--Users-x-proj",
		`c:\Users\x\my app`: "c--Users-x-my-app",
		`\\srv\share\p`:     "--srv-share-p",
		"/home/x/proj":      "-home-x-proj",
	} {
		if got := EncodeProjectDir(in); got != want {
			t.Errorf("EncodeProjectDir(%q) = %q, want %q", in, got, want)
		}
	}
	if got := resolveCwd([]string{`C:\Users\x\another`, `C:\Users\x\proj`}, "C--Users-x-proj"); got != `C:\Users\x\proj` {
		t.Errorf("resolveCwd = %q", got)
	}
}

func TestRelInsideFold(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "Users", "X", ".claude")
	for _, c := range []struct {
		path string
		fold bool
		want bool
		rel  string
	}{
		{filepath.Join(root, "projects", "p"), false, true, filepath.Join("projects", "p")},
		{filepath.Join(string(filepath.Separator), "users", "x", ".CLAUDE", "Projects", "P"), false, false, ""},
		{filepath.Join(string(filepath.Separator), "users", "x", ".CLAUDE", "Projects", "P"), true, true, filepath.Join("Projects", "P")},
		{root, true, false, ""},
		{filepath.Join(root, "..", "other"), true, false, ""},
		{filepath.Join(root+"x", "p"), true, false, ""},
	} {
		rel, ok := relInside(root, c.path, c.fold)
		if ok != c.want || rel != c.rel {
			t.Errorf("relInside(%q, fold=%v) = %q, %v; want %q, %v", c.path, c.fold, rel, ok, c.rel, c.want)
		}
	}
	if !insideOrEqual(root, strings.ToUpper(root), true) || insideOrEqual(root, strings.ToUpper(root), false) {
		t.Error("insideOrEqual ignores fold wrongly")
	}
}

func TestCheckSafeFoldsCase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "claude")
	id := "11111111-0000-4000-8000-000000000001"
	target := filepath.Join(dir, "Projects", "-x", id+".jsonl")
	swapped := filepath.Join(filepath.Dir(dir), "CLAUDE", "PROJECTS", "-x", strings.ToUpper(id)+".jsonl")
	if err := checkSafe(dir, target, id, false); err != nil {
		t.Fatal(err)
	}
	if checkSafe(dir, swapped, id, false) == nil {
		t.Error("case-sensitive check accepted another spelling")
	}
	if err := checkSafe(dir, swapped, id, true); err != nil {
		t.Errorf("case-insensitive check refused: %v", err)
	}
	if checkSafe(dir, filepath.Join(dir, ".."), id, true) == nil || checkSafe(dir, dir, id, true) == nil {
		t.Error("the claude dir itself or its parent was accepted")
	}
}

func TestStrictlyInsideRefusesSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	if _, ok := strictlyInside(dir, filepath.Join(dir, "elsewhere", "session-12345678"), false); ok {
		t.Error("a path below a link that leaves the root was accepted")
	}
	// the final component may itself be a link: removing it removes the link
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, ok := strictlyInside(dir, filepath.Join(dir, "link"), false); !ok {
		t.Error("a link directly inside the root was refused")
	}
}

func TestCheckOrphanAndMemoryFold(t *testing.T) {
	base := t.TempDir()
	dir, up := filepath.Join(base, "claude"), filepath.Join(base, "CLAUDE")
	os.MkdirAll(filepath.Join(dir, "projects", "-x", "memory"), 0o755)
	o := Orphan{Kind: OrphanTasks, Path: filepath.Join(dir, "TASKS", "session-12345678")}
	if checkOrphanSafe(up, o, false) == nil {
		t.Error("orphan: case-sensitive check accepted another spelling")
	}
	if err := checkOrphanSafe(up, o, true); err != nil {
		t.Errorf("orphan: %v", err)
	}
	mem := filepath.Join(dir, "PROJECTS", "-x", "MEMORY", "a.md")
	if checkMemoryPath(up, mem, false) == nil {
		t.Error("memory: case-sensitive check accepted another spelling")
	}
	// the directory check follows the real path, so use the exact spelling there
	exact := filepath.Join(dir, "projects", "-x", "memory", "a.md")
	if err := checkMemoryPath(up, exact, true); err != nil {
		t.Errorf("memory: %v", err)
	}
	if checkMemoryPath(up, filepath.Join(dir, "projects", "-x", "memory", "memory.md"), true) == nil {
		t.Error("memory: the index was accepted under another case")
	}
}

func TestClearReadOnly(t *testing.T) {
	root := filepath.Join(t.TempDir(), "d")
	f := filepath.Join(root, "sub", "f")
	os.MkdirAll(filepath.Dir(f), 0o755)
	os.WriteFile(f, []byte("x"), 0o444)
	os.Chmod(filepath.Dir(f), 0o555)
	clearReadOnly(root)
	if err := os.Remove(f); err != nil {
		t.Errorf("still not removable: %v", err)
	}
	if err := removeAll(root); err != nil {
		t.Error(err)
	}
}

func TestStatStartTime(t *testing.T) {
	line := "123 (my (odd) cmd) S 1 123 123 0 -1 4194560 100 0 0 0 1 2 0 0 20 0 1 0 15831437 1000 50 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0\n"
	if got, ok := statStartTime(line); !ok || got != "15831437" {
		t.Errorf("got %q, %v", got, ok)
	}
	if _, ok := statStartTime("garbage"); ok {
		t.Error("garbage accepted")
	}
}

func TestLiveSessionsProcStart(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("procStart is compared on Linux only")
	}
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Skip("no /proc")
	}
	start, _ := statStartTime(string(b))
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	write := func(name, id, procStart string) {
		body := `{"pid":` + strconv.Itoa(os.Getpid()) + `,"sessionId":"` + id + `"` + procStart + `}`
		os.WriteFile(filepath.Join(dir, "sessions", name), []byte(body), 0o644)
	}
	write("a.json", "match", `,"procStart":"`+start+`"`)
	write("b.json", "reused", `,"procStart":"1"`)
	write("c.json", "absent", "")
	write("d.json", "numeric", `,"procStart":`+start)
	live := LiveSessions(dir)
	if !live["match"] || live["reused"] || !live["absent"] || !live["numeric"] {
		t.Errorf("live = %v", live)
	}
}

func TestDefaultPaths(t *testing.T) {
	sep := string(filepath.Separator)
	home := func() (string, error) { return sep + filepath.Join("h", "me"), nil }
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if got, err := claudeDirFrom(get, home); err != nil || got != sep+filepath.Join("h", "me", ".claude") {
		t.Errorf("default = %q", got)
	}
	env["CLAUDE_CONFIG_DIR"] = sep + filepath.Join("cfg", "claude")
	if got, err := claudeDirFrom(get, home); err != nil || got != sep+filepath.Join("cfg", "claude") {
		t.Errorf("env = %q", got)
	}
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_CACHE_HOME", "/xdg")
		if got := DefaultCacheFile(); got != "/xdg/cc-resume/index.json" {
			t.Errorf("cache = %q", got)
		}
		if got := DefaultSecretsCacheFile(); got != "/xdg/cc-resume/secrets.json" {
			t.Errorf("secrets cache = %q", got)
		}
	}
}

func TestReadLinesCRLF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, []byte(`{"type":"user","cwd":"C:\\Users\\x"}`+"\r\n\r\n"+`{"type":"assistant"}`+"\r\n"), 0o644)
	var types []string
	err := ReadRecords(path, func(_ []byte, r *Record) bool {
		types = append(types, r.Type+"|"+r.Cwd)
		return true
	})
	if err != nil || strings.Join(types, ",") != `user|C:\Users\x,assistant|` {
		t.Errorf("types = %v, err = %v", types, err)
	}
}

func TestStrictlyInsideAcceptsSymlinkedTopLevelDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "tasks")); err != nil {
		t.Fatal(err)
	}
	if _, ok := strictlyInside(dir, filepath.Join(dir, "tasks", "session-12345678"), false); !ok {
		t.Error("a path below a symlinked top-level directory was refused")
	}
	// a link deeper down still leads out of the Claude directory
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(outside, "nested")); err != nil {
		t.Fatal(err)
	}
	if _, ok := strictlyInside(dir, filepath.Join(dir, "tasks", "nested", "session-12345678"), false); ok {
		t.Error("a link below the top-level directory was followed out of it")
	}
	// only the known names count, and only directly under the Claude directory
	if err := os.Symlink(other, filepath.Join(dir, "scratch")); err != nil {
		t.Fatal(err)
	}
	if _, ok := strictlyInside(dir, filepath.Join(dir, "scratch", "x"), false); ok {
		t.Error("a symlink with an unknown name was accepted")
	}
}
