package store

import (
	"cc-resume/internal/secrets"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	idLive = "99999999-0000-4000-8000-000000000009"
	idDeco = "88888888-0000-4000-8000-000000000008"
)

func ageTree(t *testing.T, dir string) {
	t.Helper()
	age(t, dir)
}

func writeLive(t *testing.T, dir, id string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": id})
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "sessions", "live.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// orphanFixture holds one live-looking session with an old file-history
// directory; without the transcript list the directory looks orphaned.
func orphanFixture(t *testing.T) (dir, hist string) {
	t.Helper()
	dir = t.TempDir()
	writeSession(t, dir, idLive, userLine("hello"))
	hist = filepath.Join(dir, "file-history", idLive)
	os.MkdirAll(hist, 0o755)
	os.WriteFile(filepath.Join(hist, "f@v1"), []byte("x\n"), 0o644)
	ageTree(t, dir)
	return dir, hist
}

func TestScanOrphansWithoutTranscriptsListsEveryCandidateAndSaysSo(t *testing.T) {
	dir, _ := orphanFixture(t)
	os.RemoveAll(filepath.Join(dir, "projects"))
	os.MkdirAll(filepath.Join(dir, "projects"), 0o755)
	r, err := ScanOrphansInfo(dir)
	if err != nil || len(r.Orphans) != 1 || !r.NoSessions {
		t.Fatalf("scan = %+v err=%v", r, err)
	}
}

func TestScanOrphansRefusesWhenProjectsIsUnreadable(t *testing.T) {
	skipOnWindows(t)
	dir, _ := orphanFixture(t)
	proj := filepath.Join(dir, "projects")
	os.Chmod(proj, 0)
	defer os.Chmod(proj, 0o755)
	if _, err := ScanOrphans(dir); err == nil || !strings.Contains(err.Error(), "cannot read projects/: orphans not computed") {
		t.Fatalf("err=%v", err)
	}
}

func TestDeleteOrphansRefusesWhenProjectsIsUnreadable(t *testing.T) {
	skipOnWindows(t)
	dir, hist := orphanFixture(t)
	list, err := ScanOrphans(dir)
	if err != nil || len(list) != 0 {
		t.Fatalf("healthy scan: %v %v", list, err)
	}
	proj := filepath.Join(dir, "projects")
	os.Chmod(proj, 0)
	defer os.Chmod(proj, 0o755)
	o := Orphan{Kind: OrphanFileHistory, Path: hist, Name: idLive}
	removed, _, err := DeleteOrphans(dir, []Orphan{o})
	if err == nil || len(removed) != 0 {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if _, e := os.Lstat(hist); e != nil {
		t.Error("the history of a live session was removed")
	}
}

func TestScanSessionsKeepsRunningWithoutProjects(t *testing.T) {
	dir := t.TempDir()
	list, err := Scan(Options{ClaudeDir: dir})
	if err != nil || len(list) != 0 {
		t.Fatalf("fresh install: %v %v", list, err)
	}
	if l, err := ScanOrphans(dir); err != nil || len(l) != 0 {
		t.Fatalf("fresh install orphans: %v %v", l, err)
	}
}

func TestIndexCacheHoldsNoSecretsAndIsPrivate(t *testing.T) {
	dir := t.TempDir()
	key := fakeAWS(61)
	rec := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }
	path := writeSession(t, dir, idParent,
		rec(map[string]any{"type": "user", "timestamp": "2026-06-01T10:00:00.000Z", "cwd": "/tmp/p", "message": map[string]any{"role": "user", "content": "first " + key}}),
		rec(map[string]any{"type": "ai-title", "aiTitle": "ai " + key}),
		rec(map[string]any{"type": "custom-title", "customTitle": "custom " + key}),
		rec(map[string]any{"type": "last-prompt", "lastPrompt": "last " + key}))
	_ = path
	cacheDir := filepath.Join(t.TempDir(), "cc-resume")
	cache := filepath.Join(cacheDir, "index.json")
	for i := range 2 { // the second run rewrites the file over an existing one
		if _, err := Scan(Options{ClaudeDir: dir, CacheFile: cache}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			os.Chmod(cache, 0o644)
			os.Chmod(cacheDir, 0o755)
		}
	}
	b, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), key) || strings.Contains(string(b), key[4:]) {
		t.Error("the index cache holds a secret in clear text")
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(cache); !permIs(st.Mode(), 0o600) {
			t.Errorf("cache file mode = %v", st.Mode().Perm())
		}
		if st, _ := os.Stat(cacheDir); runtime.GOOS != "windows" && st.Mode().Perm() != 0o700 {
			t.Errorf("cache dir mode = %v", st.Mode().Perm())
		}
	}
}

