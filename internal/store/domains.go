package store

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"sync"
)

// A pidDomain names the host and pid namespace of a claude process. Once a
// running process proves a domain to be this machine's (provesDomain), the
// domain is remembered in the cache directory, so the pid files it leaves
// after a crash are checked by pid later instead of counting as unverifiable.

// domainsFile is where proven domains are kept; "" keeps them in memory only.
var domainsFile = func() string { return cachePath("pid-domains.json") }

var domainMemo = struct {
	sync.Mutex
	loaded bool
	set    map[string]bool
}{set: map[string]bool{}}

// knownDomains returns a copy of the domains proven so far.
func knownDomains() map[string]bool {
	domainMemo.Lock()
	defer domainMemo.Unlock()
	if !domainMemo.loaded {
		domainMemo.loaded = true
		if p := domainsFile(); p != "" {
			var list []string
			if b, err := readRegular(p, maxSmallJSON); err == nil && json.Unmarshal(b, &list) == nil {
				for _, d := range list {
					domainMemo.set[d] = true
				}
			}
		}
	}
	out := make(map[string]bool, len(domainMemo.set))
	for d := range domainMemo.set {
		out[d] = true
	}
	return out
}

// rememberDomain records a proven domain; known is the caller's copy, which is
// updated too.
func rememberDomain(d string, known map[string]bool) {
	if known[d] {
		return
	}
	known[d] = true
	domainMemo.Lock()
	defer domainMemo.Unlock()
	if domainMemo.set[d] {
		return
	}
	domainMemo.set[d] = true
	p := domainsFile()
	if p == "" {
		return
	}
	list := make([]string, 0, len(domainMemo.set))
	for x := range domainMemo.set {
		list = append(list, x)
	}
	sort.Strings(list)
	b, _ := json.Marshal(list)
	if ensurePrivateDir(filepath.Dir(p)) == nil {
		_ = writeCacheFile(p, b, 0o600)
	}
}

// forgetDomains clears the in-memory set; tests use it.
func forgetDomains() {
	domainMemo.Lock()
	domainMemo.loaded, domainMemo.set = false, map[string]bool{}
	domainMemo.Unlock()
}
