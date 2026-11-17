package export

import (
	"encoding/json"
	"flag"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/secrets"
	"cc-resume/internal/store"
)

var update = flag.Bool("update", false, "rewrite golden files")

const sessID = "abcdef12-0000-4000-8000-000000000001"

func fakeStr(seed int64, n int, alphabet string) string {
	r := rand.New(rand.NewSource(seed))
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

type fakes struct{ aws, gh, jwt string }

func newFakes() fakes {
	return fakes{
		aws: "AKIA" + fakeStr(1, 16, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"),
		gh:  "ghp_" + fakeStr(2, 36, alnum),
		jwt: "eyJ" + fakeStr(3, 20, alnum) + ".eyJ" + fakeStr(5, 30, alnum) + "." + fakeStr(6, 43, alnum),
	}
}

func (f fakes) all() []string { return []string{f.aws, f.gh, f.jwt} }

// masked is the display form of a secret: first four and last two characters
// of a 20 to 31 character value, first and last four of a longer one.
func masked(v string) string {
	if len(v) >= 32 {
		return v[:4] + "…" + v[len(v)-4:]
	}
	return v[:4] + "…" + v[len(v)-2:]
}

func jsonl(t *testing.T, recs ...map[string]any) string {
	t.Helper()
	var b strings.Builder
	for _, r := range recs {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	return b.String()
}

func msg(typ string, content any) map[string]any {
	return map[string]any{"type": typ, "timestamp": "2026-06-01T10:00:00.000Z", "cwd": "/tmp/demo",
		"message": map[string]any{"role": typ, "content": content}}
}

func text(s string) []map[string]any { return []map[string]any{{"type": "text", "text": s}} }

func tool(name string, input map[string]any) []map[string]any {
	return []map[string]any{{"type": "tool_use", "id": "toolu_1", "name": name, "input": input}}
}

// fixture writes a session with secrets in prose, a tool call and a subagent
// and returns it as scanned.
func fixture(t *testing.T, f fakes) store.Session {
	t.Helper()
	dir := t.TempDir()
	proj := filepath.Join(dir, "projects", "-tmp-demo")
	sub := filepath.Join(proj, sessID, "subagents")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	main := jsonl(t,
		msg("user", "How do I configure <b>the</b> access?"),
		msg("assistant", text("Use this key "+f.aws+" like so:\n\n```sh\nexport KEY="+f.aws+"\n```\n\n- first\n- second")),
		msg("assistant", tool("Bash", map[string]any{"command": "export GH=" + f.gh + "\nls", "description": "Set token"})),
		msg("assistant", tool("Edit", map[string]any{"file_path": "a.go", "old_string": "x := 1", "new_string": "x := 2"})),
		msg("assistant", tool("Read", map[string]any{"file_path": "/tmp/demo/a.go"})),
		msg("assistant", []map[string]any{
			{"type": "thinking", "thinking": "private reasoning", "signature": "sig"},
			{"type": "tool_use", "id": "toolu_9", "name": "Bash", "input": map[string]any{"command": "make deploy"}},
			{"type": "image", "source": map[string]any{"type": "base64", "data": "AAAA"}},
		}),
		msg("user", []map[string]any{{"type": "tool_result", "tool_use_id": "toolu_9", "is_error": true, "content": "deploy failed for " + f.aws + "\nsecond line"}}),
		map[string]any{"type": "system", "subtype": "compact_boundary", "timestamp": "2026-06-01T10:01:00.000Z"},
		msg("user", "thanks"),
		map[string]any{"type": "custom-title", "customTitle": "Config & keys: the <demo>", "sessionId": sessID},
	)
	if err := os.WriteFile(filepath.Join(proj, sessID+".jsonl"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	subRecs := jsonl(t,
		map[string]any{"type": "user", "isSidechain": true, "timestamp": "2026-06-01T10:00:30.000Z", "message": map[string]any{"role": "user", "content": "Find the token " + f.jwt}},
		map[string]any{"type": "assistant", "isSidechain": true, "timestamp": "2026-06-01T10:00:31.000Z", "message": map[string]any{"role": "assistant", "content": text("Found it.")}},
	)
	os.WriteFile(filepath.Join(sub, "agent-a1.jsonl"), []byte(subRecs), 0o644)
	os.WriteFile(filepath.Join(sub, "agent-a1.meta.json"), []byte(`{"agentType":"Explore","description":"Look for tokens"}`), 0o644)
	list, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil || len(list) != 1 {
		t.Fatalf("scan: %v %v", list, err)
	}
	s := list[0]
	s.Started = time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	s.LastActive = time.Date(2026, 6, 1, 10, 1, 0, 0, time.UTC)
	return s
}

func fixedNow() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) }

func opts(f Format, tools, subs bool) Options {
	return Options{Format: f, Tools: tools, Subagents: subs, Now: fixedNow}
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != string(got) {
		t.Errorf("%s differs from the golden file; run with -update to accept\n--- got ---\n%s", name, got)
	}
}

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func TestGoldenMarkdown(t *testing.T) {
	b, err := Build(fixture(t, newFakes()), opts(Markdown, true, true))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "session_full.md", b)
}

func TestGoldenMarkdownPlain(t *testing.T) {
	b, err := Build(fixture(t, newFakes()), opts(Markdown, false, false))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "session_plain.md", b)
}

func TestGoldenHTML(t *testing.T) {
	b, err := Build(fixture(t, newFakes()), opts(HTML, true, true))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "session_full.html", b)
}