func TestSessionMetadataIsMasked(t *testing.T) {
	dir := t.TempDir()
	key := fakeAWS(62)
	rec := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }
	cases := map[string][]string{
		"first prompt": {rec(map[string]any{"type": "user", "timestamp": "2026-06-01T10:00:00.000Z", "message": map[string]any{"role": "user", "content": "first " + key}})},
		"ai title":     {userLine("x"), rec(map[string]any{"type": "ai-title", "aiTitle": "ai " + key})},
		"custom title": {userLine("x"), rec(map[string]any{"type": "custom-title", "customTitle": "custom " + key})},
		"last prompt":  {userLine("x"), rec(map[string]any{"type": "last-prompt", "lastPrompt": "last " + key})},
	}
	i := 0
	for name, lines := range cases {
		id := "7777777" + string(rune('0'+i)) + "-0000-4000-8000-000000000007"
		i++
		writeSessionIn(t, dir, "-p"+name[:1], id, lines...)
	}
	// a custom-title.json next to a session
	fileID := "66666666-0000-4000-8000-000000000006"
	writeSessionIn(t, dir, "-pf", fileID, userLine("x"))
	sd := filepath.Join(dir, "projects", "-pf", fileID)
	os.MkdirAll(sd, 0o755)
	os.WriteFile(filepath.Join(sd, "custom-title.json"), []byte(`{"customTitle":"file `+key+`"}`), 0o644)
	list, err := Scan(Options{ClaudeDir: dir})
	if err != nil || len(list) != 5 {
		t.Fatalf("%v %d", err, len(list))
	}
	for _, s := range list {
		for _, v := range []string{s.Title, s.FirstPrompt, s.LastPrompt} {
			if strings.Contains(v, key) || strings.ContainsAny(v, secrets.MarkOpen+secrets.MarkClose) {
				t.Errorf("session %s shows %q", s.ID, v)
			}
		}
	}
}

func globDirs(t *testing.T) (parent, real, decoy string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot hold * or ?, so no Claude directory can carry glob metacharacters")
	}
	parent = t.TempDir()
	real = filepath.Join(parent, "cl[ab]ude*")
	decoy = filepath.Join(parent, "claude")
	return
}

