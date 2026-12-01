package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStartupMode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		list, tty bool
		want      startMode
	}{
		{"terminal", false, true, modeTUI},
		{"piped", false, false, modeList},
		{"list on terminal", true, true, modeList},
		{"list piped", true, false, modeList},
	}
	for _, c := range cases {
		if got := startupMode(c.list, c.tty); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestUsage(t *testing.T) {
	t.Parallel()
	fs := flag.NewFlagSet("cc-resume", flag.ContinueOnError)
	fs.Bool("list", false, "print the table")
	var buf bytes.Buffer
	fs.SetOutput(&buf)
	usage(fs)
	out := buf.String()
	for _, want := range []string{
		"Usage: cc-resume",
		"Examples:",
		"cc-resume --list ",
		"--delete --dry-run <id>",
		"--delete --yes --project <dir> <id>",
		"--redact --dry-run <id>",
		"--claude-dir <dir>",
		"Flags:\n",
		"-list",
		"print the table",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("usage lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "Examples:") > strings.Index(out, "Flags:") {
		t.Error("examples must come before the flag list")
	}
}

func TestExitCode(t *testing.T) {
	t.Parallel()
	base := errors.New("interrupted: 2 files not processed")
	stopped := func(cause error) context.Context {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(cause)
		return ctx
	}
	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want int
	}{
		{"plain error", context.Background(), base, 1},
		{"interrupt", stopped(stopCause{sig: os.Interrupt}), base, 130},
		{"bare cause", stopped(errStopSignal), base, 130},
		{"other cause", stopped(errors.New("boom")), base, 1},
		{"success", stopped(errStopSignal), nil, 0},
	}
	for _, c := range cases {
		err := stopExit(c.ctx, c.err)
		got := 0
		if err != nil {
			got = exitCode(err)
			if err.Error() != base.Error() {
				t.Errorf("%s: message changed to %q", c.name, err)
			}
		}
		if got != c.want {
			t.Errorf("%s: exit code %d, want %d", c.name, got, c.want)
		}
	}
}

func TestListTitleCells(t *testing.T) {
	t.Parallel()
	if got := listTitle("short"); got != "short" {
		t.Errorf("short title changed: %q", got)
	}
	ascii := listTitle(strings.Repeat("a", 200))
	if w := ansi.StringWidth(ascii); w != listTitleWidth || !strings.HasSuffix(ascii, "…") {
		t.Errorf("ascii title: width %d, %q", w, ascii)
	}
	wide := listTitle(strings.Repeat("日本語", 40))
	if w := ansi.StringWidth(wide); w > listTitleWidth || !strings.HasSuffix(wide, "…") {
		t.Errorf("wide title: width %d, %q", w, wide)
	}
	if got := listTitle("a\nb"); strings.ContainsAny(got, "\n\r") {
		t.Errorf("title keeps a line break: %q", got)
	}
}
