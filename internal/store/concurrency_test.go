package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// bigSecretEntries is large enough that a write is never a single syscall.
func bigSecretEntries(n int) map[string]secretCacheEntry {
	m := make(map[string]secretCacheEntry, n)
	for i := range n {
		m[filepath.Join("p", string(rune('a'+i%26)), time.Duration(i).String())] = secretCacheEntry{Size: int64(i), ModTime: time.Unix(int64(i), 0)}
	}
	return m
}

// Concurrent cache writers must never expose a partial file to a reader nor
// leave temporary files behind.
func TestCacheWritesAreAtomicUnderConcurrency(t *testing.T) {
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "secrets.json")
	indexPath := filepath.Join(dir, "index.json")
	entries := bigSecretEntries(3000)

	stop := make(chan struct{})
	var readers, writers sync.WaitGroup
	readers.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(secretPath)
			if err != nil {
				continue
			}
			var c secretCacheFile
			if err := json.Unmarshal(b, &c); err != nil || len(c.Entries) != len(entries) {
				t.Errorf("reader saw a partial secrets cache (%d bytes): %v", len(b), err)
				return
			}
		}
	})
	for range 6 {
		writers.Go(func() {
			for i := range 20 {
				saveSecretCache(secretPath, entries)
				saveCache(indexPath, map[string]cacheEntry{"x": {Size: int64(i)}})
			}
		})
	}
	writers.Wait()
	close(stop)
	readers.Wait()

	left, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
	if got := loadSecretCache(secretPath); len(got) != len(entries) {
		t.Errorf("final secrets cache has %d entries, want %d", len(got), len(entries))
	}
	if got := loadCache(indexPath); len(got) != 1 {
		t.Errorf("final index cache has %d entries, want 1", len(got))
	}
}

// Overlapping scans (a rescan while a secret scan runs) share both cache
// files; every scan must still report the same findings.
func TestOverlappingScansShareCaches(t *testing.T) {
	dir, id, _, _ := secretClaudeDir(t)
	cacheDir := t.TempDir()
	idx, sec := filepath.Join(cacheDir, "index.json"), filepath.Join(cacheDir, "secrets.json")

	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			sessions, err := Scan(Options{ClaudeDir: dir, CacheFile: idx})
			if err != nil || len(sessions) != 1 {
				t.Errorf("Scan: %d sessions, err %v", len(sessions), err)
				return
			}
			var mu sync.Mutex
			got := map[string]int{}
			ScanSecrets(t.Context(), sessions, SecretOptions{CacheFile: sec, Workers: 2}, func(e SecretEvent) {
				mu.Lock()
				got[e.ID] = len(e.Report.Findings)
				mu.Unlock()
			})
			if got[id] != 2 {
				t.Errorf("findings = %v, want 2 for %s", got, id)
			}
		})
	}
	wg.Wait()
}

// A save never depends on a fixed temporary name, so nothing another writer
// left at that name can block it.
func TestCacheSaveIgnoresFixedTmpName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.json")
	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	saveSecretCache(path, bigSecretEntries(5))
	if got := loadSecretCache(path); len(got) != 5 {
		t.Errorf("saved cache has %d entries, want 5", len(got))
	}
}
