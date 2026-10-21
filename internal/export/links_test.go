package export

import (
	"strings"
	"testing"
)

// Transcript text can come from tool output, so no link in the HTML export may
// carry a script scheme, and the page forbids scripts and remote loads.
func TestHTMLExportRefusesScriptLinks(t *testing.T) {
	t.Parallel()
	s := sessionOf(t,
		`{"type":"user","message":{"role":"user","content":"[a](javascript:alert(1)) <javascript:alert(2)> <JaVaScRiPt:alert(3)> [b](  java\tscript:alert(4)) <script>alert(5)</script> <img src=x onerror=alert(6)> [ok](https://example.com/x) <https://example.org> <me@example.com>"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"[c](data:text/html,x) [d](vbscript:x) [e](VBScript:x) [rel](docs/a.md)"}]}}`)
	out, err := Build(s, Options{Format: HTML, Tools: true})
	if err != nil {
		t.Fatal(err)
	}
	h := strings.ToLower(string(out))
	for _, bad := range []string{"href=\"javascript", "href=\"java", "href=\"data:", "href=\"vbscript", "<script>alert", "onerror=", "<img"} {
		if i := strings.Index(h, bad); i >= 0 {
			t.Errorf("HTML contains %q: …%s…", bad, h[max(0, i-40):min(len(h), i+60)])
		}
	}
	for _, good := range []string{`href="https://example.com/x"`, `href="https://example.org"`, `href="mailto:me@example.com"`, `href="docs/a.md"`, "content-security-policy", "default-src 'none'"} {
		if !strings.Contains(h, good) {
			t.Errorf("HTML lacks %q", good)
		}
	}
}

func TestLinkAllowed(t *testing.T) {
	t.Parallel()
	for dest, want := range map[string]bool{
		"https://x": true, "HTTP://x": true, "mailto:a@b": true, "a/b.md": true, "#frag": true, "?q=1": true, "x:y/../z": false,
		"javascript:x": false, " javascript:x": false, "\x01javascript:x": false, "java\nscript:x": false, "data:x": false, "file:///etc": false,
		"c:\\x": false, "./a:b": true,
	} {
		if got := linkAllowed([]byte(dest)); got != want {
			t.Errorf("linkAllowed(%q) = %v, want %v", dest, got, want)
		}
	}
}
