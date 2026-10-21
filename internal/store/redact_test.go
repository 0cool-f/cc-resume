package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// redactFixture is a session whose main transcript, subagent, tool result and
// file-history snapshot all hold secrets generated for the test.
type redactFixture struct {
	dir, id, proj string
	aws, aws2     string
	pem           string
	sessions      []Session
}

func newRedactFixture(t *testing.T) redactFixture {
	t.Helper()
	dir := t.TempDir()
	f := redactFixture{dir: dir, id: "22222222-0000-4000-8000-000000000002", aws: fakeAWS(11), aws2: fakeAWS(12)}
	body := fakeAWS(13)[4:] + fakeAWS(14)[4:] + fakeAWS(15)[4:] + fakeAWS(16)[4:]
	f.pem = "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n" + body + "\n-----END RSA PRIVATE KEY-----"
	f.proj = filepath.Join(dir, "projects", "-tmp-x")
	writeRec(t, filepath.Join(f.proj, f.id+".jsonl"), "first "+f.aws, "nothing to see", "key "+f.aws+" and "+f.pem)
	writeRec(t, filepath.Join(f.proj, f.id, "subagents", "agent-a.jsonl"), "sub "+f.aws)
	tr := filepath.Join(f.proj, f.id, "tool-results")
	os.MkdirAll(tr, 0o755)
	os.WriteFile(filepath.Join(tr, "r.txt"), []byte("x\nkey "+f.aws2+"\n"), 0o644)
	hist := filepath.Join(dir, "file-history", f.id)
	os.MkdirAll(hist, 0o755)
	os.WriteFile(filepath.Join(hist, "abc123@v1"), []byte("AWS="+f.aws+"\n"), 0o640)
	os.WriteFile(filepath.Join(hist, "blob@v1"), []byte("\x00\x01 "+f.aws), 0o644)
	f.sessions = scanSessions(t, dir)
	return f
}

func scanSessions(t *testing.T, dir string) []Session {
	t.Helper()
	s, err := Scan(Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func defaultOpt() RedactOptions { return RedactOptions{Rules: DefaultRedactRules()} }

func TestScanSecretsFileHistory(t *testing.T) {
	f := newRedactFixture(t)
	rep := scanAll(t, f.dir, "")[f.id]
	var hist *SecretFileCount
	for i := range rep.Files {
		if rep.Files[i].File == "file-history/abc123@v1" {
			hist = &rep.Files[i]
		}
		if strings.Contains(rep.Files[i].File, "blob@v1") {
			t.Error("a binary file-history file must not be scanned")
		}
	}
	if hist == nil || hist.Rules["aws-access-key-id"] != 1 {
		t.Fatalf("file-history file missing from %+v", rep.Files)
	}
	var shared SecretFinding
	for _, fd := range rep.Findings {
		if fd.Masked == f.aws[:4]+"…"+f.aws[len(f.aws)-2:] {
			shared = fd
		}
	}
	found := false
	for _, w := range shared.Where {
		found = found || w.File == "file-history/abc123@v1"
	}
	if !found || shared.Count != 4 {
		t.Errorf("shared finding = %+v", shared)
	}
	if got := WhereLabel("file-history/abc123@v1"); got != "file-history/abc123@v1" {
		t.Errorf("label = %q", got)
	}
}

func TestScanSecretsSkipsSymlinks(t *testing.T) {
	f := newRedactFixture(t)
	outside := filepath.Join(t.TempDir(), "o.txt")
	os.WriteFile(outside, []byte("k "+fakeAWS(30)), 0o644)
	os.Symlink(outside, filepath.Join(f.dir, "file-history", f.id, "link"))
	for _, rf := range secretFiles(f.sessions[0]) {
		if strings.HasSuffix(rf.path, "link") {
			t.Error("a symlink was listed")
		}
	}
}

func TestSecretCacheVersionBumped(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "secrets.json")
	os.WriteFile(cache, []byte(`{"version":1,"entries":{"x":{"size":1}}}`), 0o600)
	if len(loadSecretCache(cache)) != 0 {
		t.Error("a cache without file-history results must be ignored")
	}
}

func TestRedactAcrossFiles(t *testing.T) {
	f := newRedactFixture(t)
	mainPath := filepath.Join(f.proj, f.id+".jsonl")
	before := readLines(t, mainPath)
	cache := filepath.Join(t.TempDir(), "secrets.json")
	scanAll(t, f.dir, cache)
	opt := defaultOpt()
	opt.SecretsCache = cache

	res := Redact(t.Context(), f.dir, f.sessions[0], opt)
	if res.Err != "" || len(res.Failed) != 0 {
		t.Fatalf("result = %+v", res)
	}
	labels := map[string]int{}
	for _, c := range res.Changed {
		labels[c.File] = c.Values
	}
	want := map[string]int{"": 3, "subagents/agent-a.jsonl": 1, "tool-results/r.txt": 1, "file-history/abc123@v1": 1}
	if fmt.Sprint(labels) != fmt.Sprint(want) {
		t.Errorf("changed = %v, want %v", labels, want)
	}
	if res.Values() != 6 || res.ByRule()["aws-access-key-id"] != 5 || res.ByRule()["private-key"] != 1 {
		t.Errorf("values = %d by rule %v", res.Values(), res.ByRule())
	}
	after := readLines(t, mainPath)
	if after[1] != before[1] {
		t.Error("an untouched line changed")
	}
	// no value remains anywhere, and the binary snapshot is untouched
	filepath.WalkDir(f.dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasSuffix(p, "blob@v1") {
			b, _ := os.ReadFile(p)
			for _, v := range []string{f.aws, f.aws2, f.pem} {
				if strings.Contains(string(b), v) {
					t.Errorf("%s still holds a value", p)
				}
			}
		}
		return nil
	})
	if b, _ := os.ReadFile(filepath.Join(f.dir, "file-history", f.id, "blob@v1")); !strings.Contains(string(b), f.aws) {
		t.Error("the binary snapshot must not be rewritten")
	}
	st, _ := os.Stat(filepath.Join(f.dir, "file-history", f.id, "abc123@v1"))
	if !permIs(st.Mode(), 0o640) {
		t.Errorf("mode = %v", st.Mode())
	}

	// caches: no cleartext, and the rewritten files are rescanned clean
	raw, _ := os.ReadFile(cache)
	for _, v := range []string{f.aws, f.aws2, f.aws[4:16]} {
		if strings.Contains(string(raw), v) {
			t.Fatal("secrets cache holds cleartext")
		}
	}
	rep := scanAll(t, f.dir, cache)[f.id]
	if len(rep.Findings) != 0 || rep.Total != 0 || len(rep.Files) != 0 {
		t.Errorf("rescan after redaction = %+v", rep)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), f.aws) {
		t.Error("result holds cleartext")
	}
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.SplitAfter(string(b), "\n")
}

