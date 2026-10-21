package secrets

import (
	"bytes"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// findRef is findIn computed with the reference matcher of every rule.
func findRef(text string, on map[string]bool) [][]int {
	lower := asciiLower(text)
	var out [][]int
	for ri := range Rules {
		r := &Rules[ri]
		if on != nil && !on[r.Name] || !anyContains(lower, r.Keywords) {
			continue
		}
		for _, m := range r.find(text, lower) {
			out = append(out, append([]int{ri}, m...))
		}
	}
	return out
}

// findEngine is the same through the engine.
func findEngine(text string) [][]int {
	d := engine()
	hits := d.ix.find(text)
	var out [][]int
	for ri := range Rules {
		r, e := &Rules[ri], &d.rules[ri]
		if !e.present(r, text, hits) {
			continue
		}
		for _, m := range e.find(r, text, hits, d.ix.words) {
			out = append(out, append([]int{ri}, m...))
		}
	}
	return out
}

// pieces are fragments that make every rule's keywords, boundaries and value
// shapes meet in random orders.
func pieces() []string {
	p := []string{" ", "\n", "\"", "'", "=", ":", ": ", "@", "/", "\\", "-", "_", ".", "x", "X", "é", "İ", "\u212a", "aws_", "AWS",
		"token", "TOKEN", "password", "Secret", "api_key", "API-KEY", "https://", "HTTP://", "postgres://", "a+b.c-d://", "://",
		"user:", "@host", "xoxb-", "ghp_", "GHP_", "github_pat_", "glpat-", "sk-", "sk-ant-", "AIza", "-----BEGIN ", "PRIVATE KEY-----",
		"-----END ", "AKIA", "akia", "ASIA", "eyJ", "Bearer ", "secret_access_key", "session_token"}
	for _, r := range Rules {
		p = append(p, r.Keywords...)
	}
	for i := range int64(8) {
		p = append(p, fake(i, 16, upper), fake(100+i, 40, alnum), fake(200+i, 64, b64), fake(300+i, 120, alnum+"_-"))
	}
	return p
}

func randomText(r *rand.Rand, ps []string, n int) string {
	var b strings.Builder
	for range n {
		b.WriteString(ps[r.Intn(len(ps))])
	}
	return b.String()
}

func TestEngineMatchesReference(t *testing.T) {
	t.Parallel()
	ps := pieces()
	r := rand.New(rand.NewSource(1))
	n := 30000
	if testing.Short() || raceEnabled {
		n = 3000
	}
	for i := range n {
		text := randomText(r, ps, 1+r.Intn(40))
		if got, want := findEngine(text), findRef(text, nil); !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d differs for %q:\nengine    %v\nreference %v", i, text, got, want)
		}
		raw := []byte(text)
		if got, want := lineMayMatch(raw), lineMayMatchRef(bytes.ToLower(raw)); got != want {
			t.Fatalf("case %d prefilter %v, reference %v for %q", i, got, want, text)
		}
	}
}

// Many candidate starts fall back to the linear plain regexp.
func TestEngineManyCandidates(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("ghp_x ", 5000) + "ghp_" + fake(9, 40, alnum)
	if got, want := findEngine(text), findRef(text, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("engine %v reference %v", got, want)
	}
}

func FuzzEngineMatchesReference(f *testing.F) {
	ps := pieces()
	r := rand.New(rand.NewSource(2))
	for range 50 {
		f.Add(randomText(r, ps, 12))
	}
	f.Fuzz(func(t *testing.T, text string) {
		if got, want := findEngine(text), findRef(text, nil); !reflect.DeepEqual(got, want) {
			t.Fatalf("differs for %q:\nengine    %v\nreference %v", text, got, want)
		}
		raw := []byte(text)
		if got, want := lineMayMatch(raw), lineMayMatchRef(bytes.ToLower(raw)); got != want {
			t.Fatalf("prefilter %v, reference %v for %q", got, want, text)
		}
	})
}

// The plan of every current rule: report the modes so a rule that silently
// falls back to the slow path is noticed.
func TestEngineModes(t *testing.T) {
	t.Parallel()
	d := engine()
	names := []string{"plain", "window", "prefix", "back"}
	for i, r := range Rules {
		t.Logf("%-24s %s", r.Name, names[d.rules[i].mode])
	}
}
