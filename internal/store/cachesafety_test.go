package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A scan that read its cache before a redaction dropped a path does not write
// that path's entry back.
func TestScanSaveSkipsPathsForgottenAfterItStarted(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "index.json")
	since := forgetMark()
	markForgotten(cache, []string{"/a.jsonl"})
	saveScanCache(cache, since, map[string]cacheEntry{"/a.jsonl": {Size: 1}, "/b.jsonl": {Size: 2}})
	got := loadCache(cache)
	if _, ok := got["/a.jsonl"]; ok || got["/b.jsonl"].Size != 2 {
		t.Errorf("entries = %v", got)
	}
	// a scan that starts after the drop keeps its own fresh entry
	saveScanCache(cache, forgetMark(), map[string]cacheEntry{"/a.jsonl": {Size: 3}})
	if got := loadCache(cache); got["/a.jsonl"].Size != 3 {
		t.Errorf("entries after a later scan = %v", got)
	}
}

// Stale temporaries of the cache file are swept when it is written; fresh
// ones, other files and other caches' temporaries stay.
func TestWriteCacheFileSweepsStaleTemporaries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.json")
	old := time.Now().Add(-time.Hour)
	mk := func(name string, age time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, age, age)
		return p
	}
	stale := mk("index.json.123456.tmp", old)
	fresh := mk("index.json.654321.tmp", time.Now())
	other := mk("secrets.json.123456.tmp", old)
	odd := mk("index.json.abc.tmp", old)
	if err := writeCacheFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stale); err == nil {
		t.Error("stale temporary kept")
	}
	for _, p := range []string{fresh, other, odd, path} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s removed", filepath.Base(p))
		}
	}
}