func TestGlobMetacharactersInClaudeDirAreLiteral(t *testing.T) {
	_, real, decoy := globDirs(t)
	writeSession(t, real, idParent, userLine("real"))
	writeSessionIn(t, decoy, "-p", idDeco, userLine("decoy"))
	writeRec(t, filepath.Join(real, "projects", "-p", idParent, "subagents", "agent-a.jsonl"), "sub")
	os.MkdirAll(filepath.Join(real, "projects", "-p", "memory"), 0o755)
	os.WriteFile(filepath.Join(real, "projects", "-p", "memory", "m.md"), []byte("---\nname: m\n---\nbody"), 0o644)
	os.MkdirAll(filepath.Join(decoy, "projects", "-p", "memory"), 0o755)
	os.WriteFile(filepath.Join(decoy, "projects", "-p", "memory", "d.md"), []byte("---\nname: d\n---\nbody"), 0o644)
	os.MkdirAll(filepath.Join(real, "file-history", idF), 0o755)
	os.WriteFile(filepath.Join(real, "file-history", idF, "f"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(decoy, "file-history", "abababab-0000-4000-8000-0000000000ab"), 0o755)
	os.WriteFile(filepath.Join(decoy, "file-history", "abababab-0000-4000-8000-0000000000ab", "f"), []byte("x"), 0o644)
	writeLive(t, decoy, idDeco)
	ageTree(t, real)
	ageTree(t, decoy)

	list, err := Scan(Options{ClaudeDir: real})
	if err != nil || len(list) != 1 || list[0].ID != idParent {
		t.Fatalf("scan = %v, %v", list, err)
	}
	if list[0].Subagents != 1 || len(ListSubagents(list[0])) != 1 {
		t.Errorf("subagents = %d", list[0].Subagents)
	}
	if live := LiveSessions(real); len(live) != 0 {
		t.Errorf("live = %v", live)
	}
	orph, err := ScanOrphans(real)
	if err != nil || len(orph) != 1 || orph[0].Name != idF {
		t.Errorf("orphans = %v, %v", orph, err)
	}
	mems, err := ScanMemories(real, list)
	if err != nil || len(mems) != 1 || mems[0].File != "m.md" {
		t.Errorf("memories = %v, %v", mems, err)
	}
	if files := secretFiles(list[0]); len(files) != 2 {
		t.Errorf("secret files = %d", len(files))
	}
	for _, c := range ScanCategories(real) {
		if c.Name == "Transcripts" && c.Files != 1 {
			t.Errorf("transcripts = %d", c.Files)
		}
	}
	if o := newIDIndex(real, nil); len(o.dirs) != 1 {
		t.Errorf("id index = %v", o.dirs)
	}
}

func TestMemoryRemovalChecksPlannedIdentity(t *testing.T) {
	dir := copyTree(t)
	m := scanMems(t, dir)
	mem := m["-tmp-demo/user_role.md"]
	plan, err := PlanMemoryDelete(dir, []Memory{mem})
	if err != nil {
		t.Fatal(err)
	}
	// a different file takes the name after planning
	repl := mem.Path + ".new"
	os.WriteFile(repl, []byte("new content\n"), 0o644)
	if err := os.Rename(repl, mem.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyMemoryPlan(dir, plan); err == nil || !strings.Contains(err.Error(), "changed since planning") {
		t.Errorf("err = %v", err)
	}
	if b, err := os.ReadFile(mem.Path); err != nil || string(b) != "new content\n" {
		t.Errorf("replacement was removed: %q %v", b, err)
	}
}

func TestRenameTitleFileChecksIdentityBeforeReplacing(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("hello"))
	sessDir := filepath.Join(filepath.Dir(path), idParent)
	os.MkdirAll(sessDir, 0o755)
	file := filepath.Join(sessDir, "custom-title.json")
	os.WriteFile(file, []byte(`{"customTitle":"old"}`), 0o600)
	s := scan(t, dir)[idParent]
	beforeTitleRename = func() {
		os.WriteFile(file+".other", []byte(`{"customTitle":"theirs"}`), 0o600)
		os.Rename(file+".other", file)
	}
	defer func() { beforeTitleRename = nil }()
	err := Rename(dir, s, "mine")
	if err == nil {
		t.Fatal("a replaced title file was overwritten")
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "theirs") {
		t.Errorf("file = %q", b)
	}
	ents, _ := os.ReadDir(sessDir)
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temporary file left: %s", e.Name())
		}
	}
}

func TestDeleteStopsWhenSessionBecomesLiveMidway(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("hello"))
	os.MkdirAll(filepath.Join(filepath.Dir(path), idParent), 0o755)
	for _, d := range []string{"file-history", "session-env"} {
		os.MkdirAll(filepath.Join(dir, d, idParent), 0o755)
	}
	ageTree(t, dir)
	all, _ := Scan(Options{ClaudeDir: dir})
	plan, err := PlanDelete(dir, all[0], all)
	if err != nil || len(plan.Targets) != 4 {
		t.Fatalf("plan: %v (%d targets)", err, len(plan.Targets))
	}
	afterDeleteTarget = func(string) { writeLive(t, dir, idParent) }
	defer func() { afterDeleteTarget = nil }()
	err = Delete(dir, plan)
	if err == nil || !strings.Contains(err.Error(), "became live") {
		t.Fatalf("err = %v", err)
	}
	if _, e := os.Lstat(plan.Targets[0].Path); e == nil {
		t.Error("the first target should have been removed before the session became live")
	}
	for _, tg := range plan.Targets[1:] {
		if _, e := os.Lstat(tg.Path); e != nil {
			t.Errorf("%s was removed after the session became live", tg.Path)
		}
	}
}

