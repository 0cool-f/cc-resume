package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cc-resume/internal/secrets"

	"github.com/charmbracelet/colorprofile"

	"github.com/charmbracelet/x/ansi"
)

func joinLines(ls []dline) string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.s
	}
	return strings.Join(out, "\n")
}

// showRows renders diff rows as "<kind> <text>" lines.
func showRows(rows []diffRow, a, b []string) string {
	var out []string
	for _, r := range rows {
		switch r.kind {
		case rowDel:
			out = append(out, "- "+a[r.a])
		case rowAdd:
			out = append(out, "+ "+b[r.b])
		case rowKeep:
			out = append(out, "  "+b[r.b])
		default:
			out = append(out, "  …")
		}
	}
	return strings.Join(out, "\n")
}

func numbered(n int, prefix string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return out
}

func TestLineDiff(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, old, new, want string
	}{
		{"insert", "a\nb", "a\nx\nb", "  a\n+ x\n  b"},
		{"delete", "a\nx\nb", "a\nb", "  a\n- x\n  b"},
		{"replace", "a\nold\nb", "a\nnew\nb", "  a\n- old\n+ new\n  b"},
		{"identical", "a\nb", "a\nb", ""},
		{"both empty", "", "", ""},
		{"only new", "", "a\nb", "+ a\n+ b"},
		{"only old", "a\nb", "", "- a\n- b"},
		{"trailing newline ignored", "a\n", "a", ""},
		{"swap", "a\nb", "b\na", "- a\n  b\n+ a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rows, a, b := diffOf(tc.old, tc.new)
			if got := showRows(rows, a, b); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestDiffContextAndGaps(t *testing.T) {
	t.Parallel()
	a := numbered(20, "l")
	b := append([]string{}, a...)
	b[2], b[15] = "X", "Y"
	rows, _, _ := diffOf(strings.Join(a, "\n"), strings.Join(b, "\n"))
	got := showRows(rows, a, b)
	want := "  l0\n  l1\n- l2\n+ X\n  l3\n  l4\n  …\n  l13\n  l14\n- l15\n+ Y\n  l16\n  l17"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestDiffAboveBoundFallsBack(t *testing.T) {
	t.Parallel()
	a, b := numbered(1500, "old"), numbered(1500, "new")
	a[700], b[700] = "same", "same"
	rows := lineDiff(a, b)
	if len(rows) != len(a)+len(b) {
		t.Fatalf("%d rows, want %d", len(rows), len(a)+len(b))
	}
	for i, r := range rows {
		want := rune(rowDel)
		if i >= len(a) {
			want = rowAdd
		}
		if r.kind != want {
			t.Fatalf("row %d kind %q, want %q", i, r.kind, want)
		}
	}
	small := lineDiff(a[:100], b[:100])
	if len(small) != 200 {
		t.Errorf("small edit got %d rows", len(small))
	}
}

func TestDiffReconstructs(t *testing.T) {
	t.Parallel()
	a := strings.Split("a b c d e f g h", " ")
	b := strings.Split("a c x d f g y h", " ")
	var gotA, gotB []string
	for _, r := range lineDiff(a, b) {
		switch r.kind {
		case rowDel:
			gotA = append(gotA, a[r.a])
		case rowAdd:
			gotB = append(gotB, b[r.b])
		case rowKeep:
			gotA, gotB = append(gotA, a[r.a]), append(gotB, b[r.b])
		}
	}
	if strings.Join(gotA, "") != strings.Join(a, "") || strings.Join(gotB, "") != strings.Join(b, "") {
		t.Errorf("old %v new %v", gotA, gotB)
	}
}

func TestEditDiffCapHint(t *testing.T) {
	t.Parallel()
	r := &renderer{width: 80, tools: true, hl: newHighlighter(true, colorprofile.Unknown)}
	old := strings.Join(numbered(100, "a"), "\\n")
	lines := r.details("Edit", []byte(`{"file_path":"a.txt","old_string":"`+old+`","new_string":"z"}`))
	last := ansi.Strip(lines[len(lines)-1].s)
	if len(lines) != maxDiffLines+1 || !strings.Contains(last, "more lines") || !strings.Contains(last, "export shows the whole edit") {
		t.Errorf("%d lines, last %q", len(lines), last)
	}
}

func TestDiffTint(t *testing.T) {
	t.Parallel()
	for _, dark := range []bool{true, false} {
		out := Render([]Item{{Kind: UserItem, Text: "x"}, {Kind: ToolItem, Tool: "Edit", Input: []byte(`{"file_path":"a.go","old_string":"x := 1","new_string":"x := 2"}`)}},
			Options{Width: 80, Dark: dark, Tools: true}).Text
		if strings.Count(out, "48;") < 2 {
			t.Errorf("dark=%v: removed and added lines carry no background tint:\n%q", dark, out)
		}
	}
}

func TestWrapHangWide(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		strings.Repeat("世界", 40),
		strings.Repeat("a😀", 40),
		strings.Repeat("word ", 40),
	} {
		for _, width := range []int{20, 21, 33} {
			parts := wrapHang(s, width, 2)
			if len(parts) > maxWrapLines {
				t.Errorf("%d lines for width %d", len(parts), width)
			}
			for i, p := range parts {
				if w := ansi.StringWidth(p); w > width {
					t.Errorf("width %d line %d is %d cells: %q", width, i, w, p)
				}
				if i > 0 && !strings.HasPrefix(p, "  ") {
					t.Errorf("continuation %d has no hanging indent: %q", i, p)
				}
			}
			if last := ansi.Strip(parts[len(parts)-1]); !strings.HasSuffix(last, "…") {
				t.Errorf("long line is not ended by an ellipsis: %q", last)
			}
		}
	}
	if got := wrapHang("short", 20, 2); len(got) != 1 || got[0] != "short" {
		t.Errorf("short line = %q", got)
	}
}

func TestLongToolLineWraps(t *testing.T) {
	t.Parallel()
	path := "/home/user/" + strings.Repeat("dir/", 12) + "file.go"
	out := ansi.Strip(Render([]Item{{Kind: UserItem, Text: "x"}, {Kind: ToolItem, Tool: "Read", Input: []byte(`{"file_path":"` + path + `"}`)}}, Options{Width: 40}).Text)
	lines := 0
	for l := range strings.SplitSeq(out, "\n") {
		if strings.Contains(l, "dir/") {
			lines++
			if ansi.StringWidth(l) > 40 {
				t.Errorf("line over the width: %q", l)
			}
		}
	}
	if lines < 2 {
		t.Errorf("long line was not wrapped:\n%s", out)
	}
}

func writeSession(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFailedToolImageAndThinking(t *testing.T) {
	t.Parallel()
	tok := fakeGitHubToken()
	p := writeSession(t,
		`{"type":"user","message":{"role":"user","content":"go"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[`+
			`{"type":"thinking","thinking":"secret reasoning here","signature":"x"},`+
			`{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"false"}},`+
			`{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"true"}},`+
			`{"type":"image","source":{"type":"base64","data":"AAAA"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[`+
			`{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"command failed with `+tok+`\nsecond line"},`+
			`{"type":"tool_result","tool_use_id":"t2","content":"fine"}]}}`,
		`{"type":"user","message":{"role":"user","content":[`+
			`{"type":"tool_result","tool_use_id":"t9","content":[{"type":"text","text":"shot"},{"type":"image","source":{"data":"AAAA"}}]}]}}`)
	items, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	res := Render(items, Options{Width: 100, Dark: true})
	out := ansi.Strip(res.Text)
	for _, want := range []string{"∴ thinking (21 chars)", "[image]", "✗ error: command failed with"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"secret reasoning", tok, "second line"} {
		if strings.Contains(out, banned) {
			t.Errorf("output shows %q:\n%s", banned, out)
		}
	}
	if strings.Count(out, "✗ error") != 1 {
		t.Errorf("only the failed call carries a marker:\n%s", out)
	}
	if strings.Count(out, "[image]") != 2 {
		t.Errorf("want an image stub for the assistant and the tool result image:\n%s", out)
	}
	if len(res.Marks) != 1 {
		t.Errorf("marks = %v, want the masked error line only", res.Marks)
	}
	scan := Render(items, Options{Width: 100, Dark: true, Scan: true})
	if len(scan.Masked) != 1 || len(scan.FindExch) != 1 {
		t.Errorf("scan masked %v exchanges %v", scan.Masked, scan.FindExch)
	}
	for m := range scan.Masked {
		if m == "" || strings.Contains(m, tok) {
			t.Errorf("masked form %q", m)
		}
	}
}

func TestErrorLineMasksAcrossControlCharacters(t *testing.T) {
	t.Parallel()
	tok := fakeGitHubToken()
	it := Item{Kind: ToolItem, Tool: "Bash", Failed: true, Err: tok[:8] + "\x07" + tok[8:] + "\nnext"}
	got := ErrorLine(it)
	if strings.Contains(got, tok[:8]) || strings.Contains(got, "\x1b") || strings.Contains(got, "next") {
		t.Errorf("ErrorLine = %q", got)
	}
	if !strings.Contains(got, secrets.MarkOpen) {
		t.Errorf("masked value lost its sentinels: %q", got)
	}
	if ErrorLine(Item{Kind: ToolItem, Err: "x"}) != "" {
		t.Error("a call that did not fail has an error line")
	}
}

func TestErrorLineTruncatedToWidth(t *testing.T) {
	t.Parallel()
	it := Item{Kind: ToolItem, Tool: "Bash", Failed: true, Err: strings.Repeat("世", 100)}
	out := ansi.Strip(Render([]Item{{Kind: UserItem, Text: "x"}, it}, Options{Width: 40}).Text)
	for l := range strings.SplitSeq(out, "\n") {
		if ansi.StringWidth(l) > 40 {
			t.Errorf("line over the width: %q", l)
		}
	}
	if !strings.Contains(out, "…") {
		t.Errorf("no truncation mark:\n%s", out)
	}
}
