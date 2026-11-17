package ui

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

var sgrRE = regexp.MustCompile("\x1b\\[([0-9;:]*)m")

// colorParams lists the SGR sequences of s that set a foreground or
// background color.
func colorParams(s string) []string {
	var out []string
	for _, m := range sgrRE.FindAllStringSubmatch(s, -1) {
		ps := strings.FieldsFunc(m[1], func(r rune) bool { return r == ';' || r == ':' })
		for _, p := range ps {
			n, _ := strconv.Atoi(p)
			if (n >= 30 && n <= 38) || (n >= 40 && n <= 48) || (n >= 90 && n <= 97) || (n >= 100 && n <= 107) {
				out = append(out, m[0])
				break
			}
		}
	}
	return out
}

func hasAttr(s, attr string) bool {
	for _, m := range sgrRE.FindAllStringSubmatch(s, -1) {
		for _, p := range strings.Split(m[1], ";") {
			if p == attr {
				return true
			}
		}
	}
	return false
}

func newColorHarness(t *testing.T, noColor bool) (*harness, string) {
	t.Helper()
	dir := copyFixtures(t)
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) }
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", Now: now, StaticCursor: true, NoAnim: true, NoColor: noColor, Paint: true}, sessions)
	h := &harness{t: t, m: m}
	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	h.press("j")
	return h, dir
}

func TestNoColorViewHasNoColorSGR(t *testing.T) {
	t.Parallel()
	colored, _ := newColorHarness(t, false)
	if len(colorParams(colored.model().View().Content)) == 0 {
		t.Fatal("the colored view has no color SGR; the check below proves nothing")
	}
	h, dir := newColorHarness(t, true)
	v := h.model().View()
	if got := colorParams(v.Content); len(got) > 0 {
		t.Fatalf("no-color view holds color SGR %q", got)
	}
	if v.BackgroundColor != nil || v.ForegroundColor != nil {
		t.Error("no-color view paints the theme colors")
	}
	if !hasAttr(v.Content, "7") {
		t.Errorf("the cursor row is not reversed: %q", v.Content)
	}
	if !hasAttr(v.Content, "1") {
		t.Error("bold is lost")
	}
	golden(t, "list_preview_nocolor", normalize(v.Content, dir))
}

func TestNoColorPaletteKeepsAttributes(t *testing.T) {
	t.Parallel()
	p := buildPalette(true, true)
	cur := p.curBg.Render("x")
	if !hasAttr(cur, "1") || !hasAttr(cur, "7") {
		t.Errorf("cursor row style = %q, want bold and reverse", cur)
	}
	if s := p.muted.Render("x"); !hasAttr(s, "2") {
		t.Errorf("muted style = %q, want faint", s)
	}
	for name, s := range map[string]string{"accent": p.accent.Render("x"), "green": p.green.Render("x"), "red": p.red.Render("x"), "yellow": p.yellow.Render("x"), "blue": p.blue.Render("x")} {
		if c := colorParams(s); len(c) > 0 {
			t.Errorf("%s has color %q", name, c)
		}
	}
}

func TestStripColorKeepsAttributes(t *testing.T) {
	t.Parallel()
	in := "\x1b[1;38;5;81;48;2;1;2;3mA\x1b[0m \x1b[7;31mB\x1b[m \x1b[4;2;92mC\x1b[m"
	got := stripColor(in)
	if c := colorParams(got); len(c) > 0 {
		t.Fatalf("colors left in %q", got)
	}
	for _, want := range []string{"A", "B", "C"} {
		if !strings.Contains(got, want) {
			t.Errorf("text %q lost in %q", want, got)
		}
	}
	for _, attr := range []string{"1", "7", "4", "2"} {
		if !hasAttr(got, attr) {
			t.Errorf("attribute %s lost in %q", attr, got)
		}
	}
}