func TestRedactDryRun(t *testing.T) {
	f := newRedactFixture(t)
	snap := snapshotTree(t, f.dir)
	opt := defaultOpt()
	opt.DryRun = true
	res := Redact(t.Context(), f.dir, f.sessions[0], opt)
	if res.Values() != 6 || len(res.Changed) != 4 {
		t.Errorf("dry run result = %+v", res)
	}
	if snapshotTree(t, f.dir) != snap {
		t.Error("a dry run changed the tree")
	}
}

func snapshotTree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			c, _ := os.ReadFile(p)
			st, _ := os.Stat(p)
			fmt.Fprintf(&b, "%s|%s|%v|%d\n", p, c, st.ModTime().UnixNano(), st.Mode())
		}
		return nil
	})
	return b.String()
}

func TestRedactRefusesLive(t *testing.T) {
	f := newRedactFixture(t)
	snap := snapshotTree(t, f.dir)
	s := f.sessions[0]
	s.Live = true
	res := Redact(t.Context(), f.dir, s, defaultOpt())
	if res.Err == "" || len(res.Changed) != 0 || snapshotTree(t, f.dir) != snap {
		t.Errorf("live session: %+v", res)
	}
}

func TestRedactDefaultRulesExcludeGeneric(t *testing.T) {
	on := DefaultRedactRules()
	if on["generic-assignment"] || !on["private-key"] || !on["aws-access-key-id"] {
		t.Errorf("default rules = %v", on)
	}
	if len(on) != len(RedactRules()) {
		t.Error("every rule must be present in the map")
	}
}

func TestRedactFailureLeavesFileAndOthersProceed(t *testing.T) {
	f := newRedactFixture(t)
	// A password with a lone surrogate escape cannot be located in the raw line.
	hidden := `{"type":"user","message":{"content":"https://deploy:Qw8` + f.aws2[4:] + `\ud800zz@host/x"}}` + "\n"
	sub := filepath.Join(f.proj, f.id, "subagents", "agent-a.jsonl")
	os.WriteFile(sub, []byte(hidden), 0o644)
	res := Redact(t.Context(), f.dir, f.sessions[0], defaultOpt())
	if len(res.Failed) != 1 || res.Failed[0].File != "subagents/agent-a.jsonl" {
		t.Fatalf("failed = %+v", res.Failed)
	}
	if strings.Contains(res.Failed[0].Err, f.aws2) {
		t.Error("error holds cleartext")
	}
	if b, _ := os.ReadFile(sub); string(b) != hidden {
		t.Error("the failed file changed")
	}
	if len(res.Changed) != 3 {
		t.Errorf("other files must still be redacted: %+v", res.Changed)
	}
}