func TestMaskingEverywhere(t *testing.T) {
	t.Parallel()
	f := newFakes()
	s := fixture(t, f)
	for _, format := range []Format{Markdown, HTML} {
		for _, flags := range [][2]bool{{false, false}, {true, true}} {
			b, err := Build(s, opts(format, flags[0], flags[1]))
			if err != nil {
				t.Fatal(err)
			}
			out := string(b)
			for _, secret := range f.all() {
				for _, frag := range []string{secret, secret[8 : len(secret)-8]} {
					if strings.Contains(out, frag) {
						t.Fatalf("%s tools=%v subs=%v: cleartext fragment %q…", format, flags[0], flags[1], frag[:6])
					}
				}
			}
			if !strings.Contains(out, masked(f.aws)) {
				t.Errorf("%s: masked AWS key missing", format)
			}
			if strings.ContainsAny(out, secrets.MarkOpen+secrets.MarkClose) {
				t.Errorf("%s: highlight sentinels leaked", format)
			}
			if flags[0] && !strings.Contains(out, masked(f.gh)) {
				t.Errorf("%s: masked token missing from tool details", format)
			}
			if flags[1] != strings.Contains(out, masked(f.jwt)) {
				t.Errorf("%s subs=%v: subagent content presence wrong", format, flags[1])
			}
		}
	}
	awsKey := regexp.MustCompile(`AKIA[0-9A-Z]{16}`)
	b, _ := Build(s, opts(Markdown, true, true))
	if awsKey.Match(b) {
		t.Error("AWS key pattern in output")
	}
}

func TestToolDetailsOnlyWhenRequested(t *testing.T) {
	t.Parallel()
	s := fixture(t, newFakes())
	plain, _ := Build(s, opts(Markdown, false, false))
	full, _ := Build(s, opts(Markdown, true, false))
	if strings.Contains(string(plain), "```bash") || !strings.Contains(string(plain), "⚙ **Bash** — Set token") {
		t.Errorf("plain export:\n%s", plain)
	}
	if !strings.Contains(string(full), "```bash\nexport GH=") || !strings.Contains(string(full), "```diff\n- x := 1\n+ x := 2") {
		t.Errorf("full export:\n%s", full)
	}
	if strings.Contains(string(plain), "## Subagents") || strings.Contains(string(full), "## Subagents") {
		t.Error("subagents included without the option")
	}
}

func TestHTMLIsSelfContained(t *testing.T) {
	t.Parallel()
	b, _ := Build(fixture(t, newFakes()), opts(HTML, true, true))
	out := string(b)
	for _, want := range []string{"prefers-color-scheme:dark", "<details class=\"tool\">", "<details class=\"agent\">", ".chroma", "Config &amp; keys: the &lt;demo&gt;"} {
		if !strings.Contains(out, want) {
			t.Errorf("html lacks %q", want)
		}
	}
	for _, banned := range []string{"<script", "http://", "https://", "<link", "src=", "<b>the</b>"} {
		if strings.Contains(out, banned) {
			t.Errorf("html contains %q", banned)
		}
	}
}

