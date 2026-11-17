package store

import "sync"

// forgets serializes the writes of the cache files that a redaction and a
// scan both update, and remembers which paths a redaction dropped from which
// cache file and when, so a scan that read a file before the redaction cannot
// write its entry back.
var forgets = struct {
	mu  sync.Mutex
	seq uint64
	at  map[string]map[string]uint64 // cache file -> path -> seq of the last drop
}{at: map[string]map[string]uint64{}}

// forgetMark returns the current drop sequence; a scan takes it before it
// reads its cache.
func forgetMark() uint64 {
	forgets.mu.Lock()
	defer forgets.mu.Unlock()
	return forgets.seq
}

// withoutForgotten removes from entries the paths dropped from cacheFile after
// since. The caller holds forgets.mu.
func withoutForgotten[V any](cacheFile string, since uint64, entries map[string]V) map[string]V {
	drops := forgets.at[cacheFile]
	if len(drops) == 0 {
		return entries
	}
	out := make(map[string]V, len(entries))
	for p, e := range entries {
		if drops[p] <= since {
			out[p] = e
		}
	}
	return out
}

// markForgotten records that paths were dropped from cacheFile.
func markForgotten(cacheFile string, paths []string) {
	forgets.mu.Lock()
	defer forgets.mu.Unlock()
	forgets.seq++
	m := forgets.at[cacheFile]
	if m == nil {
		m = map[string]uint64{}
		forgets.at[cacheFile] = m
	}
	for _, p := range paths {
		m[p] = forgets.seq
	}
}

// saveScanCache writes the entries of a scan that started at since, minus
// the paths a redaction dropped meanwhile.
func saveScanCache(cacheFile string, since uint64, entries map[string]cacheEntry) {
	forgets.mu.Lock()
	defer forgets.mu.Unlock()
	saveCache(cacheFile, withoutForgotten(cacheFile, since, entries))
}

// saveScanSecretCache is saveScanCache for the secrets cache.
func saveScanSecretCache(cacheFile string, since uint64, entries map[string]secretCacheEntry, keyID string) {
	forgets.mu.Lock()
	defer forgets.mu.Unlock()
	saveSecretCacheAs(cacheFile, withoutForgotten(cacheFile, since, entries), keyID)
}
