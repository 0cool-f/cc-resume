package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// fitsScreen reports whether the rendered view stays within w columns and h
// rows.
func fitsScreen(content string, w, h int) (bool, string) {
	lines := strings.Split(content, "\n")
	if len(lines) > h {
		return false, fmt.Sprintf("%d lines", len(lines))
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > w {
			return false, fmt.Sprintf("line of %d cells: %q", ansi.StringWidth(l), ansi.Strip(l))
		}
	}
	return true, ""
}

func TestViewNeverExceedsTheWindow(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	surfaces := [][]string{
		{}, {"tab"}, {"/"}, {"?"}, {"r"}, {"e"}, {"d"}, {"x"}, {"R"}, {"A"}, {"o"}, {"L"}, {"p"},
		{"2"}, {"2", "tab"}, {"2", "/"}, {"2", "space", "d"}, {"2", "p"},
		{"3"}, {"3", "tab"}, {"3", "/"}, {"3", "space", "d"},
		{"4"},
	}
	sizes := [][2]int{
		{1, 1}, {8, 3}, {10, 3}, {20, 5}, {40, 10}, {minWidth - 1, minHeight}, {minWidth, minHeight - 1},
		{minWidth - 1, minHeight - 1}, {minWidth, minHeight}, {minWidth + 1, minHeight + 1},
		{80, 24}, {99, 30}, {100, 30}, {120, 40}, {200, 12}, {60, 60},
	}
	for _, s := range surfaces {
		for _, sz := range sizes {
			h := *base
			h.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			h.press(s...)
			if ok, why := fitsScreen(h.model().View().Content, sz[0], sz[1]); !ok {
				t.Errorf("keys %v at %dx%d: %s", s, sz[0], sz[1], why)
			}
		}
	}
}

func TestEverySizeFromTheMinimumFits(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	surfaces := [][]string{{}, {"tab"}, {"?"}, {"r"}, {"e"}, {"d"}, {"A"}, {"2", "tab"}, {"2", "space", "d"}, {"3", "space", "d"}, {"4"}}
	for _, s := range surfaces {
		for w := minWidth; w <= 130; w++ {
			for _, hh := range []int{minHeight, minHeight + 1, 20} {
				h := *base
				h.send(tea.WindowSizeMsg{Width: w, Height: hh})
				h.press(s...)
				if ok, why := fitsScreen(h.model().View().Content, w, hh); !ok {
					t.Fatalf("keys %v at %dx%d: %s", s, w, hh, why)
				}
			}
		}
	}
}

func TestTooSmallNotice(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	h := *base
	h.send(tea.WindowSizeMsg{Width: 40, Height: 10})
	got := h.screen()
	if !strings.Contains(strings.Join(strings.Fields(got), " "), "Window too small: 40x10 (minimum 60x12)") {
		t.Errorf("notice = %q", got)
	}
	if strings.Contains(got, "Sessions") {
		t.Errorf("the tab bar is drawn below the minimum size: %q", got)
	}
	h.send(tea.WindowSizeMsg{Width: minWidth, Height: minHeight})
	if strings.Contains(h.screen(), "too small") {
		t.Error("notice at the minimum size")
	}
}

func TestTooSmallKeepsKeysAndIgnoresMouse(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	h := *base
	h.send(tea.WindowSizeMsg{Width: 30, Height: 8})
	h.press("2")
	if h.model().tab != tabMemories {
		t.Error("tab key ignored in a small window")
	}
	h.click(5, 7) // the help line row
	h.click(1, 0)
	if h.model().tab != tabMemories || h.model().mode != modeNormal {
		t.Error("a click acted in a window too small to draw")
	}
	h.press("q")
	if !h.quit {
		t.Error("q did not quit in a small window")
	}
}

func TestTooSmallWriteJobStillEnds(t *testing.T) {
	t.Parallel()
	base, _ := newViewsHarness(t)
	h := *base
	m := h.model()
	if !m.beginWrite(false) {
		t.Fatal("no write job")
	}
	h.m = *m
	h.send(tea.WindowSizeMsg{Width: 20, Height: 5})
	h.press("q")
	if h.quit || h.model().job == nil {
		t.Error("quit ended the process during a write job")
	}
	m = h.model()
	m.endWrite()
	h.m = *m
	h.press("q")
	if !h.quit {
		t.Error("q did not quit after the job ended")
	}
}