func TestWriteNeverOverwrites(t *testing.T) {
	t.Parallel()
	s := fixture(t, newFakes())
	dir := filepath.Join(t.TempDir(), "out")
	o := opts(Markdown, false, false)
	o.Dir = dir
	first, err := Write(s, o)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := filepath.Base(first), "2026-06-01-config-keys-the-demo-abcdef12.md"; got != want {
		t.Errorf("name = %q, want %q", got, want)
	}
	os.WriteFile(first, []byte("precious"), 0o600)
	second, err := Write(s, o)
	if err != nil {
		t.Fatal(err)
	}
	third, _ := Write(s, o)
	if filepath.Base(second) != "2026-06-01-config-keys-the-demo-abcdef12-2.md" || filepath.Base(third) != "2026-06-01-config-keys-the-demo-abcdef12-3.md" {
		t.Errorf("suffixes: %s %s", second, third)
	}
	if b, _ := os.ReadFile(first); string(b) != "precious" {
		t.Error("existing export overwritten")
	}
	if st, _ := os.Stat(second); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no permission bits
		t.Errorf("mode = %v", st.Mode())
	}
}

func TestSlug(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"Hello, World!":             "hello-world",
		"  --a__b--  ":              "a-b",
		"":                          "session",
		"città è bella":             "citt-bella",
		strings.Repeat("abcd ", 20): "abcd-abcd-abcd-abcd-abcd-abcd-abcd-abcd",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnknownFormat(t *testing.T) {
	t.Parallel()
	if _, err := Build(fixture(t, newFakes()), Options{Format: "pdf"}); err == nil {
		t.Error("unknown format accepted")
	}
}

func TestFilenameIsPortable(t *testing.T) {
	t.Parallel()
	for _, title := range []string{`a<b>c:d"e/f\g|h?i*j`, "CON", "nul.", "trailing dot. ", "aux ", "..", `C:\Users\x\proj`} {
		name := Filename(store.Session{ID: sessID, Title: title, Started: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}, Markdown)
		if strings.ContainsAny(name, `<>:"/\|?*`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
			t.Errorf("title %q gives %q", title, name)
		}
		// a reserved device name only matters as the whole base name
		if base := strings.TrimSuffix(name, ".md"); strings.EqualFold(base, "con") || strings.EqualFold(base, "nul") || strings.EqualFold(base, "aux") {
			t.Errorf("title %q gives reserved name %q", title, name)
		}
	}
}

func TestFilenameDerivesFromMaskedTitle(t *testing.T) {
	t.Parallel()
	key := "AKIA" + strings.ToUpper("q7w8e9r1t2y3u4i5")
	for _, title := range []string{"deploy with " + key, "deploy with " + secrets.Redact(key)} {
		name := Filename(store.Session{ID: sessID, Title: title, Started: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}, Markdown)
		if strings.Contains(strings.ToLower(name), strings.ToLower(key[4:])) || len(secrets.Find(name)) != 0 {
			t.Errorf("file name %q derives from the unmasked title", name)
		}
		if !strings.Contains(name, "deploy-with-akia") {
			t.Errorf("file name %q lost the masked title", name)
		}
	}
}

func sessionOf(t *testing.T, lines ...string) store.Session {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.jsonl")
	os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	return store.Session{ID: sessID, JSONLPath: p, Title: "t", Cwd: "/tmp/x"}
}

func TestExportsCarryNoTerminalEscapes(t *testing.T) {
	t.Parallel()
	s := sessionOf(t,
		`{"type":"user","message":{"role":"user","content":"hello \u001b]52;c;QUJD\u0007 \u001b[2J world"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"1","name":"Bash\u001b[31m","input":{"command":"ls"}}]}}`)
	for _, f := range []Format{Markdown, HTML} {
		out, err := Build(s, Options{Format: f, Tools: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range string(out) {
			if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
				t.Errorf("%s export holds the control character %U", f, r)
				break
			}
		}
	}
}

func TestExportMasksAKeySplitByAControlCharacter(t *testing.T) {
	t.Parallel()
	key := newFakes().aws
	s := sessionOf(t, `{"type":"user","message":{"role":"user","content":"key `+key[:9]+`\u0007`+key[9:]+` end"}}`)
	for _, f := range []Format{Markdown, HTML} {
		out, _ := Build(s, Options{Format: f})
		if strings.Contains(string(out), key) {
			t.Errorf("%s export shows a key split by a control character", f)
		}
	}
}

func TestExportSaysHowManyLinesWereTooLarge(t *testing.T) {
	t.Parallel()
	s := sessionOf(t, `{"type":"user","message":{"role":"user","content":"hi"}}`)
	f, _ := os.OpenFile(s.JSONLPath, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(strings.Repeat("a", store.MaxLine+10) + "\n")
	f.Close()
	for _, fm := range []Format{Markdown, HTML} {
		out, err := Build(s, Options{Format: fm})
		if err != nil || !strings.Contains(string(out), "1 lines were too large to read") {
			t.Errorf("%s: err=%v, note missing", fm, err)
		}
	}
}
