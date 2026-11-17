package export

import (
	"bytes"
	"fmt"
	"html"
	"strings"

	"cc-resume/internal/transcript"

	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	ghtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

const pageCSS = `
:root{color-scheme:light dark;--bg:#fafafa;--fg:#1c1c1c;--muted:#6b6b6b;--line:#d8d8d8;--card:#fff;--you:#005f87;--bot:#af5f00;--code:#f0f0f0;--err:#b00020}
@media (prefers-color-scheme:dark){:root{--bg:#1e1e1e;--fg:#d4d4d4;--muted:#8a8a8a;--line:#3a3a3a;--card:#252526;--you:#5fafff;--bot:#ffaf5f;--code:#2d2d2d;--err:#ff6b6b}}
body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.55 system-ui,sans-serif}
main{max-width:60rem;margin:0 auto;padding:1.5rem 1rem 4rem}
h1{font-size:1.5rem;margin:.2rem 0 1rem}
dl.meta{display:grid;grid-template-columns:max-content 1fr;gap:.15rem 1rem;margin:0 0 1rem;color:var(--muted)}
dl.meta dd{margin:0;color:var(--fg);overflow-wrap:anywhere}
.note{color:var(--muted);border-left:3px solid var(--line);padding-left:.75rem}
section.turn{background:var(--card);border:1px solid var(--line);border-radius:6px;padding:.1rem 1rem .6rem;margin:.8rem 0}
section.turn>h3{font-size:.85rem;text-transform:uppercase;letter-spacing:.05em;margin:.6rem 0 .2rem}
section.user>h3{color:var(--you)}
section.assistant>h3{color:var(--bot)}
.body{overflow-wrap:anywhere}
.body>:first-child{margin-top:0}
pre{background:var(--code);padding:.6rem .8rem;border-radius:4px;overflow-x:auto;font:13px/1.4 ui-monospace,monospace}
code{font-family:ui-monospace,monospace;font-size:.92em}
.tool{color:var(--muted);margin:.25rem 0}
.tool.dim{opacity:.7}
.err{color:var(--err);font-weight:600}
details>summary{cursor:pointer}
details.tool pre{color:var(--fg)}
details.agent{border:1px solid var(--line);border-radius:6px;padding:.4rem 1rem;margin:1rem 0;background:var(--bg)}
hr.compact{border:0;border-top:1px dashed var(--line);margin:1rem 0}
table{border-collapse:collapse}td,th{border:1px solid var(--line);padding:.2rem .5rem}
`

// highlight formats code with chroma classes; the stylesheet comes from
// chromaCSS.
func highlight(fm *chromahtml.Formatter, code, lang string) string {
	var l chroma.Lexer
	if lang != "" {
		l = lexers.Get(lang)
	}
	if l == nil {
		l = lexers.Analyse(code)
	}
	if l == nil {
		l = lexers.Fallback
	}
	it, err := chroma.Coalesce(l).Tokenise(nil, code)
	if err != nil {
		return "<pre>" + html.EscapeString(code) + "</pre>"
	}
	var buf bytes.Buffer
	if err := fm.Format(&buf, transcript.ChromaStyle("github"), it); err != nil {
		return "<pre>" + html.EscapeString(code) + "</pre>"
	}
	return buf.String()
}

func chromaCSS(fm *chromahtml.Formatter) string {
	var light, dark bytes.Buffer
	_ = fm.WriteCSS(&light, transcript.ChromaStyle("github"))
	_ = fm.WriteCSS(&dark, transcript.ChromaStyle("monokai"))
	return light.String() + "@media (prefers-color-scheme:dark){\n" + dark.String() + "}\n"
}

// fencedRenderer renders fenced code blocks of Markdown text through chroma.
type fencedRenderer struct{ fm *chromahtml.Formatter }

func (f fencedRenderer) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindFencedCodeBlock, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		fb := n.(*ast.FencedCodeBlock)
		var code bytes.Buffer
		for i := 0; i < fb.Lines().Len(); i++ {
			seg := fb.Lines().At(i)
			code.Write(seg.Value(src))
		}
		_, _ = w.WriteString(highlight(f.fm, strings.TrimRight(code.String(), "\n"), string(fb.Language(src))))
		return ast.WalkSkipChildren, nil
	})
}

// safeLinks renders links and autolinks of transcript text: a destination
// keeps its anchor only when it has no scheme or one of safeSchemes, so a
// javascript:, data: or vbscript: link (in any spelling) becomes plain text.
type safeLinks struct{}

var safeSchemes = map[string]bool{"http": true, "https": true, "mailto": true}

// linkAllowed reports whether a link destination may become an href. Like a
// browser, it ignores tabs and newlines anywhere and control characters and
// spaces in front before reading the scheme.
func linkAllowed(dest []byte) bool {
	s := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, string(dest))
	s = strings.TrimLeft(s, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x0b\x0c\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f ")
	for i, c := range s {
		switch {
		case c == ':':
			return i > 0 && safeSchemes[strings.ToLower(s[:i])]
		case c == '/' || c == '?' || c == '#':
			return true
		case !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
			return true
		}
	}
	return true
}

