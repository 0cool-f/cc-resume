package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cc-resume/internal/secrets"
)

const cacheVersion = 11

type cacheEntry struct {
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mtime"`
	Parsed  parsed    `json:"parsed"`
}

type cacheFile struct {
	Version int `json:"version"`
	// Rules is secrets.RuleSetID when the file was written: the cached titles
	// and prompts are masked with that rule set.
	Rules   string                `json:"rules"`
	Entries map[string]cacheEntry `json:"entries"`
}

// DefaultCacheFile returns index.json in the per-user cache directory.
func DefaultCacheFile() string { return cachePath("index.json") }

func loadCache(path string) map[string]cacheEntry {
	if path == "" {
		return nil
	}
	b, err := readRegular(path, maxCacheFile)
	if err != nil {
		return nil
	}
	var c cacheFile
	if json.Unmarshal(b, &c) != nil || c.Version != cacheVersion || c.Rules != secrets.RuleSetID() {
		return nil
	}
	return c.Entries
}

func saveCache(path string, entries map[string]cacheEntry) {
	if path == "" {
		return
	}
	b, err := json.Marshal(cacheFile{Version: cacheVersion, Rules: secrets.RuleSetID(), Entries: entries})
	if err != nil || ensurePrivateDir(filepath.Dir(path)) != nil {
		return
	}
	_ = writeCacheFile(path, b, 0o600)
}

// writeCacheFile replaces path with data through a uniquely named temporary
// file in the same directory, so concurrent writers never share a temporary
// file and readers only ever see a complete file.
func writeCacheFile(path string, data []byte, perm os.FileMode) error {
	sweepCacheTemps(path)
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp, perm)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// staleCacheTemp is the age after which a temporary file of writeCacheFile is
// taken for the leftover of a crashed writer.
const staleCacheTemp = 10 * time.Minute

// sweepCacheTemps removes the regular files named like the temporaries of
// writeCacheFile for path (<name>.<digits>.tmp) that are older than
// staleCacheTemp; it looks only in the directory of path and never follows a
// symlink.
func sweepCacheTemps(path string) {
	dir, base := filepath.Dir(path), filepath.Base(path)+"."
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		mid, ok := strings.CutSuffix(strings.TrimPrefix(name, base), ".tmp")
		if !strings.HasPrefix(name, base) || !ok || mid == "" || strings.Trim(mid, "0123456789") != "" {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > staleCacheTemp {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// ensurePrivateDir creates dir when missing and makes it accessible to the
// owner only; it holds caches derived from transcripts.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}
