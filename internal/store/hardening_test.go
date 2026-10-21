package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	rvA = "aaaaaaaa-0000-4000-8000-00000000000a"
	rvB = "bbbbbbbb-0000-4000-8000-00000000000b"
)

// writeSessionIn creates projects/<proj>/<id>.jsonl with the given lines.
func writeSessionIn(t *testing.T, dir, proj, id string, lines ...string) string {
	t.Helper()
	p := filepath.Join(dir, "projects", proj)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p, id+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sessionByID(all []Session, id string) Session {
	for _, s := range all {
		if s.ID == id {
			return s
		}
	}
	return Session{}
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs symlinks, hard links or POSIX permissions")
	}
}

// symlinkedSubagents builds sessions A and B where A's subagents directory is
// a symlink to B's, and B's agent file holds a secret.
func symlinkedSubagents(t *testing.T) (dir, victim, secret string) {
	t.Helper()
	skipOnWindows(t)
	dir = t.TempDir()
	secret = fakeAWS(101)
	writeSession(t, dir, rvA, userLine("hello"))
	writeSession(t, dir, rvB, userLine("world"))
	proj := filepath.Join(dir, "projects", "-p")
	victim = filepath.Join(proj, rvB, "subagents", "agent-x.jsonl")
	writeRec(t, victim, "key "+secret)
	if err := os.MkdirAll(filepath.Join(proj, rvA), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(proj, rvB, "subagents"), filepath.Join(proj, rvA, "subagents")); err != nil {
		t.Fatal(err)
	}
	return dir, victim, secret
}

func TestRedactIgnoresSymlinkedSubdirectory(t *testing.T) {
	dir, victim, secret := symlinkedSubagents(t)
	before, _ := os.ReadFile(victim)
	a := sessionByID(scanSessions(t, dir), rvA)
	res := Redact(t.Context(), dir, a, defaultOpt())
	after, _ := os.ReadFile(victim)
	if string(before) != string(after) || !strings.Contains(string(after), secret) {
		t.Fatal("redacting A modified a file of session B")
	}
	if len(res.Changed) != 0 || res.Skipped[SkipOutsideOwned] == 0 {
		t.Errorf("result = %+v, want the linked file reported as skipped", res)
	}
	for _, f := range secretFiles(a) {
		if strings.Contains(f.path, "agent-x") {
			t.Error("the secret scan lists a file reached through a symlinked directory")
		}
	}
	rep := scanAll(t, dir, "")[rvA]
	if rep.Total != 0 {
		t.Errorf("findings of B attributed to A: %+v", rep)
	}
}

func TestRenameRefusesSymlinkedAndHardLinkedTranscript(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim.jsonl")
	writeFile(t, outside, userLine("outside")+"\n")
	path := writeSession(t, dir, rvA, userLine("hello"))
	os.Remove(path)
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	s := sessionByID(scanSessions(t, dir), rvA)
	if err := Rename(dir, s, "New title"); err == nil {
		t.Error("renaming a symlinked transcript succeeded")
	}
	if b, _ := os.ReadFile(outside); strings.Contains(string(b), "custom-title") {
		t.Error("the symlink target was appended to")
	}

	os.Remove(path)
	writeFile(t, path, userLine("hello")+"\n")
	twin := filepath.Join(t.TempDir(), "twin.jsonl")
	if err := os.Link(path, twin); err != nil {
		t.Fatal(err)
	}
	s = sessionByID(scanSessions(t, dir), rvA)
	if err := Rename(dir, s, "New title"); err == nil {
		t.Error("renaming a hard-linked transcript succeeded")
	}
	if b, _ := os.ReadFile(twin); strings.Contains(string(b), "custom-title") {
		t.Error("the hard link twin was appended to")
	}
}

func TestRenameTitleFileTempAndTarget(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	path := writeSession(t, dir, rvA, userLine("hello"))
	file := filepath.Join(filepath.Dir(path), rvA, "custom-title.json")
	writeFile(t, file, `{"customTitle":"old"}`)
	victim := filepath.Join(t.TempDir(), "victim")
	writeFile(t, victim, "keep")
	if err := os.Symlink(victim, file+".tmp"); err != nil {
		t.Fatal(err)
	}
	s := sessionByID(scanSessions(t, dir), rvA)
	if err := Rename(dir, s, "New title"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Error("the rewrite followed a pre-planted temporary name")
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "New title") {
		t.Errorf("title file = %s", b)
	}

	// A custom-title.json that is a symlink is refused.
	os.Remove(file)
	if err := os.Symlink(victim, file); err != nil {
		t.Fatal(err)
	}
	if err := Rename(dir, s, "Another"); err == nil {
		t.Error("a symlinked custom-title.json was rewritten")
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Error("the title file symlink target was modified")
	}
}

