// Package textsafe sanitizes transcript-derived text before it reaches a
// terminal, so recorded data can never inject escape sequences.
package textsafe

import (
	"strings"
	"unicode/utf8"
)

// unsafeRune reports whether r must not reach a terminal: C0 controls other
// than tab and newline (ESC, BEL and CR included), DEL, C1 controls and the
// bidirectional override characters.
func unsafeRune(r rune) bool {
	switch {
	case r == '\t' || r == '\n':
		return false
	case r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f:
		return true
	case r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

// Strip removes the characters a terminal could act on and any invalid UTF-8
// byte, keeping tabs and newlines. The result is safe to print as text.
func Strip(s string) string {
	clean := true
	for i := 0; i < len(s) && clean; {
		r, n := utf8.DecodeRuneInString(s[i:])
		clean = !(r == utf8.RuneError && n == 1) && !unsafeRune(r)
		i += n
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if !(r == utf8.RuneError && n == 1) && !unsafeRune(r) {
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// OneLine is Strip followed by collapsing every run of whitespace, tabs and
// newlines included, into one space.
func OneLine(s string) string { return strings.Join(strings.Fields(Strip(s)), " ") }

// Line is Strip with tabs and newlines turned into single spaces, for text
// shown on one row; unlike OneLine it keeps runs of spaces, so paths survive.
func Line(s string) string {
	return strings.NewReplacer("\t", " ", "\n", " ").Replace(Strip(s))
}

// KeepSGR removes everything a terminal could act on from text that is meant
// to carry color: it keeps CSI sequences that set graphics (ending in "m"),
// newlines and tabs, and drops every other escape sequence, control
// character, C1 control and invalid byte. It is the last guard on the text a
// full-screen view writes.
func KeepSGR(s string) string {
	clean := true
	for i := 0; i < len(s) && clean; {
		c := s[i]
		if c < 0x80 {
			clean = c >= 0x20 && c != 0x7f || c == '\n' || c == '\t'
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		clean = !(r == utf8.RuneError && n == 1) && !unsafeRune(r)
		i += n
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == 0x1b:
			i = skipEscape(s, i, &b)
		case c < 0x80:
			if c >= 0x20 && c != 0x7f || c == '\n' || c == '\t' {
				b.WriteByte(c)
			}
			i++
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if !(r == utf8.RuneError && n == 1) && !unsafeRune(r) {
				b.WriteString(s[i : i+n])
			}
			i += n
		}
	}
	return b.String()
}

// skipEscape handles the escape sequence starting at s[i]: an SGR sequence is
// written to b, anything else is dropped. It returns the index after it.
func skipEscape(s string, i int, b *strings.Builder) int {
	if i+1 >= len(s) {
		return i + 1
	}
	switch s[i+1] {
	case '[':
		j := i + 2
		for j < len(s) && s[j] >= 0x30 && s[j] <= 0x3f {
			j++
		}
		params := s[i+2 : j]
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j >= len(s) || s[j] < 0x40 || s[j] > 0x7e {
			return j
		}
		if s[j] == 'm' && j == i+2+len(params) && strings.Trim(params, "0123456789;:") == "" {
			b.WriteString(s[i : j+1])
		}
		return j + 1
	case ']', 'P', 'X', '^', '_':
		for j := i + 2; j < len(s); j++ {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
		}
		return len(s)
	}
	return i + 2
}
