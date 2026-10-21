package secrets

import "strings"

// byteTrie matches a set of byte strings against a text in one pass; the id of
// a pattern is its index plus one, and the longest pattern at a position wins.
type byteTrie struct {
	root  *byteNode
	first [256]bool
}

type byteNode struct {
	next map[byte]*byteNode
	id   int
}

func newByteTrie() *byteTrie { return &byteTrie{root: &byteNode{}} }

// add inserts pattern with the given id (> 0); an empty pattern is ignored.
func (t *byteTrie) add(pattern string, id int) {
	if pattern == "" {
		return
	}
	t.first[pattern[0]] = true
	n := t.root
	for i := 0; i < len(pattern); i++ {
		if n.next == nil {
			n.next = map[byte]*byteNode{}
		}
		c := n.next[pattern[i]]
		if c == nil {
			c = &byteNode{}
			n.next[pattern[i]] = c
		}
		n = c
	}
	if n.id == 0 {
		n.id = id
	}
}

// longestAt returns the id and length of the longest pattern that starts at
// s[i], or 0.
func (t *byteTrie) longestAt(s string, i int) (id, n int) {
	node := t.root
	for j := i; j < len(s); j++ {
		node = node.next[s[j]]
		if node == nil {
			break
		}
		if node.id > 0 {
			id, n = node.id, j-i+1
		}
	}
	return id, n
}

// contains reports whether any pattern occurs in s.
func (t *byteTrie) contains(s string) bool {
	for i := 0; i < len(s); i++ {
		if !t.first[s[i]] {
			continue
		}
		if id, _ := t.longestAt(s, i); id > 0 {
			return true
		}
	}
	return false
}

// replace replaces every non-overlapping occurrence of a pattern, scanning
// left to right and preferring the longest pattern at a position, with
// repl[id-1]; it returns the result and the number of replacements per id.
func (t *byteTrie) replace(s string, repl []string) (string, map[int]int) {
	var out strings.Builder
	var counts map[int]int
	last := 0
	for i := 0; i < len(s); {
		if !t.first[s[i]] {
			i++
			continue
		}
		id, n := t.longestAt(s, i)
		if id == 0 {
			i++
			continue
		}
		if counts == nil {
			counts = map[int]int{}
			out.Grow(len(s))
		}
		out.WriteString(s[last:i])
		out.WriteString(repl[id-1])
		counts[id]++
		i += n
		last = i
	}
	if counts == nil {
		return s, nil
	}
	out.WriteString(s[last:])
	return out.String(), counts
}

// runeTrie is the byteTrie of values compared character by character after
// the JSON escapes of the searched text are decoded, so any spelling of a
// value matches.
type runeTrie struct {
	root  *runeNode
	first map[rune]bool
}

type runeNode struct {
	next map[rune]*runeNode
	id   int
}

func newRuneTrie() *runeTrie { return &runeTrie{root: &runeNode{}, first: map[rune]bool{}} }

func (t *runeTrie) add(value string, id int) {
	n := t.root
	for i, r := range value {
		if i == 0 {
			t.first[r] = true
		}
		if n.next == nil {
			n.next = map[rune]*runeNode{}
		}
		c := n.next[r]
		if c == nil {
			c = &runeNode{}
			n.next[r] = c
		}
		n = c
	}
	if n != t.root && n.id == 0 {
		n.id = id
	}
}

// replaceDecoded replaces every stretch of raw that decodes, JSON escapes
// resolved, to one of the values with repl[id-1], whatever escapes the writer
// used; the longest value at a position wins. It returns the result and the
// number of replacements per id.
func (t *runeTrie) replaceDecoded(raw string, repl []string) (string, map[int]int) {
	var out strings.Builder
	var counts map[int]int
	last := 0
	for i := 0; i < len(raw); {
		r, w := decodeAt(raw, i)
		if !t.first[r] {
			i += w
			continue
		}
		node, j, id, end := t.root, i, 0, 0
		for j < len(raw) {
			rr, ww := decodeAt(raw, j)
			node = node.next[rr]
			if node == nil {
				break
			}
			j += ww
			if node.id > 0 {
				id, end = node.id, j
			}
		}
		if id == 0 {
			i += w
			continue
		}
		if counts == nil {
			counts = map[int]int{}
			out.Grow(len(raw))
		}
		out.WriteString(raw[last:i])
		out.WriteString(repl[id-1])
		counts[id]++
		i, last = end, end
	}
	if counts == nil {
		return raw, nil
	}
	out.WriteString(raw[last:])
	return out.String(), counts
}
