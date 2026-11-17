package transcript

import (
	"bytes"
	"path/filepath"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/colorprofile"
)

// highlighter turns source text into ANSI-colored lines.
type highlighter struct {
	style *chroma.Style
	fmtr  chroma.Formatter
}

func newHighlighter(dark bool, p colorprofile.Profile) *highlighter {
	name := "github"
	if dark {
		name = "monokai"
	}
	return &highlighter{style: ChromaStyle(name), fmtr: formatters.Get(formatterName(p))}
}

// formatterName is the chroma formatter matching the color profile: none for
// a profile without color, and 256 colors for the zero (unknown) profile.
func formatterName(p colorprofile.Profile) string {
	switch p {
	case colorprofile.TrueColor:
		return "terminal16m"
	case colorprofile.ANSI:
		return "terminal16"
	case colorprofile.NoTTY, colorprofile.ASCII:
		return "noop"
	}
	return "terminal256"
}

func lexerFor(filename, language string) chroma.Lexer {
	var l chroma.Lexer
	if language != "" {
		l = lexers.Get(language)
	}
	if l == nil && filename != "" {
		l = lexers.Match(filepath.Base(filename))
	}
	if l == nil {
		l = lexers.Fallback
	}
	return chroma.Coalesce(l)
}

// lines highlights text with the lexer chosen by language or filename and
// returns one ANSI string per source line.
func (h *highlighter) lines(text, filename, language string) []string {
	text = strings.TrimRight(text, "\n")
	plain := strings.Split(text, "\n")
	it, err := lexerFor(filename, language).Tokenise(nil, text)
	if err != nil {
		return plain
	}
	var out []string
	for _, line := range chroma.SplitTokensIntoLines(it.Tokens()) {
		toks := make([]chroma.Token, 0, len(line))
		for _, tok := range line {
			tok.Value = strings.TrimRight(tok.Value, "\n")
			if tok.Value != "" {
				toks = append(toks, tok)
			}
		}
		var buf bytes.Buffer
		if err := h.fmtr.Format(&buf, h.style, chroma.Literator(toks...)); err != nil {
			return plain
		}
		out = append(out, buf.String())
	}
	if len(out) > len(plain) {
		out = out[:len(plain)]
	}
	return out
}

// LangOf returns the chroma language alias matching a file name, or "".
func LangOf(filename string) string {
	if filename == "" {
		return ""
	}
	l := lexers.Match(filepath.Base(filename))
	if l == nil {
		return ""
	}
	if a := l.Config().Aliases; len(a) > 0 {
		return a[0]
	}
	return strings.ToLower(l.Config().Name)
}