func TestRedactPathSafety(t *testing.T) {
	f := newRedactFixture(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	content := "k " + fakeAWS(40)
	os.WriteFile(outside, []byte(content), 0o644)
	tr := filepath.Join(f.proj, f.id, "tool-results")
	os.Symlink(outside, filepath.Join(tr, "link.txt"))
	// a directory symlink inside the session directory leading out of the tree
	linkDir := filepath.Join(t.TempDir(), "d")
	os.MkdirAll(linkDir, 0o755)
	os.WriteFile(filepath.Join(linkDir, "x.txt"), []byte(content), 0o644)
	os.Symlink(linkDir, filepath.Join(tr, "dir"))

	files, _, err := redactCandidates(f.dir, f.sessions[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, rf := range files {
		if strings.Contains(rf.path, "link.txt") || strings.Contains(rf.path, "/dir/") {
			t.Errorf("unsafe file listed: %s", rf.path)
		}
	}
	Redact(t.Context(), f.dir, f.sessions[0], defaultOpt())
	if b, _ := os.ReadFile(outside); string(b) != content {
		t.Error("a file outside the claude dir was rewritten")
	}
	if b, _ := os.ReadFile(filepath.Join(linkDir, "x.txt")); string(b) != content {
		t.Error("a file behind a directory symlink was rewritten")
	}
	bad := f.sessions[0]
	bad.ID = "../x"
	if res := Redact(t.Context(), f.dir, bad, defaultOpt()); res.Err == "" {
		t.Error("an unusual id must be refused")
	}
}

func TestRedactInvalidatesCaches(t *testing.T) {
	f := newRedactFixture(t)
	sc := filepath.Join(t.TempDir(), "secrets.json")
	ic := filepath.Join(t.TempDir(), "index.json")
	if _, err := Scan(Options{ClaudeDir: f.dir, CacheFile: ic}); err != nil {
		t.Fatal(err)
	}
	scanAll(t, f.dir, sc)
	mainPath := filepath.Join(f.proj, f.id+".jsonl")
	if _, ok := loadSecretCache(sc)[mainPath]; !ok {
		t.Fatal("fixture: no secrets cache entry")
	}
	if _, ok := loadCache(ic)[mainPath]; !ok {
		t.Fatal("fixture: no index cache entry")
	}
	opt := defaultOpt()
	opt.SecretsCache, opt.IndexCache = sc, ic
	Redact(t.Context(), f.dir, f.sessions[0], opt)
	if _, ok := loadSecretCache(sc)[mainPath]; ok {
		t.Error("secrets cache entry survived")
	}
	if _, ok := loadCache(ic)[mainPath]; ok {
		t.Error("index cache entry survived")
	}
}

func TestRedactKeepsModTime(t *testing.T) {
	f := newRedactFixture(t)
	mainPath := filepath.Join(f.proj, f.id+".jsonl")
	mt := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	os.Chtimes(mainPath, mt, mt)
	Redact(t.Context(), f.dir, f.sessions[0], defaultOpt())
	if st, _ := os.Stat(mainPath); !st.ModTime().Equal(mt) {
		t.Errorf("mtime = %v", st.ModTime())
	}
}

// Cancelling a full scan keeps the cache entries it did not revisit.
func TestCancelledScanKeepsOldCacheEntries(t *testing.T) {
	f := newRedactFixture(t)
	cache := filepath.Join(t.TempDir(), "secrets.json")
	ScanSecrets(t.Context(), f.sessions, SecretOptions{CacheFile: cache}, func(SecretEvent) {})
	before := len(loadSecretCache(cache))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ScanSecrets(ctx, f.sessions, SecretOptions{CacheFile: cache}, func(SecretEvent) {})
	if after := len(loadSecretCache(cache)); before == 0 || after != before {
		t.Errorf("cache entries %d before, %d after a cancelled scan", before, after)
	}
}

func TestPartialScanMergeKeepsOtherEntries(t *testing.T) {
	f := newRedactFixture(t)
	other := "33333333-0000-4000-8000-000000000003"
	writeRec(t, filepath.Join(f.proj, other+".jsonl"), "key "+fakeAWS(50))
	sessions := scanSessions(t, f.dir)
	cache := filepath.Join(t.TempDir(), "secrets.json")
	ScanSecrets(t.Context(), sessions, SecretOptions{CacheFile: cache}, func(SecretEvent) {})
	var one []Session
	for _, s := range sessions {
		if s.ID == f.id {
			one = append(one, s)
		}
	}
	ScanSecrets(t.Context(), one, SecretOptions{CacheFile: cache, Merge: true}, func(SecretEvent) {})
	if _, ok := loadSecretCache(cache)[filepath.Join(f.proj, other+".jsonl")]; !ok {
		t.Error("a merged partial scan dropped the other session's entry")
	}
}
