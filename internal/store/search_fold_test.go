package store

import (
	"bytes"
	"math/rand"
	"testing"
	"unicode"
)

// The search prefilter must keep every line the old lowercase-and-contains
// test kept, so no hit can be lost.
func TestContainsFoldASCIIMatchesToLower(t *testing.T) {
	// Every rune whose lowercase form is ASCII while it is not must be handled.
	for r := rune(128); r <= unicode.MaxRune; r++ {
		if l := unicode.ToLower(r); l < 128 && !bytes.Contains([]byte(string(r)), kelvin) && !bytes.Contains([]byte(string(r)), dottedI) {
			t.Errorf("rune %U lowercases to ASCII %q and is not handled", r, l)
		}
	}
	alpha := []string{"a", "B", "k", "K", "\u212a", "i", "I", "\u0130", "é", "É", "x", " ", "\"", "z", "Z", "\u00df"}
	queries := [][]byte{[]byte("k"), []byte("ab"), []byte("ki"), []byte("zz"), []byte("i b"), []byte("x")}
	r := rand.New(rand.NewSource(3))
	for range 50000 {
		var line []byte
		for range r.Intn(12) {
			line = append(line, alpha[r.Intn(len(alpha))]...)
		}
		for _, q := range queries {
			if got, want := containsFoldASCII(line, q), bytes.Contains(bytes.ToLower(line), q); got != want {
				t.Fatalf("containsFoldASCII(%q, %q) = %v, want %v", line, q, got, want)
			}
		}
	}
}
