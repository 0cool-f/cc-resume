package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func allSessions(m map[string]Session) []Session {
	var list []Session
	for _, s := range m {
		list = append(list, s)
	}
	return list
}

func TestRenameLeavesNothingChangedWhenTheTitleFileCannotBeWritten(t *testing.T) {
	skipOnWindows(t)
	dir := copyTree(t)
	s := scan(t, dir)[idD]
	sessDir := filepath.Join(filepath.Dir(s.JSONLPath), idD)
	title := filepath.Join(sessDir, "custom-title.json")
	beforeT, _ := os.ReadFile(title)
	beforeJ, _ := os.ReadFile(s.JSONLPath)
	os.Chmod(sessDir, 0o555) // no temporary file can be created next to the title file
	defer os.Chmod(sessDir, 0o755)
	if err := Rename(dir, s, "brand new title"); err == nil {
		t.Fatal("rename succeeded in a read-only directory")
	}
	if after, _ := os.ReadFile(s.JSONLPath); string(after) != string(beforeJ) {
		t.Error("the transcript was appended although the title file could not be written")
	}
	if after, _ := os.ReadFile(title); string(after) != string(beforeT) {
		t.Error("the title file changed")
	}
}

func TestRenameRestoresTheTitleFileWhenTheAppendFails(t *testing.T) {
	dir := copyTree(t)
	s := scan(t, dir)[idD]
	title := filepath.Join(filepath.Dir(s.JSONLPath), idD, "custom-title.json")
	before, _ := os.ReadFile(title)
	beforeAppend = func() error { return errors.New("disk full") }
	defer func() { beforeAppend = nil }()
	err := Rename(dir, s, "brand new title")
	if err == nil {
		t.Fatal("no error")
	}
	if after, _ := os.ReadFile(title); string(after) != string(before) {
		t.Errorf("the title file was not restored: %q", after)
	}
}

func TestMetadataIsStrippedBeforeItIsMasked(t *testing.T) {
	dir := copyTree(t)
	key := fakeAWS(7)
	id := "99999999-0000-4000-8000-000000000009"
	line := `{"type":"user","timestamp":"2026-06-01T10:00:00.000Z","cwd":"/tmp/demo","sessionId":"` + id +
		`","message":{"role":"user","content":"deploy with ` + key[:10] + `\u0007` + key[10:] + ` now"}}` + "\n"
	os.WriteFile(filepath.Join(dir, "projects", "-tmp-demo", id+".jsonl"), []byte(line), 0o644)
	s := scan(t, dir)[id]
	for _, f := range []string{s.Title, s.FirstPrompt, s.LastPrompt} {
		if strings.Contains(f, key) {
			t.Errorf("a key split by a control character is shown: %q", f)
		}
	}
	if !strings.Contains(s.FirstPrompt, "AKIA") {
		t.Errorf("first prompt = %q", s.FirstPrompt)
	}
}

