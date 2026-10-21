package store

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func fakeAWS(seed int64) string {
	r := rand.New(rand.NewSource(seed))
	const a = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 16)
	for i := range b {
		b[i] = a[r.Intn(len(a))]
	}
	return "AKIA" + string(b)
}

func writeRec(t *testing.T, path string, texts ...string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	var b strings.Builder
	for i, s := range texts {
		raw, _ := json.Marshal(map[string]any{"type": "user", "uuid": "u" + string(rune('a'+i)), "message": map[string]any{"content": s}})
		b.Write(raw)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// secretClaudeDir builds a claude dir with one session whose main
// transcript and subagent share one key and whose tool result has another.
func secretClaudeDir(t *testing.T) (string, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	shared, other := fakeAWS(1), fakeAWS(2)
	id := "11111111-0000-4000-8000-000000000001"
	proj := filepath.Join(dir, "projects", "-tmp-x")
	writeRec(t, filepath.Join(proj, id+".jsonl"), "first "+shared, "again "+shared)
	writeRec(t, filepath.Join(proj, id, "subagents", "agent-a.jsonl"), "sub "+shared)
	os.MkdirAll(filepath.Join(proj, id, "tool-results"), 0o755)
	os.WriteFile(filepath.Join(proj, id, "tool-results", "r.txt"), []byte("x\nkey "+other+"\n"), 0o644)
	return dir, id, shared, other
}

func scanAll(t *testing.T, dir, cache string) map[string]SecretReport {
	t.Helper()
	sessions, err := Scan(Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	out := map[string]SecretReport{}
	ScanSecrets(t.Context(), sessions, SecretOptions{CacheFile: cache, Workers: 2}, func(e SecretEvent) {
		mu.Lock()
		out[e.ID] = e.Report
		mu.Unlock()
	})
	return out
}

func TestScanSecretsDedupeAcrossFiles(t *testing.T) {
	dir, id, shared, _ := secretClaudeDir(t)
	rep := scanAll(t, dir, "")[id]
	if len(rep.Findings) != 2 || rep.Total != 4 {
		t.Fatalf("report = %+v", rep)
	}
	f := rep.Findings[0]
	if f.Count != 3 || len(f.Where) != 2 || f.Where[0].File != "" || f.Where[1].File != "subagents/agent-a.jsonl" || !f.InMain() {
		t.Errorf("shared finding = %+v", f)
	}
	if f.Masked != shared[:4]+"…"+shared[len(shared)-2:] {
		t.Errorf("masked = %q", f.Masked)
	}
	g := rep.Findings[1]
	if g.Count != 1 || g.Where[0].File != "tool-results/r.txt" || g.Where[0].Line != 2 || g.InMain() {
		t.Errorf("tool-result finding = %+v", g)
	}
	if rc := rep.RuleCounts(); len(rc) != 1 || rc[0].Rule != "aws-access-key-id" || rc[0].Count != 2 {
		t.Errorf("rule counts = %+v", rc)
	}
	if WhereLabel("subagents/agent-a.jsonl") != "subagent agent-a" || WhereLabel("tool-results/r.txt") != "tool-result r.txt" || WhereLabel("") != "main" {
		t.Error("where labels")
	}
}

func TestSecretCacheRoundTrip(t *testing.T) {
	dir, id, shared, other := secretClaudeDir(t)
	cache := filepath.Join(t.TempDir(), "secrets.json")
	cold := scanAll(t, dir, cache)[id]
	raw, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{shared, other, shared[4:16], other[4:16]} {
		if strings.Contains(string(raw), v) {
			t.Fatal("cache file contains a cleartext value or fragment")
		}
	}
	if st, _ := os.Stat(cache); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no permission bits
		t.Errorf("cache mode = %v", st.Mode())
	}
	warm := scanAll(t, dir, cache)[id]
	if a, b := mustJSON(cold), mustJSON(warm); a != b {
		t.Errorf("warm report differs:\n%s\n%s", a, b)
	}

	// A file with unchanged mtime and size is served from the cache.
	main := filepath.Join(dir, "projects", "-tmp-x", id+".jsonl")
	st, _ := os.Stat(main)
	b, _ := os.ReadFile(main)
	os.WriteFile(main, []byte(strings.ReplaceAll(string(b), shared, strings.Repeat("z", len(shared)))), 0o644)
	os.Chtimes(main, st.ModTime(), st.ModTime())
	if got := scanAll(t, dir, cache)[id]; len(got.Findings) != 2 {
		t.Errorf("unchanged mtime+size must hit the cache, got %+v", got)
	}
	// A changed size invalidates the entry.
	os.WriteFile(main, append(b, '\n', '\n'), 0o644)
	later := st.ModTime().Add(time.Hour)
	os.Chtimes(main, later, later)
	if got := scanAll(t, dir, cache)[id]; got.Total != 4 {
		t.Errorf("changed file must be rescanned, got %+v", got)
	}
}

func TestSecretCacheVersionMismatch(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "secrets.json")
	os.WriteFile(cache, []byte(`{"version":999,"entries":{"x":{"size":1}}}`), 0o600)
	if len(loadSecretCache(cache)) != 0 {
		t.Error("cache with another version must be ignored")
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestRuleHasSecrets(t *testing.T) {
	now := time.Now()
	r := Rule{HasSecrets: true}
	if !r.Enabled() || r.Matches(Session{}, now) || !r.Matches(Session{Secrets: 2}, now) {
		t.Error("HasSecrets criterion")
	}
}

func TestScanSecretsProgress(t *testing.T) {
	dir, _, _, _ := secretClaudeDir(t)
	sessions, _ := Scan(Options{ClaudeDir: dir})
	last := 0
	var mu sync.Mutex
	ScanSecrets(t.Context(), sessions, SecretOptions{}, func(e SecretEvent) {
		mu.Lock()
		last = max(last, e.Done)
		mu.Unlock()
		if e.Total != len(sessions) {
			t.Errorf("total = %d", e.Total)
		}
	})
	if last != len(sessions) {
		t.Errorf("done = %d, want %d", last, len(sessions))
	}
}
