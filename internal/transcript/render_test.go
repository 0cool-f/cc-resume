package transcript

import (
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

const fixture = "../store/testdata/claude/projects/-tmp-demo/aaaaaaaa-0000-4000-8000-000000000001.jsonl"

// fakeGitHubToken builds a GitHub-token-shaped value at runtime, so no
// secret-looking literal is committed; the seed keeps it reproducible.
func fakeGitHubToken() string {
	const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	r := rand.New(rand.NewSource(42))
	b := make([]byte, 36)
	for i := range b {
		b[i] = alnum[r.Intn(len(alnum))]
	}
	return "gh" + "p_" + string(b)
}

func render(t *testing.T, opt Options) Result {
	t.Helper()
	items, err := Load(fixture)
	if err != nil {
		t.Fatal(err)
	}
	opt.Width = 80
	opt.Dark = true
	return Render(items, opt)
}

func TestHiddenContent(t *testing.T) {
	t.Parallel()
	out := ansi.Strip(render(t, Options{}).Text)
	for _, banned := range []string{"ignore me", "meta text", "sidechain prompt", "file1", "hmm", "This session is being continued"} {
		if strings.Contains(out, banned) {
			t.Errorf("output contains hidden content %q", banned)
		}
	}
	for _, want := range []string{"Real first prompt", "Sure, running it.", "⚙ Bash — List files", "conversation compacted", "Second prompt with image", "[image]"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "ls -la") {
		t.Error("tool details shown while tools are off")
	}
}

func TestToolDetails(t *testing.T) {
	t.Parallel()
	out := ansi.Strip(render(t, Options{Tools: true}).Text)
	if !strings.Contains(out, "ls -la") {
		t.Errorf("Bash command missing with tools on:\n%s", out)
	}
}

func TestEditDiff(t *testing.T) {
	t.Parallel()
	r := &renderer{width: 80, tools: true, hl: newHighlighter(true, colorprofile.Unknown)}
	lines := r.details("Edit", []byte(`{"file_path":"a.go","old_string":"x := 1","new_string":"x := 2\ny := 3"}`))
	plain := ansi.Strip(strings.Join(lines, "\n"))
	if plain != "- x := 1\n+ x := 2\n+ y := 3" {
		t.Errorf("diff = %q", plain)
	}
}

func TestWriteTruncation(t *testing.T) {
	t.Parallel()
	r := &renderer{width: 80, tools: true, hl: newHighlighter(false, colorprofile.Unknown)}
	content := strings.Repeat("line\n", 100)
	lines := r.details("Write", []byte(`{"file_path":"a.txt","content":`+quote(content)+`}`))
	if len(lines) != maxWriteLines+1 || !strings.Contains(ansi.Strip(lines[len(lines)-1]), "70 more lines") {
		t.Errorf("got %d lines, last %q", len(lines), lines[len(lines)-1])
	}
}

func quote(s string) string {
	return `"` + strings.ReplaceAll(s, "\n", `\n`) + `"`
}

func TestExchangeWindow(t *testing.T) {
	t.Parallel()
	res := render(t, Options{Exchanges: 1})
	if res.Total != 2 || res.Hidden != 1 {
		t.Errorf("total=%d hidden=%d", res.Total, res.Hidden)
	}
	if out := ansi.Strip(res.Text); strings.Contains(out, "Real first prompt") || !strings.Contains(out, "Second prompt") {
		t.Errorf("window did not keep only the newest exchange:\n%s", out)
	}
}

func TestSummarize(t *testing.T) {
	t.Parallel()
	if got := summarize("Grep", []byte(`{"pattern":"foo.*bar"}`)); got != "foo.*bar" {
		t.Errorf("grep summary %q", got)
	}
	if got := summarize("Bash", []byte(`{"command":"a\nb"}`)); got != "a …" {
		t.Errorf("bash summary %q", got)
	}
}

func TestRenderMasksAndMarksSecrets(t *testing.T) {
	t.Parallel()
	id := "AKIA" + "QWERTYUIOPASDF1234"[:16]
	gh := "ghp_" + "aB3dE5gH7jK9mN1pQ3sT5vW7yZ9bD1fH3jL5"
	items := []Item{
		{Kind: UserItem, Text: "my key is " + id},
		{Kind: ToolItem, Tool: "Bash", Input: []byte(`{"command":"export T=` + gh + `"}`)},
	}
	res := Render(items, Options{Width: 80, Dark: true, Tools: true})
	plain := ansi.Strip(res.Text)
	for _, secret := range []string{id, gh, id[4:16], gh[8 : len(gh)-8]} {
		if strings.Contains(plain, secret) || strings.Contains(res.Text, secret) {
			t.Fatalf("cleartext %q… in output", secret[:6])
		}
	}
	for _, want := range []string{id[:4] + "…" + id[len(id)-2:], gh[:4] + "…" + gh[len(gh)-4:]} {
		if !strings.Contains(plain, want) {
			t.Errorf("masked %q missing:\n%s", want, plain)
		}
	}
	if len(res.Marks) != 3 { // prompt, tool summary and tool detail
		t.Fatalf("marks = %v", res.Marks)
	}
	lines := strings.Split(res.Text, "\n")
	for _, i := range res.Marks {
		if !strings.Contains(lines[i], "\x1b[7") && !strings.Contains(lines[i], ";7") {
			t.Errorf("line %d has no reverse-video highlight: %q", i, lines[i])
		}
	}
	if strings.ContainsAny(res.Text, "\ue000\ue001") {
		t.Error("sentinels leaked into the output")
	}
}

func TestLoadAgentKeepsSidechainTurns(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/agent-x.jsonl"
	body := `{"type":"user","isSidechain":true,"message":{"role":"user","content":"do it"}}
{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"done"},{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	items, err := LoadAgent(path)
	if err != nil || len(items) != 3 || items[0].Kind != UserItem || items[1].Text != "done" || items[2].Tool != "Bash" {
		t.Errorf("agent items = %+v (%v)", items, err)
	}
	if main, _ := Load(path); len(main) != 0 {
		t.Errorf("Load kept sidechain turns: %+v", main)
	}
}

func TestScanReportsMaskedFormsAndExchanges(t *testing.T) {
	t.Parallel()
	key := "AKIA" + strings.Repeat("Q7", 8)
	tok := fakeGitHubToken()
	items := []Item{
		{Kind: UserItem, Text: "one"},
		{Kind: AssistantItem, Text: "key " + key},
		{Kind: UserItem, Text: "two"},
		{Kind: ToolItem, Tool: "Bash", Input: []byte(`{"command":"export T=` + tok + `","description":"set"}`)},
		{Kind: UserItem, Text: "three"},
	}
	off := Render(items, Options{Width: 80, Dark: true, Exchanges: 1, Scan: true})
	if !off.Masked[key[:4]+"…"+key[len(key)-2:]] || len(off.Masked) != 1 || len(off.FindExch) != 1 || off.FindExch[0] != 0 {
		t.Errorf("tools off: masked %v exchanges %v", off.Masked, off.FindExch)
	}
	on := Render(items, Options{Width: 80, Dark: true, Tools: true, Exchanges: 1, Scan: true})
	if len(on.Masked) != 2 || len(on.FindExch) != 2 || on.FindExch[1] != 1 {
		t.Errorf("tools on: masked %v exchanges %v", on.Masked, on.FindExch)
	}
	if on.Hidden != 2 || len(on.Marks) != 0 {
		t.Errorf("hidden %d marks %v: findings of hidden exchanges must not be marked", on.Hidden, on.Marks)
	}
	if none := Render(items, Options{Width: 80, Dark: true}); none.Masked != nil {
		t.Error("scan ran without Options.Scan")
	}
}

func TestToolDetailsPlainAndMasked(t *testing.T) {
	t.Parallel()
	tok := fakeGitHubToken()
	d := ToolDetails("Bash", []byte(`{"command":"echo `+tok+`"}`))
	if len(d) != 1 || d[0].Lang != "bash" || strings.Contains(d[0].Body, tok) {
		t.Errorf("bash detail = %+v", d)
	}
	d = ToolDetails("Edit", []byte(`{"file_path":"a.go","old_string":"a\nb","new_string":"c"}`))
	if len(d) != 1 || d[0].Lang != "diff" || d[0].Body != "- a\n- b\n+ c" {
		t.Errorf("edit detail = %+v", d)
	}
	if d := ToolDetails("Write", []byte(`{"file_path":"x.go","content":"package x"}`)); len(d) != 1 || d[0].Lang != "go" {
		t.Errorf("write detail = %+v", d)
	}
	if ToolDetails("Read", []byte(`{"file_path":"x"}`)) != nil {
		t.Error("Read has no details")
	}
}

func TestPromptLines(t *testing.T) {
	t.Parallel()
	items := []Item{
		{Kind: UserItem, Text: "one"}, {Kind: AssistantItem, Text: "a1"},
		{Kind: ToolItem, Tool: "Bash"},
		{Kind: UserItem, Text: "two"}, {Kind: AssistantItem, Text: "a2"},
		{Kind: UserItem, Text: "three"},
	}
	for _, ex := range []int{0, 2} {
		res := Render(items, Options{Width: 80, Dark: true, Exchanges: ex})
		lines := strings.Split(ansi.Strip(res.Text), "\n")
		want := 3
		if ex == 2 {
			want = 2
		}
		if len(res.Prompts) != want {
			t.Fatalf("exchanges %d: prompts %v", ex, res.Prompts)
		}
		for _, l := range res.Prompts {
			if lines[l] != "▌ You" {
				t.Errorf("exchanges %d: line %d is %q", ex, l, lines[l])
			}
		}
	}
}

func TestRenderStripsTerminalEscapesFromData(t *testing.T) {
	t.Parallel()
	osc := "\x1b]52;c;ZXZpbA==\x07\x1b[2J\u009b31m"
	input := []byte(`{"command":"echo ` + `\u001b]52;c;ZXZpbA==\u0007` + `","description":"run \u001b[2J"}`)
	items := []Item{
		{Kind: UserItem, Text: "prompt " + osc},
		{Kind: AssistantItem, Text: "answer " + osc},
		{Kind: ToolItem, Tool: "Bash", Input: input},
	}
	for _, tools := range []bool{false, true} {
		out := ansi.Strip(Render(items, Options{Width: 80, Dark: true, Tools: tools}).Text)
		if strings.ContainsAny(out, "\x1b\x07\u009b") {
			t.Errorf("tools=%v: output holds a control character from the data: %q", tools, out)
		}
	}
	if s := ToolSummary("Bash", input); strings.ContainsAny(s, "\x1b\x07") {
		t.Errorf("ToolSummary = %q", s)
	}
	for _, d := range ToolDetails("Bash", input) {
		if strings.ContainsAny(d.Body, "\x1b\x07") {
			t.Errorf("ToolDetails = %q", d.Body)
		}
	}
}

func TestToolNamesAreStrippedAndMasked(t *testing.T) {
	t.Parallel()
	key := "AKIA" + "QWERTYUIOPASDFGH"
	out := Render([]Item{{Kind: UserItem, Text: "x"}, {Kind: ToolItem, Tool: "Bash\x1b[31m " + key[:8] + "\x07" + key[8:], Input: []byte(`{}`)}}, Options{Width: 80, Tools: true}).Text
	if strings.Contains(out, "\x1b[31mBash") || strings.ContainsRune(out, 0x07) {
		t.Errorf("the tool name carries an escape sequence: %q", out)
	}
	if strings.Contains(out, key) {
		t.Error("a key hidden in the tool name is shown")
	}
}