func TestMemoryAndSubagentTextIsMasked(t *testing.T) {
	dir := copyTree(t)
	key := fakeAWS(8)
	mem := filepath.Join(dir, "projects", "-tmp-demo", "memory", "user_role.md")
	os.WriteFile(mem, []byte("---\nname: role "+key+"\ndescription: key "+key+"\ntype: user\n---\nthe key is "+key+"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "projects", "-tmp-demo", "memory", IndexFile), []byte("- [r](user_role.md) "+key+"\n"), 0o644)
	m := scanMems(t, dir)
	for k, e := range m {
		for _, f := range []string{e.Name, e.Description, e.Body, e.Type} {
			if strings.Contains(f, key) {
				t.Errorf("%s shows a key: %q", k, f)
			}
		}
	}
	sub := filepath.Join(dir, "projects", "-tmp-demo", idD, "subagents")
	os.WriteFile(filepath.Join(sub, "agent-1.meta.json"), []byte(`{"agentType":"Explore `+key+`","name":"n `+key+`","description":"use `+key+`"}`), 0o644)
	for _, a := range ListSubagents(scan(t, dir)[idD]) {
		for _, f := range []string{a.Type, a.Name, a.Description, a.Label()} {
			if strings.Contains(f, key) {
				t.Errorf("subagent field shows a key: %q", f)
			}
		}
	}
}

func TestDeleteReportsWhatWasActuallyFreed(t *testing.T) {
	dir := copyTree(t)
	all := scan(t, dir)
	plan, err := PlanDelete(dir, all[idD], allSessions(all))
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "projects", "-tmp-other") // another copy of the id appears after planning
	os.MkdirAll(other, 0o755)
	b, _ := os.ReadFile(all[idD].JSONLPath)
	os.WriteFile(filepath.Join(other, idD+".jsonl"), b, 0o644)
	res, err := DeleteChecked(dir, plan)
	if err != nil {
		t.Fatal(err)
	}
	var removed int64
	for _, tg := range plan.Targets {
		if _, e := os.Lstat(tg.Path); e != nil {
			removed += tg.Size
		}
	}
	if !res.SharedKept || res.Freed != removed || res.Freed >= plan.Total() {
		t.Errorf("SharedKept=%v Freed=%d removed=%d plan total=%d", res.SharedKept, res.Freed, removed, plan.Total())
	}
}

func TestDeleteFreedCountsOnlyWhatIsGoneAfterAFailure(t *testing.T) {
	skipOnWindows(t)
	dir := copyTree(t)
	all := scan(t, dir)
	fh := filepath.Join(dir, "file-history", idD)
	os.MkdirAll(filepath.Join(fh, "sub"), 0o755)
	os.WriteFile(filepath.Join(fh, "sub", "f"), []byte("0123456789"), 0o644)
	os.Chmod(filepath.Join(fh, "sub"), 0o555)
	defer os.Chmod(filepath.Join(fh, "sub"), 0o755)
	plan, err := PlanDelete(dir, all[idD], allSessions(all))
	if err != nil {
		t.Fatal(err)
	}
	res, err := DeleteChecked(dir, plan)
	if err == nil {
		t.Fatal("no error")
	}
	if res.Freed <= 0 || res.Freed > plan.Total()-10 {
		t.Errorf("Freed=%d, plan total=%d (10 bytes could not be removed)", res.Freed, plan.Total())
	}
}

func TestRecencyGuardCoversTasksAndTeams(t *testing.T) {
	dir := copyTree(t)
	all := scan(t, dir)
	RecentWindow = 60 * time.Second
	defer func() { RecentWindow = 0 }()
	s := all[idD]
	if RecentlyModified(dir, s) {
		t.Fatal("an idle session is recent")
	}
	now := time.Now()
	os.Chtimes(filepath.Join(dir, "tasks", "session-dddddddd", "1.json"), now, now)
	if !RecentlyModified(dir, s) {
		t.Error("a task file written just now does not make the session recent")
	}
}

func TestFutureTimestampsDoNotMakeASessionRecent(t *testing.T) {
	dir := copyTree(t)
	all := scan(t, dir)
	RecentWindow = 60 * time.Second
	defer func() { RecentWindow = 0 }()
	s := all[idD]
	future := time.Now().Add(2 * time.Hour)
	os.Chtimes(s.JSONLPath, future, future)
	if RecentlyModified(dir, s) {
		t.Error("a file dated in the future blocks the session forever")
	}
	if n := FutureTimestamps(dir, s); n != 1 {
		t.Errorf("FutureTimestamps = %d, want 1", n)
	}
	soon := time.Now().Add(2 * time.Minute) // inside the allowed skew: counts as a fresh write
	os.Chtimes(s.JSONLPath, soon, soon)
	if !RecentlyModified(dir, s) || FutureTimestamps(dir, s) != 0 {
		t.Error("a modification time within the skew is not treated as recent")
	}
}

func TestUnreadableProjectDirectoryKeepsSharedData(t *testing.T) {
	skipOnWindows(t)
	dir := copyTree(t)
	all := scan(t, dir)
	other := filepath.Join(dir, "projects", "-tmp-other")
	os.MkdirAll(other, 0o755)
	b, _ := os.ReadFile(all[idD].JSONLPath)
	os.WriteFile(filepath.Join(other, idD+".jsonl"), b, 0o644)
	os.Chmod(other, 0)
	defer os.Chmod(other, 0o755)
	plan, err := PlanDelete(dir, all[idD], allSessions(all))
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range plan.Targets {
		for _, shared := range []string{"file-history", "session-env", "tasks", "teams"} {
			if strings.Contains(tg.Path, string(filepath.Separator)+shared+string(filepath.Separator)) {
				t.Errorf("%s is planned although a project directory could not be read", tg.Path)
			}
		}
	}
	if !plan.SharedKept || plan.Unreadable != 1 {
		t.Errorf("SharedKept=%v Unreadable=%d", plan.SharedKept, plan.Unreadable)
	}
}

func TestScanCountsUnreadableProjectDirectories(t *testing.T) {
	skipOnWindows(t)
	dir := copyTree(t)
	bad := filepath.Join(dir, "projects", "-tmp-bad")
	os.MkdirAll(bad, 0o755)
	os.Chmod(bad, 0)
	defer os.Chmod(bad, 0o755)
	res, err := ScanDetailed(Options{ClaudeDir: dir})
	if err != nil || res.Unreadable != 1 || len(res.Sessions) == 0 {
		t.Errorf("unreadable=%d sessions=%d err=%v", res.Unreadable, len(res.Sessions), err)
	}
}

func TestSymlinkedProjectsDirectoryStillAllowsDeleteAndRename(t *testing.T) {
	skipOnWindows(t)
	dir := copyTree(t)
	ext := t.TempDir()
	os.Rename(filepath.Join(dir, "projects"), filepath.Join(ext, "projects"))
	if err := os.Symlink(filepath.Join(ext, "projects"), filepath.Join(dir, "projects")); err != nil {
		t.Skip(err)
	}
	all := scan(t, dir)
	if len(all) == 0 {
		t.Fatal("no sessions listed")
	}
	if err := Rename(dir, all[idB], "renamed through a symlink"); err != nil {
		t.Errorf("Rename: %v", err)
	}
	plan, err := PlanDelete(dir, all[idD], allSessions(all))
	if err != nil {
		t.Fatalf("PlanDelete: %v", err)
	}
	if _, err := DeleteChecked(dir, plan); err != nil {
		t.Fatalf("DeleteChecked: %v", err)
	}
	if _, err := os.Lstat(all[idD].JSONLPath); err == nil {
		t.Error("the transcript is still there")
	}
}

func TestSecretsCacheIsNotSavedUnderAnotherKey(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "secrets.json")
	proj := t.TempDir()
	var sessions []Session
	for i, id := range []string{idA, idB, idC} {
		p := filepath.Join(proj, "projects", "-p", id+".jsonl")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(`{"type":"user","message":{"content":"k `+fakeAWS(int64(40+i))+`"}}`+"\n"), 0o644)
		sessions = append(sessions, Session{ID: id, ProjectDir: "-p", JSONLPath: p})
	}
	keyFile := filepath.Join(dir, hashKeyFile)
	useHashKey(cache)
	first := true
	ScanSecrets(t.Context(), sessions, SecretOptions{CacheFile: cache, Workers: 1}, func(SecretEvent) {
		if first { // the key file disappears while the scan is running
			first = false
			os.Remove(keyFile)
			loadSecretCache(cache) // another reader installs a new key
		}
	})
	b, err := os.ReadFile(cache)
	if err != nil {
		return // nothing saved is fine
	}
	var f secretCacheFile
	if json.Unmarshal(b, &f) != nil {
		t.Fatal("unreadable cache")
	}
	if id := keyFileID(cache); f.KeyID != "" && f.KeyID != id {
		t.Errorf("cache labelled %s, key file holds %s", f.KeyID, id)
	}
}