func TestDeleteDropsSharedDataWhenAnotherSessionAppears(t *testing.T) {
	for name, other := range map[string]struct{ proj, id string }{
		"same id elsewhere":   {"-q", idParent},
		"same 8-hex prefix":   {"-p", "11111111-1111-4000-8000-000000000001"},
		"prefix in a project": {"-q", "11111111-2222-4000-8000-000000000002"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeSession(t, dir, idParent, userLine("hello"))
			hist := filepath.Join(dir, "file-history", idParent)
			env := filepath.Join(dir, "session-env", idParent)
			tasks := filepath.Join(dir, "tasks", "session-11111111")
			for _, d := range []string{hist, env, tasks} {
				os.MkdirAll(d, 0o755)
				os.WriteFile(filepath.Join(d, "f"), []byte("x"), 0o644)
			}
			ageTree(t, dir)
			all, _ := Scan(Options{ClaudeDir: dir})
			plan, err := PlanDelete(dir, all[0], all)
			if err != nil || len(plan.Targets) != 4 {
				t.Fatalf("plan: %v %d", err, len(plan.Targets))
			}
			writeSessionIn(t, dir, other.proj, other.id, userLine("other"))
			res, err := DeleteChecked(dir, plan)
			if err != nil {
				t.Fatal(err)
			}
			if !res.SharedKept {
				t.Error("DeleteChecked did not report the kept shared data")
			}
			if _, e := os.Lstat(tasks); e != nil {
				t.Error("tasks were removed")
			}
			if name != "same 8-hex prefix" && name != "prefix in a project" {
				for _, d := range []string{hist, env} {
					if _, e := os.Lstat(d); e != nil {
						t.Errorf("%s was removed", d)
					}
				}
			}
		})
	}
}

