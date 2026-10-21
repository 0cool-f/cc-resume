package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"

	"cc-resume/internal/safeio"
	"cc-resume/internal/secrets"
)

const hashKeyFile = "secrets.key"

// keyState is the hash key installed by the last useHashKey call, with the
// directory of its file and its identifier; the secrets cache records the
// identifier so entries hashed under another key are dropped. While pinned is
// positive a secret scan runs, and the installed key is not replaced: a scan
// for another cache directory waits on unpinned until the running scans end,
// because the key is one per process.
var keyState struct {
	mu       sync.Mutex
	unpinned *sync.Cond
	dir, id  string
	set      bool
	pinned   int
}

func init() { keyState.unpinned = sync.NewCond(&keyState.mu) }

// useHashKey installs the per-install key stored next to cacheFile as the key
// of the value hashes, creating the file (mode 0600) on first use, and returns
// its identifier; it returns "" when the key cannot be stored, in which case
// the cache must not be used. A key file that is readable by others or owned
// by someone else is replaced by a fresh key. While a scan pins the key, the
// key it installed stays in place.
func useHashKey(cacheFile string) string {
	keyState.mu.Lock()
	defer keyState.mu.Unlock()
	return useHashKeyLocked(cacheFile)
}

func useHashKeyLocked(cacheFile string) string {
	dir := filepath.Dir(cacheFile)
	for keyState.pinned > 0 {
		if keyState.set && keyState.dir == dir && keyState.id != "" {
			return keyState.id
		}
		// Another directory's key is pinned by a running scan.
		keyState.unpinned.Wait()
	}
	path := filepath.Join(dir, hashKeyFile)
	key := readHashKey(path)
	if key == nil {
		key = createHashKey(dir, path)
	}
	keyState.dir, keyState.set = dir, true
	if key == nil {
		secrets.SetHashKey(nil)
		keyState.id = ""
		return ""
	}
	secrets.SetHashKey(key)
	keyState.id = keyID(key)
	return keyState.id
}

func keyID(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:8])
}

// pinHashKey installs the key for cacheFile and keeps it installed until the
// returned function is called, so one scan hashes every value under one key;
// it returns the key's identifier, "" when there is no usable key. With no
// cache file the key installed now is pinned as it is.
func pinHashKey(cacheFile string) (id string, unpin func()) {
	keyState.mu.Lock()
	defer keyState.mu.Unlock()
	if cacheFile != "" {
		id = useHashKeyLocked(cacheFile)
	} else if keyState.pinned == 0 {
		keyState.set, keyState.dir, keyState.id = true, "", ""
	}
	keyState.pinned++
	return id, func() {
		keyState.mu.Lock()
		keyState.pinned--
		if keyState.pinned == 0 {
			keyState.unpinned.Broadcast()
		}
		keyState.mu.Unlock()
	}
}

// keyFileID is the identifier of the key stored next to cacheFile, "" when the
// file is missing or not trusted; it installs nothing.
func keyFileID(cacheFile string) string {
	if key := readHashKey(filepath.Join(filepath.Dir(cacheFile), hashKeyFile)); key != nil {
		return keyID(key)
	}
	return ""
}

// readHashKey returns the key in the file at path, or nil when it is missing,
// malformed, readable by others or owned by someone else.
func readHashKey(path string) []byte {
	f, err := safeio.OpenRegular(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !keyFileTrusted(st) {
		return nil
	}
	b, err := safeio.ReadAllLimited(f, 64)
	if err != nil || len(b) != 32 {
		return nil
	}
	return b
}

// createHashKey writes a fresh random key through a temporary file and links
// it into place, so a reader never sees a partial key and a concurrent creator
// that got there first wins; a file that is there but not trusted is replaced.
func createHashKey(dir, path string) []byte {
	if ensurePrivateDir(dir) != nil {
		return nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil
	}
	tmp, err := os.CreateTemp(dir, hashKeyFile+".*.tmp")
	if err != nil {
		return nil
	}
	name := tmp.Name()
	defer os.Remove(name)
	_, werr := tmp.Write(key)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Chmod(name, 0o600) != nil {
		return nil
	}
	if os.Link(name, path) != nil {
		if k := readHashKey(path); k != nil {
			return k
		}
		if os.Rename(name, path) != nil {
			return nil
		}
	}
	return key
}

// installedKeyID is the identifier of the key installed for the cache file at
// path, installing it first when another cache directory was active.
func installedKeyID(path string) string {
	keyState.mu.Lock()
	defer keyState.mu.Unlock()
	if keyState.set && keyState.dir == filepath.Dir(path) && keyState.id != "" {
		return keyState.id
	}
	return useHashKeyLocked(path)
}
