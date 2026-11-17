package transcript

import (
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

func TestFormatterPerProfile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		p    colorprofile.Profile
		want string
	}{
		{colorprofile.TrueColor, "terminal16m"},
		{colorprofile.ANSI256, "terminal256"},
		{colorprofile.Unknown, "terminal256"},
		{colorprofile.ANSI, "terminal16"},
		{colorprofile.ASCII, "noop"},
		{colorprofile.NoTTY, "noop"},
	}
	for _, c := range cases {
		if got := formatterName(c.p); got != c.want {
			t.Errorf("formatterName(%v) = %q, want %q", c.p, got, c.want)
		}
	}
}

func TestHighlightOutputPerProfile(t *testing.T) {
	t.Parallel()
	const src = `func main() { return "x" }`
	for _, p := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256, colorprofile.ANSI} {
		out := newHighlighter(true, p).lines(src, "a.go", "")
		if len(out) != 1 || !strings.Contains(out[0], "\x1b[") {
			t.Errorf("profile %v: no styling in %q", p, out)
		}
	}
	for _, p := range []colorprofile.Profile{colorprofile.ASCII, colorprofile.NoTTY} {
		out := newHighlighter(true, p).lines(src, "a.go", "")
		if len(out) != 1 || out[0] != src {
			t.Errorf("profile %v: got %q, want the plain source", p, out)
		}
	}
}

func TestTokensCoverBothThemes(t *testing.T) {
	t.Parallel()
	for _, tok := range []Token{TokAccent, TokMuted, TokGreen, TokRed, TokYellow, TokBlue, TokBot, TokCurBg} {
		if tok.Color(true) == nil || tok.Color(false) == nil {
			t.Errorf("token %+v has no color", tok)
		}
	}
}
