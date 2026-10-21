package secrets

import (
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// The detector engine runs the rules of Rules with the same results as
// matching each rule's regexp over the whole text, but does the work only
// where a match can be:
//
//   - one pass over the lowercased text finds every occurrence of every rule
//     keyword (keywordIndex), shared by all rules;
//   - a windowed rule runs its regexp at its keyword occurrences, as before;
//   - a rule whose matches always begin with one of its keywords (prefix
//     mode) runs an anchored copy of its regexp only at those occurrences;
//   - a rule whose keyword lies inside the match (back mode, url-credentials)
//     walks back from each occurrence to the one start a match can have.
//
// A leading \b of a regexp whose matches begin with a word character is
// checked on the byte before the start, which is what \b tests there. Any rule
// that does not meet the conditions of its mode keeps the plain regexp over
// the whole text, and so does a prefix rule with more than maxAnchored
// candidates in one text, so an adversarial text cannot make it quadratic.

// maxAnchored bounds the anchored attempts of a prefix rule per text; beyond
// it the plain regexp, which is linear in the text, runs instead.
const maxAnchored = 64

type ruleMode int

const (
	modePlain ruleMode = iota
	modeWindow
	modePrefix
	modeBack
)

type ruleEngine struct {
	mode      ruleMode
	kw        []int          // keyword ids of the rule, in rule order
	short     bool           // a keyword is too short for the index: test them with strings.Contains
	anchored  *regexp.Regexp // ^(?:pattern), the leading \b removed
	windowRe  *regexp.Regexp // ^(?:pattern) whole, run on the same windows as the reference
	wordStart bool           // the pattern began with \b
}

type detector struct {
	ix    *keywordIndex
	rules []ruleEngine
}

var engine = sync.OnceValue(func() *detector { return newDetector(Rules) })

func newDetector(rules []Rule) *detector {
	d := &detector{ix: newKeywordIndex(rules), rules: make([]ruleEngine, len(rules))}
	for i := range rules {
		d.rules[i] = planRule(&rules[i], d.ix)
	}
	return d
}

// planRule picks the mode of r; anything it cannot prove safe stays plain.
func planRule(r *Rule, ix *keywordIndex) ruleEngine {
	e := ruleEngine{mode: modePlain}
	for _, k := range r.Keywords {
		id, ok := ix.id[k]
		if !ok {
			return ruleEngine{mode: modePlain, short: true}
		}
		e.kw = append(e.kw, id)
	}
	switch {
	case len(r.Keywords) == 0:
		return ruleEngine{mode: modePlain, short: true}
	case r.Window > 0:
		// The reference keeps a window's match only when it starts at the
		// window's first byte; on the same window the anchored pattern finds
		// exactly that match, without searching the rest of the window.
		if re, err := regexp.Compile(`^(?:` + r.Re.String() + `)`); err == nil && re.NumSubexp() == r.Re.NumSubexp() {
			e.windowRe = re
		}
		e.mode = modeWindow
		return e
	}
	pat := r.Re.String()
	if rest, ok := strings.CutPrefix(pat, `\b`); ok {
		pat, e.wordStart = rest, true
	}
	re, err := regexp.Compile(`^(?:` + pat + `)`)
	if err != nil || re.NumSubexp() != r.Re.NumSubexp() {
		return e
	}
	e.anchored = re
	switch {
	case r.back != "" && r.starts != "":
		e.mode = modeBack
	case r.back == "" && r.starts == "" && keywordsStartWithWordChar(r, e.wordStart) && startsWithKeyword(r):
		e.mode = modePrefix
	}
	return e
}

// startsWithKeyword proves from the regexp's syntax that every match begins
// with one of the rule's keywords once ASCII letters are lowercased: each
// definite prefix a match can have must begin with a keyword.
func startsWithKeyword(r *Rule) bool {
	re, err := syntax.Parse(r.Re.String(), syntax.Perl)
	if err != nil {
		return false
	}
	prefixes := expandPrefixes([]*syntax.Regexp{re.Simplify()}, []string{""})
	if len(prefixes) == 0 {
		return false
	}
	for _, p := range prefixes {
		if !slices.ContainsFunc(r.Keywords, func(k string) bool { return strings.HasPrefix(p, k) }) {
			return false
		}
	}
	return true
}

// maxPrefixes bounds the set expandPrefixes builds.
const maxPrefixes = 512

// expandPrefixes returns strings of which every match of the node sequence
// begins with one (lowercased ASCII), extending each of acc. It reads literals
// and small ASCII classes and stops at the first node it cannot expand, so
// the strings may be shorter than the matches but are always prefixes of them.
func expandPrefixes(nodes []*syntax.Regexp, acc []string) []string {
	for i, n := range nodes {
		rest := nodes[i+1:]
		switch n.Op {
		case syntax.OpEmptyMatch, syntax.OpWordBoundary, syntax.OpBeginText, syntax.OpBeginLine:
			continue
		case syntax.OpCapture, syntax.OpConcat:
			return expandPrefixes(append(slices.Clone(n.Sub), rest...), acc)
		case syntax.OpAlternate:
			var out []string
			for _, sub := range n.Sub {
				out = append(out, expandPrefixes(append([]*syntax.Regexp{sub}, rest...), acc)...)
			}
			return out
		case syntax.OpLiteral:
			for _, r := range n.Rune {
				if r > 127 || n.Flags&syntax.FoldCase != 0 && !asciiOnlyFold(r) {
					return acc
				}
				acc = appendByte(acc, []rune{r})
			}
		case syntax.OpCharClass:
			var rs []rune
			for j := 0; j+1 < len(n.Rune); j += 2 {
				for c := n.Rune[j]; c <= n.Rune[j+1]; c++ {
					if c > 127 || len(rs) >= 16 {
						return acc
					}
					rs = append(rs, c)
				}
			}
			if len(rs) == 0 || len(acc)*len(rs) > maxPrefixes {
				return acc
			}
			acc = appendByte(acc, rs)
		case syntax.OpPlus:
			return expandPrefixes(n.Sub, acc)
		case syntax.OpRepeat:
			if n.Min >= 1 {
				return expandPrefixes(n.Sub, acc)
			}
			return acc
		default:
			return acc
		}
	}
	return acc
}

// appendByte extends every string of acc with each of rs, ASCII-lowercased,
// without duplicates.
func appendByte(acc []string, rs []rune) []string {
	var out []string
	for _, a := range acc {
		for _, r := range rs {
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			if s := a + string(r); !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// asciiOnlyFold reports whether every case variant of r is ASCII (unlike k,
// which also folds to the Kelvin sign, and s, to the long s).
func asciiOnlyFold(r rune) bool {
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f > 127 {
			return false
		}
	}
	return true
}

// keywordsStartWithWordChar holds when \b before a keyword occurrence can be
// decided from the byte before it alone: the keyword's first byte is a word
// character, so \b there means "no word character before".
func keywordsStartWithWordChar(r *Rule, wordStart bool) bool {
	if !wordStart {
		return true
	}
	for _, k := range r.Keywords {
		if !isWordByte(k[0]) {
			return false
		}
	}
	return true
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// boundaryBefore is \b at s for a match that begins with a word character.
func boundaryBefore(text string, s int) bool { return s == 0 || !isWordByte(text[s-1]) }

// present reports whether any keyword of the rule occurs in text.
func (e *ruleEngine) present(r *Rule, text string, hits [][]int) bool {
	if e.short {
		return anyContains(asciiLower(text), r.Keywords)
	}
	if hits == nil {
		return false
	}
	for _, k := range e.kw {
		if len(hits[k]) > 0 {
			return true
		}
	}
	return false
}

// find returns the regexp matches of rule r in text, as
// r.Re.FindAllStringSubmatchIndex would for the plain and the anchored modes,
// and as the keyword windows always did for a windowed rule.
func (e *ruleEngine) find(r *Rule, text string, hits [][]int, words []string) [][]int {
	switch e.mode {
	case modeWindow:
		return e.findWindowed(r, text, hits, words)
	case modePrefix:
		var cands []int
		for _, k := range e.kw {
			for _, p := range hits[k] {
				if !e.wordStart || boundaryBefore(text, p) {
					cands = append(cands, p)
				}
			}
		}
		if len(cands) > maxAnchored {
			break
		}
		slices.Sort(cands)
		return e.anchoredAt(text, slices.Compact(cands))
	case modeBack:
		return e.findBack(r, text, hits)
	}
	return r.Re.FindAllStringSubmatchIndex(text, -1)
}

// anchoredAt tries the anchored regexp at each ascending candidate start that
// lies after the previous match, as a leftmost-first scan does.
func (e *ruleEngine) anchoredAt(text string, cands []int) [][]int {
	var out [][]int
	last := 0
	for _, s := range cands {
		if s < last {
			continue
		}
		if m := e.anchoredMatch(text, s); m != nil {
			out = append(out, m)
			last = m[1]
		}
	}
	return out
}

func (e *ruleEngine) anchoredMatch(text string, s int) []int {
	m := e.anchored.FindStringSubmatchIndex(text[s:])
	if m == nil {
		return nil
	}
	for j := range m {
		if m[j] >= 0 {
			m[j] += s
		}
	}
	return m
}

// findBack handles a rule whose keyword lies inside the match, preceded by a
// run of r.back bytes that starts with one of r.starts. From every start in
// that run the regexp reads the same run up to the keyword, so only the first
// start that passes the boundary needs a try.
func (e *ruleEngine) findBack(r *Rule, text string, hits [][]int) [][]int {
	var qs []int
	for _, k := range e.kw {
		qs = append(qs, hits[k]...)
	}
	slices.Sort(qs)
	var out [][]int
	last := 0
	for _, q := range slices.Compact(qs) {
		if q < last {
			continue
		}
		from := q
		for from > last && strings.IndexByte(r.back, text[from-1]) >= 0 {
			from--
		}
		for s := from; s < q; s++ {
			if strings.IndexByte(r.starts, text[s]) < 0 || e.wordStart && !boundaryBefore(text, s) {
				continue
			}
			if m := e.anchoredMatch(text, s); m != nil {
				out = append(out, m)
				last = m[1]
			}
			break
		}
	}
	return out
}

// findWindowed runs the regexp of a windowed rule at each occurrence of its
// keywords: occurrences of one keyword are taken left to right without
// overlap, one inside the span matched from an earlier occurrence is skipped,
// and the regexp work is bounded by windowBudgetFactor.
func (e *ruleEngine) findWindowed(r *Rule, text string, hits [][]int, words []string) [][]int {
	var out [][]int
	budget := windowBudgetFactor*len(text) + windowBudgetFloor
	for _, k := range e.kw {
		covered, from := 0, 0
		for _, pos := range hits[k] {
			if pos < from {
				continue
			}
			from = pos + len(words[k])
			if pos < covered {
				continue
			}
			win := text[pos:min(len(text), pos+r.Window)]
			if budget -= len(win); budget < 0 {
				return out
			}
			re := r.Re
			if e.windowRe != nil {
				re = e.windowRe
			}
			m := re.FindStringSubmatchIndex(win)
			if m == nil || m[0] != 0 {
				continue
			}
			for j := range m {
				if m[j] >= 0 {
					m[j] += pos
				}
			}
			covered = m[1]
			out = append(out, m)
		}
	}
	return out
}

// keywordIndex finds every occurrence of every rule keyword in one pass: a
// table of the keywords' first two bytes rejects almost every position at
// once.
type keywordIndex struct {
	words []string
	id    map[string]int
	pair  [256 * 256]bool
	first [256][]int
}

func newKeywordIndex(rules []Rule) *keywordIndex {
	ix := &keywordIndex{id: map[string]int{}}
	for _, r := range rules {
		for _, k := range r.Keywords {
			if _, ok := ix.id[k]; ok || len(k) < 2 {
				continue
			}
			ix.id[k] = len(ix.words)
			ix.words = append(ix.words, k)
			ix.pair[int(k[0])<<8|int(k[1])] = true
			ix.first[k[0]] = append(ix.first[k[0]], ix.id[k])
		}
	}
	return ix
}

// find returns, per keyword id, the ascending positions where it occurs in
// text with ASCII letters folded; nil when none occurs.
func (ix *keywordIndex) find(text string) [][]int {
	var hits [][]int
	for i := 0; i+1 < len(text); i++ {
		c0 := foldByte(text[i])
		if !ix.pair[int(c0)<<8|int(foldByte(text[i+1]))] {
			continue
		}
	next:
		for _, k := range ix.first[c0] {
			w := ix.words[k]
			if i+len(w) > len(text) {
				continue
			}
			for j := 2; j < len(w); j++ {
				if foldByte(text[i+j]) != w[j] {
					continue next
				}
			}
			if hits == nil {
				hits = make([][]int, len(ix.words))
			}
			hits[k] = append(hits[k], i)
		}
	}
	return hits
}

func foldByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// mayMatch reports whether raw, compared with ASCII letters folded, holds a
// keyword, an escaped slash or an ASCII \u00xx escape (which may spell one).
func (ix *keywordIndex) mayMatch(raw []byte) bool {
	fold := func(c byte) byte {
		if c >= 'A' && c <= 'Z' {
			return c + 'a' - 'A'
		}
		return c
	}
	for i := 0; i+1 < len(raw); i++ {
		c0, c1 := fold(raw[i]), fold(raw[i+1])
		if c0 == '\\' && (c1 == '/' || c1 == 'u' && i+3 < len(raw) && raw[i+2] == '0' && raw[i+3] == '0') {
			return true
		}
		if !ix.pair[int(c0)<<8|int(c1)] {
			continue
		}
	next:
		for _, k := range ix.first[c0] {
			w := ix.words[k]
			if i+len(w) > len(raw) {
				continue
			}
			for j := 1; j < len(w); j++ {
				if fold(raw[i+j]) != w[j] {
					continue next
				}
			}
			return true
		}
	}
	return false
}