func TestHashKeyFileOpenToOthersIsReplaced(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	cache := filepath.Join(dir, "secrets.json")
	first := useHashKey(cache)
	keyFile := filepath.Join(dir, hashKeyFile)
	if err := os.Chmod(keyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	second := useHashKey(cache)
	if second == "" || second == first {
		t.Errorf("a key readable by others was kept (%q then %q)", first, second)
	}
	if st, _ := os.Stat(keyFile); st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
}

func TestCachesFollowTheRuleSet(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "index.json")
	saveCache(cache, map[string]cacheEntry{"/x": {Size: 1}})
	if len(loadCache(cache)) != 1 {
		t.Fatal("the cache does not round-trip")
	}
	b, _ := os.ReadFile(cache)
	var f cacheFile
	json.Unmarshal(b, &f)
	f.Rules = "another-rule-set"
	b, _ = json.Marshal(f)
	os.WriteFile(cache, b, 0o600)
	if loadCache(cache) != nil {
		t.Error("an index cache built with another rule set was used")
	}
}

func TestReadLinesSkipsAndCountsOversizedLines(t *testing.T) {
	if runtime.GOARCH == "386" {
		t.Skip("needs memory")
	}
	p := filepath.Join(t.TempDir(), "x.jsonl")
	big := strings.Repeat("a", MaxLine+10)
	os.WriteFile(p, []byte("one\n"+big+"\ntwo\n"), 0o644)
	var got []string
	n, err := ReadLinesCounted(p, func(l []byte) bool { got = append(got, strings.TrimSpace(string(l))); return true })
	if err != nil || n != 1 || len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Errorf("n=%d got=%v err=%v", n, got, err)
	}
}

func TestSearchCountsOversizedLines(t *testing.T) {
	dir := copyTree(t)
	all := scan(t, dir)
	p := all[idB].JSONLPath
	orig, _ := os.ReadFile(p)
	os.WriteFile(p, append([]byte(strings.Repeat("a", MaxLine+10)+"\n"), orig...), 0o644)
	hits, n := SearchContentCounted(t.Context(), allSessions(all), "NEEDLE-word")
	if n != 1 || !hits[all[idB].Key()] {
		t.Errorf("hits=%v tooLarge=%d", hits, n)
	}
}

func TestLockPathIsInsideTheClaudeDirectory(t *testing.T) {
	if got := LockPath("/x/.claude"); got != filepath.Join("/x/.claude", ".cc-resume.lock") {
		t.Errorf("LockPath = %q", got)
	}
}
