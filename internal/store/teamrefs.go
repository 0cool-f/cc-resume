package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cc-resume/internal/safeio"
)

// Team and task references: a claude process keeps using the tasks and teams
// entries named session-<8 hex> of the session it started in, also after /clear
// gave it a new id. Its transcript then names the entry in "team_name" fields
// and in agent ids of the form <name>@session-<8 hex>; such a reference makes
// the entry belong to that session too.

var (
	sessionTag = []byte("session-")
	teamName   = []byte("team_name")
)

// teamRefsIn calls add with the 8-character prefix of every tasks or teams
// entry that b references, in raw or JSON-escaped form.
func teamRefsIn(b []byte, add func(prefix string)) {
	for off := 0; ; {
		i := bytes.Index(b[off:], sessionTag)
		if i < 0 {
			return
		}
		i += off
		off = i + len(sessionTag)
		end := off + idPrefixLen
		if end > len(b) || !isLowerHex(b[off:end]) || end < len(b) && isLowerHex(b[end:end+1]) {
			continue
		}
		if referencedAt(b, i) {
			add(string(b[off:end]))
		}
	}
}

// referencedAt reports whether the session- at b[i] follows an @ or a
// team_name key and its separator (quotes, backslashes, colon, spaces).
func referencedAt(b []byte, i int) bool {
	if i > 0 && b[i-1] == '@' {
		return true
	}
	j := i
	for j > 0 && i-j < 12 && bytes.IndexByte([]byte("\"\\: "), b[j-1]) >= 0 {
		j--
	}
	return j < i && bytes.HasSuffix(b[:j], teamName)
}

func isLowerHex(b []byte) bool {
	for _, c := range b {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return len(b) > 0
}

// errRefsSkipped means a transcript holds lines over MaxLine, which are not
// searched for references, so its references are unknown.
var errRefsSkipped = errors.New("transcript has lines too large to search for references")

// teamRefsOf reads the transcripts and returns, for each referenced tasks or
// teams prefix, the session ids whose transcript references it; an error means
// a transcript could not be read and the result may be incomplete. A
// transcript whose size and modification time match what a scan recorded is
// not read again.
func teamRefsOf(files []string) (map[string]map[string]bool, error) {
	refs := map[string]map[string]bool{}
	var first error
	for _, f := range files {
		id := transcriptID(f)
		st, err := safeio.StatRegular(f)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		if known, ok := knownTeamRefs(f, st); ok {
			for _, p := range known {
				addRef(refs, p, id)
			}
			continue
		}
		set := map[string]bool{}
		skipped, err := ReadLinesCounted(f, func(line []byte) bool {
			teamRefsIn(line, func(p string) { set[p] = true })
			return true
		})
		if err == nil && skipped > 0 {
			err = errRefsSkipped
		}
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		list := sortedRefs(set)
		rememberTeamRefs(f, st, list)
		for _, p := range list {
			addRef(refs, p, id)
		}
	}
	return refs, first
}

func transcriptID(path string) string { return strings.TrimSuffix(filepath.Base(path), ".jsonl") }

// teamRefMemo holds the references of each transcript read in this process,
// valid while its size and modification time are unchanged.
var teamRefMemo = struct {
	sync.Mutex
	m map[string]teamRefEntry
}{m: map[string]teamRefEntry{}}

type teamRefEntry struct {
	size int64
	mod  time.Time
	refs []string
}

func rememberTeamRefs(path string, st os.FileInfo, refs []string) {
	teamRefMemo.Lock()
	teamRefMemo.m[path] = teamRefEntry{st.Size(), st.ModTime(), refs}
	teamRefMemo.Unlock()
}

func knownTeamRefs(path string, st os.FileInfo) ([]string, bool) {
	teamRefMemo.Lock()
	defer teamRefMemo.Unlock()
	e, ok := teamRefMemo.m[path]
	if !ok || e.size != st.Size() || !e.mod.Equal(st.ModTime()) {
		return nil, false
	}
	return e.refs, true
}

func addRef(refs map[string]map[string]bool, prefix, id string) {
	if refs[prefix] == nil {
		refs[prefix] = map[string]bool{}
	}
	refs[prefix][id] = true
}

// sortedRefs returns the prefixes of set in order.
func sortedRefs(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