func TestDeleteKeepsSharedDataOfOtherCopy(t *testing.T) {
	dir := t.TempDir()
	writeSessionIn(t, dir, "-p", rvA, userLine("one"))
	writeSessionIn(t, dir, "-q", rvA, userLine("two"))
	writeFile(t, filepath.Join(dir, "file-history", rvA, "f1"), "x")
	writeFile(t, filepath.Join(dir, "session-env", rvA, "e"), "x")
	writeFile(t, filepath.Join(dir, "tasks", "session-aaaaaaaa", "1.json"), "{}")
	all := scanSessions(t, dir)
	if len(all) != 2 {
		t.Fatalf("sessions = %d", len(all))
	}
	for _, s := range all {
		p, err := PlanDelete(dir, s, all)
		if err != nil {
			t.Fatal(err)
		}
		for _, tg := range p.Targets {
			rel, _ := filepath.Rel(dir, tg.Path)
			if !strings.HasPrefix(rel, "projects") {
				t.Errorf("a shared path is planned for deletion: %s", rel)
			}
		}
		if !p.SharedKept {
			t.Error("SharedKept is not set although another copy exists")
		}
		if s.Bytes != p.Total() {
			t.Errorf("size %d does not match the plan %d", s.Bytes, p.Total())
		}
	}
	// A lone copy still owns everything.
	os.RemoveAll(filepath.Join(dir, "projects", "-q"))
	all = scanSessions(t, dir)
	p, _ := PlanDelete(dir, all[0], all)
	if len(p.Targets) != 4 || p.SharedKept {
		t.Errorf("lone copy plan = %+v", p)
	}
}

func TestPrefixUniquenessSeesUnparsableTranscripts(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	writeSession(t, dir, rvA, userLine("hello"))
	other := "aaaaaaaa-1111-4000-8000-00000000000c"
	bad := writeSession(t, dir, other, userLine("broken"))
	writeFile(t, filepath.Join(dir, "tasks", "session-aaaaaaaa", "1.json"), "{}")
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(bad, 0o644)
	if f, err := os.Open(bad); err == nil {
		f.Close()
		t.Skip("permissions are not enforced here")
	}
	all := scanSessions(t, dir)
	if len(all) != 1 {
		t.Fatalf("sessions = %d, want the unreadable one missing", len(all))
	}
	p, err := PlanDelete(dir, all[0], all)
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range p.Targets {
		if strings.Contains(tg.Path, "tasks") {
			t.Error("the tasks directory is attributed although another transcript shares the prefix")
		}
	}
	if all[0].Bytes != p.Total() {
		t.Errorf("size %d != plan %d", all[0].Bytes, p.Total())
	}
}

func TestRedactSkipsHardLinkedFiles(t *testing.T) {
	skipOnWindows(t)
	f := newRedactFixture(t)
	hist := filepath.Join(f.dir, "file-history", f.id, "abc123@v1")
	twin := filepath.Join(t.TempDir(), "twin")
	if err := os.Link(hist, twin); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(twin)
	res := Redact(t.Context(), f.dir, f.sessions[0], defaultOpt())
	if res.Skipped[SkipHardLinked] != 1 {
		t.Errorf("skipped = %v, want one hard-linked file", res.Skipped)
	}
	for _, c := range res.Changed {
		if strings.HasPrefix(c.File, "file-history/abc123") {
			t.Error("a hard-linked file was rewritten")
		}
	}
	if after, _ := os.ReadFile(twin); string(after) != string(before) {
		t.Error("the other hard link changed")
	}
}

func TestMemoryIndexSymlinkRefused(t *testing.T) {
	skipOnWindows(t)
	dir := copyTree(t)
	m := scanMems(t, dir)
	idx := filepath.Join(dir, "projects/-tmp-demo/memory", IndexFile)
	target := filepath.Join(t.TempDir(), "real-index.md")
	writeFile(t, target, readFile(t, idx))
	os.Remove(idx)
	if err := os.Symlink(target, idx); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, target)
	if plan, err := PlanMemoryDelete(dir, []Memory{m["-tmp-demo/user_role.md"]}); err == nil {
		if _, err := ApplyMemoryPlan(dir, plan); err == nil {
			t.Error("a symlinked MEMORY.md was rewritten")
		}
	}
	if st, err := os.Lstat(idx); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the MEMORY.md symlink was replaced")
	}
	if readFile(t, target) != before {
		t.Error("the symlink target changed")
	}
}

