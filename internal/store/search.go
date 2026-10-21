package store

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync"
)

// SearchContent returns the keys (see Session.Key) of sessions whose conversation text (user
// prompts and assistant text) contains query, case-insensitively.
func SearchContent(sessions []Session, query string) map[string]bool {
	hits, _ := SearchContentCounted(context.Background(), sessions, query)
	return hits
}

// SearchContentCounted is SearchContent that also returns how many lines were
// left unsearched for exceeding MaxLine. Once ctx is done no further session
// is read and the hits so far are returned; the caller drops them.
func SearchContentCounted(ctx context.Context, sessions []Session, query string) (map[string]bool, int) {
	q := strings.ToLower(strings.TrimSpace(query))
	hits := map[string]bool{}
	if q == "" {
		return hits, 0
	}
	// Raw-line prefilter is only valid when JSON escaping cannot alter the query.
	plain := !strings.ContainsAny(q, "\"\\") && isASCII(q)
	qb := []byte(q)

	var mu sync.Mutex
	tooLarge := 0
	var wg sync.WaitGroup
	ch := make(chan Session)
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Go(func() {
			for s := range ch {
				found, big := fileContains(s.JSONLPath, q, qb, plain)
				mu.Lock()
				if found {
					hits[s.Key()] = true
				}
				tooLarge += big
				mu.Unlock()
			}
		})
	}
	for _, s := range sessions {
		select {
		case ch <- s:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(ch)
	wg.Wait()
	return hits, tooLarge
}

func fileContains(path, q string, qb []byte, plain bool) (found bool, tooLarge int) {
	tooLarge, _ = ReadLinesCounted(path, func(line []byte) bool {
		if plain && !containsFoldASCII(line, qb) {
			return true
		}
		var r Record
		if json.Unmarshal(line, &r) != nil || r.IsSidechain || r.Message == nil ||
			(r.Type != "user" && r.Type != "assistant") {
			return true
		}
		for _, b := range r.Message.Blocks() {
			if b.Type == "text" && strings.Contains(strings.ToLower(b.Text), q) {
				found = true
				return false
			}
		}
		return true
	})
	return found, tooLarge
}

// containsFoldASCII reports whether s contains q with ASCII letters compared
// case-insensitively; q must be lowercase ASCII. It equals
// bytes.Contains(bytes.ToLower(s), q) for such q without copying s; the only
// non-ASCII runes that lowercase to ASCII (the Kelvin sign to k, dotted
// capital I to i) send the line to that exact form.
func containsFoldASCII(s, q []byte) bool {
	if bytes.Contains(s, kelvin) || bytes.Contains(s, dottedI) {
		return bytes.Contains(bytes.ToLower(s), q)
	}
	if len(q) == 0 {
		return true
	}
	first, upper := q[0], q[0]
	if first >= 'a' && first <= 'z' {
		upper = first - ('a' - 'A')
	}
	for i := 0; i+len(q) <= len(s); {
		j := bytes.IndexByte(s[i:len(s)-len(q)+1], first)
		if upper != first {
			if k := bytes.IndexByte(s[i:len(s)-len(q)+1], upper); k >= 0 && (j < 0 || k < j) {
				j = k
			}
		}
		if j < 0 {
			return false
		}
		i += j
		if asciiEqualFold(s[i:i+len(q)], q) {
			return true
		}
		i++
	}
	return false
}

var (
	kelvin  = []byte("\u212a")
	dottedI = []byte("\u0130")
)

// asciiEqualFold compares a with the lowercase ASCII b, folding ASCII letters
// of a only.
func asciiEqualFold(a, b []byte) bool {
	for i := range b {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != b[i] {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
