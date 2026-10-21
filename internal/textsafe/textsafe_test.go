package textsafe

import "testing"

func TestStripAndOneLine(t *testing.T) {
	t.Parallel()
	osc := "\x1b]52;c;AAAA\x07"
	cases := []struct{ in, strip, one string }{
		{"plain text", "plain text", "plain text"},
		{"a\tb\nc", "a\tb\nc", "a b c"},
		{"x" + osc + "y", "x]52;c;AAAAy", "x]52;c;AAAAy"},
		{"c1\u009b31mred\u0085", "c1" + "31mred", "c131mred"},
		{"del\x7fcr\rend", "delcrend", "delcrend"},
		{"bad\x9bbyte", "badbyte", "badbyte"},
		{"rtl\u202eevil\u2066", "rtlevil", "rtlevil"},
		{"émoji 🙂 ünï", "émoji 🙂 ünï", "émoji 🙂 ünï"},
	}
	for _, c := range cases {
		if got := Strip(c.in); got != c.strip {
			t.Errorf("Strip(%q) = %q, want %q", c.in, got, c.strip)
		}
		if got := OneLine(c.in); got != c.one {
			t.Errorf("OneLine(%q) = %q, want %q", c.in, got, c.one)
		}
	}
}

func TestKeepSGR(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want string }{
		{"\x1b[1;38;2;1;2;3mhi\x1b[m", "\x1b[1;38;2;1;2;3mhi\x1b[m"},
		{"a\x1b]52;c;AAAA\x07b", "ab"},
		{"a\x1b]0;t\x1b\\b", "ab"},
		{"a\x1b[2Jb\x1b[?1049hc", "abc"},
		{"a\x1bPdcs\x1b\\b", "ab"},
		{"a\x07\x7f\rb\tc\nd", "ab\tc\nd"},
		{"a\u009b31mb\x9b", "a31mb"},
		{"trailing\x1b", "trailing"},
		{"open\x1b]52;c;never ends", "open"},
		{"keep ünï 🙂 ┃", "keep ünï 🙂 ┃"},
	}
	for _, c := range cases {
		if got := KeepSGR(c.in); got != c.want {
			t.Errorf("KeepSGR(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