func (safeLinks) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindAutoLink, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		al := n.(*ast.AutoLink)
		url, label := al.URL(src), al.Label(src)
		if al.AutoLinkType == ast.AutoLinkEmail && !bytes.HasPrefix(bytes.ToLower(url), []byte("mailto:")) {
			url = append([]byte("mailto:"), url...)
		}
		if !linkAllowed(url) {
			_, _ = w.Write(util.EscapeHTML(label))
			return ast.WalkContinue, nil
		}
		_, _ = w.WriteString(`<a href="`)
		_, _ = w.Write(util.EscapeHTML(util.URLEscape(url, false)))
		_, _ = w.WriteString(`">`)
		_, _ = w.Write(util.EscapeHTML(label))
		_, _ = w.WriteString(`</a>`)
		return ast.WalkContinue, nil
	})
	r.Register(ast.KindLink, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		l := n.(*ast.Link)
		if !linkAllowed(l.Destination) {
			return ast.WalkContinue, nil
		}
		if !entering {
			_, _ = w.WriteString("</a>")
			return ast.WalkContinue, nil
		}
		_, _ = w.WriteString(`<a href="`)
		_, _ = w.Write(util.EscapeHTML(util.URLEscape(l.Destination, true)))
		_ = w.WriteByte('"')
		if l.Title != nil {
			_, _ = w.WriteString(` title="`)
			_, _ = w.Write(util.EscapeHTML(l.Title))
			_ = w.WriteByte('"')
		}
		_ = w.WriteByte('>')
		return ast.WalkContinue, nil
	})
}

// contentPolicy forbids every script and every load from the network in an
// exported page, so neither a link that slipped through nor a remote image
// can run code or tell anyone the file was opened.
const contentPolicy = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'">`

func (d *document) html() ([]byte, error) {
	fm := chromahtml.New(chromahtml.WithClasses(true))
	md := goldmark.New(
		goldmark.WithExtensions(extension.Table, extension.Strikethrough),
		goldmark.WithRendererOptions(ghtml.WithHardWraps(), renderer.WithNodeRenderers(
			util.Prioritized(fencedRenderer{fm}, 100), util.Prioritized(safeLinks{}, 100))),
	)
	prose := func(s string) string {
		var buf bytes.Buffer
		if err := md.Convert([]byte(clean(s)), &buf); err != nil {
			return "<pre>" + html.EscapeString(clean(s)) + "</pre>"
		}
		return buf.String()
	}

	var b strings.Builder
	title := oneLine(clean(titleOf(d.s.Title)))
	fmt.Fprintf(&b, "<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n%s\n<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">\n<title>%s</title>\n<style>%s%s</style>\n</head>\n<body>\n<main>\n", contentPolicy, html.EscapeString(title), pageCSS, chromaCSS(fm))
	fmt.Fprintf(&b, "<h1>%s</h1>\n<dl class=\"meta\">\n", html.EscapeString(title))
	for _, kv := range d.meta() {
		fmt.Fprintf(&b, "<dt>%s</dt><dd>%s</dd>\n", html.EscapeString(kv[0]), html.EscapeString(kv[1]))
	}
	b.WriteString("</dl>\n<p class=\"note\">Secrets detected in this transcript are masked.</p>\n")
	turns := func(items []transcript.Item) {
		for _, it := range items {
			switch it.Kind {
			case transcript.UserItem:
				fmt.Fprintf(&b, "<section class=\"turn user\"><h3>You</h3><div class=\"body\">%s</div></section>\n", prose(it.Text))
			case transcript.AssistantItem:
				fmt.Fprintf(&b, "<section class=\"turn assistant\"><h3>Claude</h3><div class=\"body\">%s</div></section>\n", prose(it.Text))
			case transcript.ToolItem:
				d.toolHTML(&b, it, fm)
			case transcript.ThinkingItem:
				fmt.Fprintf(&b, "<div class=\"tool dim\">thinking (%s chars)</div>\n", html.EscapeString(it.Text))
			case transcript.ImageItem:
				b.WriteString("<div class=\"tool dim\">[image]</div>\n")
			case transcript.CompactItem:
				b.WriteString("<hr class=\"compact\" title=\"conversation compacted\">\n")
			case transcript.GapItem:
				fmt.Fprintf(&b, "<p class=\"note\">%s</p>\n", html.EscapeString(tooLargeNote(it.Text)))
			}
		}
	}
	turns(d.items)
	for _, a := range d.agents {
		fmt.Fprintf(&b, "<details class=\"agent\"><summary>Subagent: %s</summary>\n", html.EscapeString(oneLine(clean(agentTitle(a.Subagent)))))
		turns(a.items)
		b.WriteString("</details>\n")
	}
	b.WriteString("</main>\n</body>\n</html>\n")
	return []byte(b.String()), nil
}

func (d *document) toolHTML(b *strings.Builder, it transcript.Item, fm *chromahtml.Formatter) {
	line := "⚙ " + oneLine(clean(it.Tool))
	if s := oneLine(strip(transcript.ToolSummary(it.Tool, it.Input))); s != "" {
		line += " — " + s
	}
	errHTML := ""
	if it.Failed {
		errHTML = " <span class=\"err\">✗ error</span>"
		if e := oneLine(strip(transcript.ErrorLine(it))); e != "" {
			errHTML += ": " + html.EscapeString(e)
		}
	}
	var dets []transcript.Detail
	if d.opt.Tools {
		dets = transcript.ToolDetails(it.Tool, it.Input)
	}
	if len(dets) == 0 {
		fmt.Fprintf(b, "<div class=\"tool\">%s%s</div>\n", html.EscapeString(line), errHTML)
		return
	}
	fmt.Fprintf(b, "<details class=\"tool\"><summary>%s%s</summary>\n", html.EscapeString(line), errHTML)
	for _, det := range dets {
		b.WriteString(highlight(fm, strings.TrimRight(strip(det.Body), "\n"), det.Lang) + "\n")
	}
	b.WriteString("</details>\n")
}
