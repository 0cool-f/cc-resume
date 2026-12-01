package main

import (
	"io"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

func TestNoColorRequested(t *testing.T) {
	t.Parallel()
	env := func(kv map[string]string) func(string) string {
		return func(k string) string { return kv[k] }
	}
	cases := []struct {
		name string
		flag bool
		env  map[string]string
		want bool
	}{
		{"nothing", false, nil, false},
		{"flag", true, nil, true},
		{"env 1", false, map[string]string{"NO_COLOR": "1"}, true},
		{"clicolor 0", false, map[string]string{"CLICOLOR": "0"}, true},
		{"clicolor 1", false, map[string]string{"CLICOLOR": "1"}, false},
		{"clicolor empty", false, map[string]string{"CLICOLOR": ""}, false},
		{"env any value", false, map[string]string{"NO_COLOR": "false"}, true},
		{"env empty", false, map[string]string{"NO_COLOR": ""}, false},
		{"both", true, map[string]string{"NO_COLOR": "1"}, true},
	}
	for _, c := range cases {
		if got := noColorRequested(c.flag, env(c.env)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestColorProfileNoColor(t *testing.T) {
	t.Parallel()
	if got := colorProfile(true, io.Discard, []string{"COLORTERM=truecolor"}); got != colorprofile.ASCII {
		t.Errorf("no-color profile = %v, want Ascii", got)
	}
}

func TestDarkFromColorFGBG(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in       string
		dark, ok bool
	}{
		{"15;0", true, true},
		{"0;15", false, true},
		{"15;default;0", true, true},
		{"0;7", false, true},
		{"7;8", true, true},
		{"", false, false},
		{"15", false, false},
		{"15;default", false, false},
		{"15;99", false, false},
	}
	for _, c := range cases {
		dark, ok := darkFromColorFGBG(c.in)
		if dark != c.dark || ok != c.ok {
			t.Errorf("darkFromColorFGBG(%q) = %v, %v; want %v, %v", c.in, dark, ok, c.dark, c.ok)
		}
	}
}