func TestRecencyGuard(t *testing.T) {
	defer func(w time.Duration) { RecentWindow = w; now = time.Now }(RecentWindow)
	RecentWindow = time.Minute
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("hello"))
	sd := filepath.Join(filepath.Dir(path), idParent, "tool-results")
	os.MkdirAll(sd, 0o755)
	os.WriteFile(filepath.Join(sd, "r.txt"), []byte("x"), 0o644)
	base := time.Now()
	set := func(p string, ago time.Duration) { os.Chtimes(p, base.Add(-ago), base.Add(-ago)) }
	set(path, 10*time.Minute)
	set(filepath.Join(sd, "r.txt"), 10*time.Minute)
	set(sd, 10*time.Minute)
	set(filepath.Dir(sd), 10*time.Minute)
	now = func() time.Time { return base }
	s := scan(t, dir)[idParent]
	all := []Session{s}
	if RecentlyModified(dir, s) {
		t.Fatal("an old session is recent")
	}
	if _, ok := RecentAge(dir, s); ok {
		t.Fatal("an old session has a recent age")
	}
	plan, _ := PlanDelete(dir, s, all)
	// an owned file touched 30 seconds ago makes the session recent
	set(filepath.Join(sd, "r.txt"), 30*time.Second)
	if !RecentlyModified(dir, s) {
		t.Fatal("a file modified 30s ago is not recent")
	}
	if age, ok := RecentAge(dir, s); !ok || age != 30*time.Second {
		t.Errorf("RecentAge = %v, %v", age, ok)
	}
	if err := Rename(dir, s, "title"); err != ErrRecent {
		t.Errorf("Rename err = %v", err)
	}
	res := Redact(t.Context(), dir, s, RedactOptions{Rules: DefaultRedactRules()})
	if res.Err == "" || !strings.Contains(res.Err, "modified less than a minute ago") {
		t.Errorf("Redact err = %q", res.Err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Error("a refused rename or redaction removed the transcript")
	}
	// viewing is never refused
	if list, err := Scan(Options{ClaudeDir: dir}); err != nil || len(list) != 1 {
		t.Errorf("scan: %v %v", list, err)
	}
	// a minute later the same session is fine
	now = func() time.Time { return base.Add(time.Minute) }
	if RecentlyModified(dir, s) {
		t.Error("still recent after the window")
	}
	if err := Rename(dir, s, "title"); err != nil {
		t.Errorf("Rename after the window: %v", err)
	}
	// a plan made before those writes is refused and removes nothing
	now = func() time.Time { return base }
	if err := Delete(dir, plan); !errors.Is(err, ErrChangedSincePlan) {
		t.Errorf("stale plan: Delete err = %v", err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("a stale plan removed the transcript")
	}
	// a delete is not refused while the session is recent
	fresh, _ := Scan(Options{ClaudeDir: dir})
	plan, _ = PlanDelete(dir, fresh[0], fresh)
	if err := Delete(dir, plan); err != nil {
		t.Errorf("Delete err = %v", err)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Error("a recent session was not deleted")
	}
}

func TestRedactSameIDInTwoProjectsProcessesBothCopies(t *testing.T) {
	dir := t.TempDir()
	key1, key2 := fakeAWS(71), fakeAWS(72)
	writeSessionIn(t, dir, "-pa", idParent, userLine("k "+key1))
	writeSessionIn(t, dir, "-pb", idParent, userLine("k "+key2))
	ageTree(t, dir)
	all, _ := Scan(Options{ClaudeDir: dir})
	if len(all) != 2 {
		t.Fatalf("sessions = %d", len(all))
	}
	plan := PlanRedact(dir, all, all)
	res := plan.Run(t.Context(), RedactOptions{Rules: DefaultRedactRules()})
	if len(res) != 2 {
		t.Fatalf("results = %d", len(res))
	}
	for _, p := range []string{"-pa", "-pb"} {
		b, _ := os.ReadFile(filepath.Join(dir, "projects", p, idParent+".jsonl"))
		if strings.Contains(string(b), key1) || strings.Contains(string(b), key2) {
			t.Errorf("%s was not redacted", p)
		}
	}
}

func TestSecretsCacheUsesPerInstallKey(t *testing.T) {
	dir, _, shared, _ := secretClaudeDir(t)
	cacheDir := filepath.Join(t.TempDir(), "cc-resume")
	cache := filepath.Join(cacheDir, "secrets.json")
	hashes := func() map[string]bool {
		out := map[string]bool{}
		for _, rep := range scanAll(t, dir, cache) {
			for _, f := range rep.Findings {
				out[f.Hash] = true
			}
		}
		return out
	}
	h1 := hashes()
	plain := sha256.Sum256([]byte(shared))
	if len(h1) == 0 || h1[hex.EncodeToString(plain[:])] {
		t.Fatalf("hashes = %v", h1)
	}
	keyFile := filepath.Join(cacheDir, "secrets.key")
	st, err := os.Stat(keyFile)
	if err != nil || st.Size() != 32 {
		t.Fatalf("key file: %v %v", st, err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("key mode = %v", st.Mode().Perm())
	}
	b1, _ := os.ReadFile(keyFile)
	h1b := hashes()
	for h := range h1 {
		if !h1b[h] {
			t.Error("the hashes changed although the key did not")
		}
	}
	if b2, _ := os.ReadFile(keyFile); string(b1) != string(b2) {
		t.Error("the key was rewritten")
	}
	os.Remove(keyFile)
	h2 := hashes()
	for h := range h2 {
		if h1[h] {
			t.Errorf("a stale hash survived the key change")
		}
	}
	if b3, _ := os.ReadFile(keyFile); string(b3) == string(b1) || len(b3) != 32 {
		t.Error("the key was not regenerated")
	}
}

// The recency guard refuses files younger than a minute, which every fixture
// of this package is; the tests of the guard enable it themselves.
func TestMain(m *testing.M) {
	RecentWindow = 0
	domainsFile = func() string { return "" }
	os.Exit(m.Run())
}