func TestMemoryIndexChangedBeforeRename(t *testing.T) {
	dir := copyTree(t)
	m := scanMems(t, dir)
	idx := filepath.Join(dir, "projects/-tmp-demo/memory", IndexFile)
	plan, err := PlanMemoryDelete(dir, []Memory{m["-tmp-demo/user_role.md"]})
	if err != nil {
		t.Fatal(err)
	}
	beforeIndexRename = func() {
		f, _ := os.OpenFile(idx, os.O_APPEND|os.O_WRONLY, 0)
		f.WriteString("- a line written meanwhile\n")
		f.Close()
	}
	defer func() { beforeIndexRename = nil }()
	if _, err := ApplyMemoryPlan(dir, plan); err == nil {
		t.Error("the rewrite went through although MEMORY.md changed")
	}
	if !strings.Contains(readFile(t, idx), "a line written meanwhile") {
		t.Error("the concurrent change was overwritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "projects/-tmp-demo/memory/user_role.md")); err != nil {
		t.Error("the memory file was removed although the index rewrite failed")
	}
}

// age sets the modification time of everything under dir to an hour ago.
func age(t *testing.T, dir string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type()&os.ModeSymlink == 0 {
			os.Chtimes(p, old, old)
		}
		return nil
	})
}

func TestOrphansTeamLeadAndRecent(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, rvA, userLine("hello"))
	writeFile(t, filepath.Join(dir, "teams", "session-12345678", "config.json"), `{"leadSessionId":"`+rvA+`"}`)
	writeFile(t, filepath.Join(dir, "teams", "session-87654321", "config.json"), `{"leadSessionId":"nobody"}`)
	writeFile(t, filepath.Join(dir, "tasks", "session-cafebabe", "1.json"), "{}")
	age(t, filepath.Join(dir, "teams"))
	list, err := ScanOrphansInfo(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, o := range list.Orphans {
		names = append(names, o.Kind.String()+"/"+o.Name)
	}
	if strings.Join(names, ",") != "teams/session-87654321" {
		t.Errorf("orphans = %v", names)
	}
	if list.Recent != 1 {
		t.Errorf("recent = %d, want the fresh tasks entry counted", list.Recent)
	}
	plain, _ := ScanOrphans(dir)
	if len(plain) != 1 {
		t.Errorf("ScanOrphans = %d entries", len(plain))
	}
}

func TestSessionFieldsAreStrippedOfTerminalControls(t *testing.T) {
	dir := t.TempDir()
	osc := "\x1b]52;c;ZXZpbA==\x07\x1b[2J\u009b31m"
	enc := func(s string) string {
		return strings.NewReplacer("\x1b", `\u001b`, "\x07", `\u0007`, "\u009b", `\u009b`).Replace(s)
	}
	writeSession(t, dir, rvA,
		`{"type":"user","timestamp":"2026-06-01T10:00:00.000Z","cwd":"/tmp/`+enc(osc)+`","gitBranch":"b`+enc(osc)+`","message":{"role":"user","content":"p `+enc(osc)+`"}}`,
		`{"type":"custom-title","customTitle":"t `+enc(osc)+`","sessionId":"`+rvA+`"}`)
	s := sessionByID(scanSessions(t, dir), rvA)
	for name, v := range map[string]string{"Title": s.Title, "Cwd": s.Cwd, "LastCwd": s.LastCwd, "GitBranch": s.GitBranch, "FirstPrompt": s.FirstPrompt} {
		if v == "" || strings.ContainsAny(v, "\x1b\x07\u009b") {
			t.Errorf("%s = %q", name, v)
		}
	}
	if got := CleanTitle("a\x1b]0;x\x07\tb\n c"); strings.ContainsAny(got, "\x1b\x07\t\n") {
		t.Errorf("CleanTitle = %q", got)
	}
}

func TestRedactAllowsHardLinksWithinTheSession(t *testing.T) {
	skipOnWindows(t)
	f := newRedactFixture(t)
	hist := filepath.Join(f.dir, "file-history", f.id)
	if err := os.Link(filepath.Join(hist, "abc123@v1"), filepath.Join(hist, "abc123@v2")); err != nil {
		t.Fatal(err)
	}
	res := Redact(t.Context(), f.dir, f.sessions[0], defaultOpt())
	if res.Skipped[SkipHardLinked] != 0 || len(res.Failed) != 0 {
		t.Fatalf("result = %+v", res)
	}
	for _, name := range []string{"abc123@v1", "abc123@v2"} {
		if b, _ := os.ReadFile(filepath.Join(hist, name)); strings.Contains(string(b), f.aws) {
			t.Errorf("%s still holds the key", name)
		}
	}
}
