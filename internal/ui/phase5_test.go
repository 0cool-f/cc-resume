package ui

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

const (
	idP = "77777777-0000-4000-8000-000000000007" // session with subagents and chain links
	idL = "88888888-0000-4000-8000-000000000008" // long session with old findings
)

func init() { liveRefreshDelay = 0 }

// p5 is a harness over the fixtures plus the phase 5 sessions.
type p5 struct {
	*harness
	dir    string
	cwd    string // existing working directory of session idP
	v      secretValues
	runs   [][]string
	runErr error
}

func writeJSONL(t *testing.T, path string, recs ...map[string]any) {
	t.Helper()
	var b strings.Builder
	for _, r := range recs {
		raw, _ := json.Marshal(r)
		b.Write(raw)
		b.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rec(typ, ts string, content any, extra map[string]any) map[string]any {
	r := map[string]any{"type": typ, "timestamp": ts, "cwd": "/tmp/demo", "message": map[string]any{"role": typ, "content": content}}
	maps.Copy(r, extra)
	return r
}

func textBlocks(s string) []map[string]any { return []map[string]any{{"type": "text", "text": s}} }

func tsAt(i int) string {
	return time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05.000Z")
}

// writeP5Sessions adds the session idP, linked to fixture sessions B and C, and
// the long session idL.
func writeP5Sessions(t *testing.T, dir, cwd string, v secretValues) {
	t.Helper()
	proj := filepath.Join(dir, "projects", "-tmp-demo")
	var main []map[string]any
	for i := range 12 {
		main = append(main,
			rec("user", tsAt(i), fmt.Sprintf("parent question %d", i), map[string]any{"cwd": cwd}),
			rec("assistant", tsAt(i), textBlocks(fmt.Sprintf("parent answer %d", i)), map[string]any{"cwd": cwd}))
	}
	main = append(main,
		rec("assistant", tsAt(13), []map[string]any{{"type": "tool_use", "id": "toolu_a", "name": "Agent", "input": map[string]any{"description": "Map the repo", "subagent_type": "Explore"}}}, map[string]any{"cwd": cwd}),
		map[string]any{"type": "continued-in", "timestamp": tsAt(14), "sessionId": idP, "continuedInSessionId": idB})
	writeJSONL(t, filepath.Join(proj, idP+".jsonl"), main...)
	sub := filepath.Join(proj, idP, "subagents")
	writeJSONL(t, filepath.Join(sub, "agent-aaa111.jsonl"),
		rec("user", tsAt(20), "Look around the repository", map[string]any{"isSidechain": true}),
		rec("assistant", tsAt(21), textBlocks("The access key is "+v.aws+" in the profile."), map[string]any{"isSidechain": true}),
		rec("assistant", tsAt(22), []map[string]any{{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "export GH=" + v.gh, "description": "Set token"}}}, map[string]any{"isSidechain": true}))
	os.WriteFile(filepath.Join(sub, "agent-aaa111.meta.json"), []byte(`{"agentType":"Explore","description":"Map the repo","toolUseId":"toolu_a"}`), 0o644)
	writeJSONL(t, filepath.Join(sub, "agent-bbb222.jsonl"),
		rec("user", tsAt(23), "Try the fork", map[string]any{"isSidechain": true}),
		rec("assistant", tsAt(24), textBlocks("Fork finished."), map[string]any{"isSidechain": true}))
	os.WriteFile(filepath.Join(sub, "agent-bbb222.meta.json"), []byte(`{"agentType":"fork","description":"Try the fork","isFork":true}`), 0o644)

	// session C forks from P
	cPath := filepath.Join(dir, "projects", "-tmp-demo", idC+".jsonl")
	f, err := os.OpenFile(cPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(f, "{\"type\":\"fork-context-ref\",\"agentId\":\"x\",\"parentSessionId\":%q,\"parentLastUuid\":\"u\",\"contextLength\":3}\n", idP)
	f.Close()

	// long session: findings at exchanges 5 and 95, a thinking-only one at 50
	var long []map[string]any
	for i := range 100 {
		a := fmt.Sprintf("long answer %d", i)
		switch i {
		case 5:
			a += " key " + v.aws
		case 95:
			a += " token " + v.gh
		}
		blocks := textBlocks(a)
		if i == 50 {
			blocks = append([]map[string]any{{"type": "thinking", "thinking": "secret thought " + v.jwt}}, blocks...)
		}
		long = append(long,
			rec("user", tsAt(100+i), fmt.Sprintf("long question %d", i), map[string]any{"cwd": "/tmp/long"}),
			rec("assistant", tsAt(100+i), blocks, map[string]any{"cwd": "/tmp/long"}))
	}
	writeJSONL(t, filepath.Join(dir, "projects", "-tmp-long", idL+".jsonl"), long...)
}

func newP5(t *testing.T, mod func(p *p5, c *Config)) *p5 {
	t.Helper()
	return newP5In(t, t.TempDir(), mod)
}

// newP5In is newP5 with the working directory of session idP given.
func newP5In(t *testing.T, cwd string, mod func(p *p5, c *Config)) *p5 {
	t.Helper()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	p := &p5{dir: dir, cwd: cwd, v: newSecretValues()}
	writeP5Sessions(t, dir, p.cwd, p.v)
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true,
		Now:     func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) },
		Secrets: true, SecretsCache: filepath.Join(t.TempDir(), "secrets.json"),
		ExportDir: filepath.Join(t.TempDir(), "exports"),
		Run: func(name string, args ...string) error {
			p.runs = append(p.runs, append([]string{name}, args...))
			return p.runErr
		},
		Getenv:   func(string) string { return "" },
		LookPath: func(n string) (string, error) { return "/usr/bin/" + n, nil },
	}
	if mod != nil {
		mod(p, &cfg)
	}
	m := New(cfg, sessions)
	p.harness = &harness{t: t, m: m}
	p.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	p.run(p.m.Init())
	return p
}

// goto moves the list cursor to the session id.
func (h *harness) goTo(id string) {
	h.t.Helper()
	h.press("g")
	for i := 0; i < 20 && h.curID() != id; i++ {
		h.press("j")
	}
	if h.curID() != id {
		h.t.Fatalf("cannot reach %s, cursor on %s", id, h.curID())
	}
}

func (h *harness) special(code rune, mod tea.KeyMod) {
	h.send(tea.KeyPressMsg{Code: code, Mod: mod})
}

func (h *harness) title() string {
	return h.model().previewTitle()
}

func TestSubagentsListedInHeader(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	hdr := strings.Join(p.previewHeader(), "\n")
	if !strings.Contains(hdr, "2 agents (A)") {
		t.Errorf("header lacks the agent count:\n%s", hdr)
	}
	for _, gone := range []string{"A to open", "Map the repo", "Try the fork"} {
		if strings.Contains(hdr, gone) {
			t.Errorf("header still lists the agents (%q):\n%s", gone, hdr)
		}
	}
}

func TestAgentPickerOpensTranscriptAndEscRestores(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("tab", "pgdown")
	y := p.model().vp.YOffset()
	if y == 0 {
		t.Fatal("preview did not scroll")
	}
	p.press("A")
	if p.model().mode != modePicker {
		t.Fatal("A did not open the picker")
	}
	scr := p.screen()
	if !strings.Contains(scr, "Subagents") || !strings.Contains(scr, "Explore — Map the repo") || !strings.Contains(scr, "aaa111") {
		t.Errorf("picker:\n%s", scr)
	}
	p.press("enter")
	m := p.model()
	if m.sub == nil || m.sub.agent.ID != "aaa111" {
		t.Fatalf("sub = %+v", m.sub)
	}
	title := p.title()
	if !strings.Contains(title, "›") || !strings.HasSuffix(strings.TrimSpace(title), "Explore") {
		t.Errorf("breadcrumb = %q", title)
	}
	body := p.previewContent()
	if !strings.Contains(body, "Look around the repository") || !strings.Contains(body, "The access key is") {
		t.Errorf("subagent transcript not shown:\n%s", body)
	}
	hdr := strings.Join(p.previewHeader(), "\n")
	for _, want := range []string{"Explore", "Map the repo", "agent aaa111"} {
		if !strings.Contains(hdr, want) {
			t.Errorf("subagent header lacks %q:\n%s", want, hdr)
		}
	}
	if strings.Contains(hdr, "›") || strings.Contains(hdr, "esc back") {
		t.Errorf("the breadcrumb is in the pane title and the hint in the help line:\n%s", hdr)
	}
	if help := p.helpRow(); !strings.Contains(help, "esc back") {
		t.Errorf("help line lacks the way back: %q", help)
	}
	for _, secret := range []string{p.v.aws, p.v.gh} {
		if strings.Contains(body, secret) {
			t.Fatal("cleartext secret in the subagent view")
		}
	}
	p.press("esc")
	m = p.model()
	if m.sub != nil {
		t.Fatal("esc did not leave the subagent view")
	}
	if strings.Contains(p.title(), "›") {
		t.Errorf("title still has the breadcrumb: %q", p.title())
	}
	if m.vp.YOffset() != y {
		t.Errorf("offset %d after returning, want %d", m.vp.YOffset(), y)
	}
	if !strings.Contains(p.previewContent(), "parent question 0") {
		t.Error("parent transcript not shown")
	}
}

func TestAgentViewToolsAndFindings(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("A", "enter")
	body := p.previewContent()
	if hdr := strings.Join(p.previewHeader(), "\n"); !strings.Contains(hdr, "⚠ 2 secrets in this agent") {
		t.Errorf("subagent secrets summary missing:\n%s", hdr)
	}
	if !strings.Contains(body, "Secrets in this agent: 2") {
		t.Errorf("subagent findings block missing:\n%s", body)
	}
	if !strings.Contains(body, "n/N jump: 1 · listed only: 1") {
		t.Errorf("counts must separate jumpable and listed-only findings:\n%s", body)
	}
	p.press("n")
	m := p.model()
	line := strings.Split(p.previewContent(), "\n")[m.sec.mark]
	if !strings.Contains(line, masked(p.v.aws)) {
		t.Errorf("n landed on %q", line)
	}
	p.press("n")
	if !strings.Contains(p.model().message, "no later finding") {
		t.Errorf("message = %q", p.model().message)
	}
	p.press("t")
	body = p.previewContent()
	if !strings.Contains(body, "n/N jump: 2 · listed only: 0") {
		t.Errorf("tool details must make the token jumpable:\n%s", body)
	}
	if !strings.Contains(body, "export GH="+masked(p.v.gh)) || strings.Contains(body, p.v.gh) {
		t.Errorf("tool details not masked:\n%s", body)
	}
	p.press("A", "j", "enter")
	if p.model().sub == nil || p.model().sub.agent.ID != "bbb222" {
		t.Fatal("picker did not switch agent")
	}
	if !strings.Contains(p.previewContent(), "Fork finished.") {
		t.Error("second agent not shown")
	}
	p.press("esc")
	if p.model().sub != nil {
		t.Error("esc must return to the session in one step")
	}
}

func TestAgentPickerWithoutAgents(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idA)
	p.press("A")
	if p.model().mode != modeNormal || !strings.Contains(p.model().message, "no subagents") {
		t.Errorf("mode %v message %q", p.model().mode, p.model().message)
	}
}

func TestAgentViewLeavesWithCursorMove(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("A", "enter")
	p.press("tab", "j")
	if p.model().sub != nil {
		t.Error("moving to another session must close the subagent view")
	}
}

func TestChainLinksHeaderAndPicker(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	scr := p.screen()
	if hdr := strings.Join(p.previewHeader(), "\n"); !strings.Contains(hdr, "2 links (L)") {
		t.Errorf("header lacks the link count:\n%s", hdr)
	}
	if !strings.Contains(scr, "continued in bbbbbbbb") {
		t.Errorf("status bar lacks the continuation:\n%s", scr)
	}
	p.press("L")
	if p.model().mode != modePicker || !strings.Contains(p.screen(), "Linked sessions") || !strings.Contains(p.screen(), "forked into cccccccc") {
		t.Fatalf("L did not open the picker:\n%s", p.screen())
	}
	p.press("enter")
	if p.curID() != idB {
		t.Errorf("cursor on %s, want %s", p.curID(), idB)
	}
	if !strings.Contains(p.model().message, "jumped to bbbbbbbb") {
		t.Errorf("message = %q", p.model().message)
	}
	// reverse link
	p.press("L")
	if !strings.Contains(p.screen(), "continued from 77777777") {
		t.Errorf("reverse link missing:\n%s", p.screen())
	}
	p.press("enter")
	if p.curID() != idP {
		t.Errorf("cursor on %s, want %s", p.curID(), idP)
	}
}

func TestLinkJumpClearsHidingFilters(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("/")
	p.typeText("parent question")
	p.press("enter")
	if len(p.viewIDs()) != 1 {
		t.Fatalf("filter view = %v", p.viewIDs())
	}
	p.press("L", "enter")
	m := p.model()
	if m.query != "" || p.curID() != idB {
		t.Errorf("filter %q cursor %s", m.query, p.curID())
	}
	if !strings.Contains(m.message, "cleared search") {
		t.Errorf("message = %q", m.message)
	}
}

func TestLinkToMissingSession(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	path := filepath.Join(dir, "projects", "-tmp-demo", idA+".jsonl")
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintf(f, "{\"type\":\"continued-in\",\"sessionId\":%q,\"continuedInSessionId\":\"99999999-9999-4999-8999-999999999999\"}\n", idA)
	f.Close()
	h := newHarness(t, dir, 120, 40)
	h.goTo(idA)
	h.press("L")
	if !strings.Contains(h.screen(), "(not in the list)") {
		t.Errorf("picker:\n%s", h.screen())
	}
	h.press("enter")
	if !strings.Contains(h.model().message, "is not in the list") || h.curID() != idA {
		t.Errorf("message %q cursor %s", h.model().message, h.curID())
	}
}

func TestRenameFlow(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	path := filepath.Join(p.dir, "projects", "-tmp-demo", idP+".jsonl")
	before, _ := os.ReadFile(path)
	p.press("R")
	if p.model().mode != modeRename || p.model().input.Value() != "parent question 0" {
		t.Fatalf("mode %v input %q", p.model().mode, p.model().input.Value())
	}
	if !strings.Contains(p.screen(), "rename: parent question 0") {
		t.Errorf("prompt not shown:\n%s", p.screen())
	}
	p.special('u', tea.ModCtrl)
	p.typeText("Brand new title")
	p.press("enter")
	after, _ := os.ReadFile(path)
	want := `{"type":"custom-title","customTitle":"Brand new title","sessionId":"` + idP + `"}` + "\n"
	if string(after) != string(before)+want {
		t.Errorf("appended %q", strings.TrimPrefix(string(after), string(before)))
	}
	if p.model().sessionByID(idP).Title != "Brand new title" {
		t.Errorf("title = %q", p.model().sessionByID(idP).Title)
	}
	if !strings.Contains(p.screen(), "Brand new title") || p.curID() != idP {
		t.Errorf("list does not show the new title (cursor %s)", p.curID())
	}
}

func TestRenameEmptyCancels(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	path := filepath.Join(p.dir, "projects", "-tmp-demo", idP+".jsonl")
	before, _ := os.ReadFile(path)
	p.press("R")
	p.special('u', tea.ModCtrl)
	p.press("enter")
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("empty title modified the file")
	}
	if !strings.Contains(p.model().message, "cancelled") || p.model().mode != modeNormal {
		t.Errorf("message %q mode %v", p.model().message, p.model().mode)
	}
	p.press("R", "esc")
	if after, _ := os.ReadFile(path); string(after) != string(before) || p.model().mode != modeNormal {
		t.Error("esc must cancel")
	}
}

func TestRenameRewritesTitleFile(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	h := newHarness(t, dir, 120, 40)
	h.goTo(idD)
	file := filepath.Join(dir, "projects", "-tmp-demo", idD, "custom-title.json")
	h.press("R")
	h.special('u', tea.ModCtrl)
	h.typeText("Renamed D")
	h.press("enter")
	b, _ := os.ReadFile(file)
	var got map[string]string
	if err := json.Unmarshal(b, &got); err != nil || got["customTitle"] != "Renamed D" {
		t.Errorf("title file = %s (%v)", b, err)
	}
	if h.model().sessionByID(idD).Title != "Renamed D" {
		t.Errorf("title = %q", h.model().sessionByID(idD).Title)
	}
}

func TestRenameRefusedForLiveSession(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	live := fmt.Sprintf(`{"sessionId":%q,"pid":%d}`, idB, os.Getpid())
	os.WriteFile(filepath.Join(dir, "sessions", "1.json"), []byte(live), 0o644)
	path := filepath.Join(dir, "projects", "-tmp-demo", idB+".jsonl")
	before, _ := os.ReadFile(path)
	h := newHarness(t, dir, 120, 40)
	h.goTo(idB)
	h.press("R")
	if h.model().mode != modeNormal || !strings.Contains(h.model().message, "live") {
		t.Errorf("mode %v message %q", h.model().mode, h.model().message)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("live session modified")
	}
}

func TestExportDialogFlow(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("e")
	scr := p.screen()
	for _, want := range []string{"Export this session", "parent question 0", "(•) Markdown", "( ) HTML", "[ ] include tool details", "[ ] include subagent transcripts", "secrets are masked"} {
		if !strings.Contains(scr, want) {
			t.Errorf("dialog lacks %q\n%s", want, scr)
		}
	}
	p.press("space", "j", "space", "j", "space")
	if e := p.model().exp; e.format != "html" || !e.tools || !e.subs {
		t.Fatalf("state = %+v", e)
	}
	p.press("enter")
	if p.model().mode != modeNormal {
		t.Error("dialog still open")
	}
	files, _ := filepath.Glob(filepath.Join(p.cfg().ExportDir, "*"))
	if len(files) != 1 || !strings.HasSuffix(files[0], "-"+idP[:8]+".html") {
		t.Fatalf("files = %v", files)
	}
	if !strings.Contains(p.model().message, "exported to") {
		t.Errorf("message = %q", p.model().message)
	}
	b, _ := os.ReadFile(files[0])
	out := string(b)
	for _, secret := range []string{p.v.aws, p.v.gh} {
		if strings.Contains(out, secret) {
			t.Fatal("cleartext secret in the export")
		}
	}
	if !strings.Contains(out, masked(p.v.aws)) || !strings.Contains(out, "Subagent: Explore") {
		t.Error("export lacks the masked key or the subagent")
	}
	// a second export never overwrites
	p.press("e", "enter")
	files, _ = filepath.Glob(filepath.Join(p.cfg().ExportDir, "*"))
	if len(files) != 2 {
		t.Errorf("files after second export = %v", files)
	}
}

func (p *p5) cfg() Config { return p.model().cfg }

func TestExportSelection(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("space", "space")
	p.press("e")
	if !strings.Contains(p.screen(), "Export 2 selected sessions") {
		t.Errorf("dialog:\n%s", p.screen())
	}
	p.press("enter")
	files, _ := filepath.Glob(filepath.Join(p.cfg().ExportDir, "*.md"))
	if len(files) != 2 {
		t.Errorf("files = %v", files)
	}
	if !strings.Contains(p.model().message, "exported 2 sessions") {
		t.Errorf("message = %q", p.model().message)
	}
}

func TestExportCancel(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.press("e", "esc")
	if _, err := os.Stat(p.cfg().ExportDir); err == nil {
		t.Error("export directory created without exporting")
	}
	if p.model().mode != modeNormal {
		t.Error("dialog still open")
	}
}

func TestExportDefaultsToLaunchDir(t *testing.T) {
	t.Parallel()
	m := Model{cfg: Config{Cwd: "/launch"}}
	if m.exportDir() != "/launch" {
		t.Errorf("dir = %q", m.exportDir())
	}
	m.cfg.ExportDir = "/elsewhere"
	if m.exportDir() != "/elsewhere" {
		t.Errorf("dir = %q", m.exportDir())
	}
}

func tmuxEnv(p *p5, c *Config) {
	c.Getenv = func(k string) string {
		if k == "TMUX" {
			return "/tmp/tmux-1000/default,1,0"
		}
		return ""
	}
}

func TestTmuxResume(t *testing.T) {
	needTmux(t)
	t.Parallel()
	p := newP5(t, func(p *p5, c *Config) {
		tmuxEnv(p, c)
		base := c.Run
		c.Run = func(name string, args ...string) error {
			// the new claude process registers itself under sessions/
			live := fmt.Sprintf(`{"sessionId":%q,"pid":%d}`, idP, os.Getpid())
			os.WriteFile(filepath.Join(p.dir, "sessions", "42.json"), []byte(live), 0o644)
			return base(name, args...)
		}
	})
	p.goTo(idP)
	p.press("o")
	if len(p.runs) != 1 {
		t.Fatalf("runs = %v", p.runs)
	}
	want := []string{"/usr/bin/tmux", "new-window", "-c", p.cwd, "-n", "parent question 0", "/usr/bin/claude", "--resume", idP}
	if strings.Join(p.runs[0], "\x00") != strings.Join(want, "\x00") {
		t.Errorf("command = %q\nwant      %q", p.runs[0], want)
	}
	if p.quit || p.model().Resume != nil {
		t.Error("the interface must stay open")
	}
	if !p.model().sessionByID(idP).Live {
		t.Error("session not marked live after the delay")
	}
	if !strings.Contains(p.model().message, "opened tmux window") {
		t.Errorf("message = %q", p.model().message)
	}
}

func TestTmuxResumeRefusals(t *testing.T) {
	needTmux(t)
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idP)
	p.press("o")
	if len(p.runs) != 0 || !strings.Contains(p.model().message, "$TMUX is not set") {
		t.Errorf("without TMUX: runs %v message %q", p.runs, p.model().message)
	}

	p = newP5(t, tmuxEnv)
	p.goTo(idA) // cwd /tmp/demo does not exist in the sandbox
	if _, err := os.Stat("/tmp/demo"); err != nil {
		p.press("o")
		if len(p.runs) != 0 || p.model().message != "cannot resume: working directory no longer exists" {
			t.Errorf("missing cwd: runs %v message %q", p.runs, p.model().message)
		}
	}

	p = newP5(t, tmuxEnv)
	p.goTo(idP)
	p.model().sessionByID(idP).Live = true
	p.press("o")
	if len(p.runs) != 0 || !strings.Contains(p.model().message, "live") {
		t.Errorf("live: runs %v message %q", p.runs, p.model().message)
	}

	p = newP5(t, tmuxEnv)
	p.goTo(idP)
	maybe := p.model().sessionByID(idP)
	maybe.Live, maybe.LiveFile = true, "sessions/4242.json"
	if scr := p.screen(); !strings.Contains(scr, "◐") || !strings.Contains(scr, "treated as live: sessions/4242.json") {
		t.Errorf("no unverifiable marker or hint:\n%s", scr)
	}
	p.press("o")
	if msg := p.model().message; len(p.runs) != 0 || !strings.Contains(msg, "sessions/4242.json") || !strings.Contains(msg, "cannot be checked") {
		t.Errorf("unverifiable: runs %v message %q", p.runs, msg)
	}

	p = newP5(t, func(p *p5, c *Config) {
		tmuxEnv(p, c)
		c.LookPath = func(n string) (string, error) {
			if n == "claude" {
				return "", fmt.Errorf("not found")
			}
			return "/usr/bin/" + n, nil
		}
	})
	p.goTo(idP)
	p.press("o")
	if len(p.runs) != 0 || !strings.Contains(p.model().message, "claude not found") {
		t.Errorf("no claude: runs %v message %q", p.runs, p.model().message)
	}

	p = newP5(t, tmuxEnv)
	p.runErr = fmt.Errorf("boom")
	p.goTo(idP)
	p.press("o")
	if !strings.Contains(p.model().message, "tmux failed: boom") {
		t.Errorf("runner error: %q", p.model().message)
	}
}

func TestTmuxArgsAndWindowName(t *testing.T) {
	t.Parallel()
	got := tmuxArgs("/w d", "name", "/bin/claude", "id1")
	want := []string{"new-window", "-c", "/w d", "-n", "name", "/bin/claude", "--resume", "id1"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args = %q", got)
	}
	if n := windowName("  a\tb\nc \x1b[31m" + strings.Repeat("x", 60)); len([]rune(n)) > maxWindowName || strings.ContainsAny(n, "\n\t\x1b") {
		t.Errorf("name = %q", n)
	}
	if windowName("   ") != "claude" {
		t.Error("empty title must fall back to claude")
	}
}

func TestFindingsReachOlderExchanges(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.goTo(idL)
	m := p.model()
	if m.hidden != 60 {
		t.Fatalf("hidden = %d, want 60", m.hidden)
	}
	body := p.previewContent()
	if !strings.Contains(body, "n/N jump: 2 · listed only: 1 (thinking, tool results, subagents)") {
		t.Errorf("header counts wrong:\n%s", body)
	}
	if strings.Contains(body, "long answer 5 ") {
		t.Fatal("old exchange already rendered")
	}
	p.press("tab", "N")
	m = p.model()
	if m.hidden != 5 {
		t.Errorf("window not grown to the older finding: hidden = %d", m.hidden)
	}
	line := strings.Split(p.previewContent(), "\n")[m.sec.mark]
	if !strings.Contains(line, masked(p.v.aws)) {
		t.Errorf("N landed on %q", line)
	}
	p.press("N")
	if !strings.Contains(p.model().message, "no earlier finding") {
		t.Errorf("message = %q", p.model().message)
	}
	p.press("n")
	m = p.model()
	line = strings.Split(p.previewContent(), "\n")[m.sec.mark]
	if !strings.Contains(line, masked(p.v.gh)) {
		t.Errorf("n landed on %q", line)
	}
	if strings.Contains(p.previewContent(), p.v.jwt) || strings.Contains(p.previewContent(), "secret thought") {
		t.Error("thinking block rendered")
	}
}

func TestHelpOverlay(t *testing.T) {
	t.Parallel()
	p := newP5(t, nil)
	p.press("?")
	scr := p.screen()
	for _, want := range []string{"Keys · Sessions", "R ", "rename", "e ", "export", "A ", "L ", "o ", "tmux", "n / N", "? / F1", "Filter dialog", "u "} {
		if !strings.Contains(scr, want) {
			t.Errorf("overlay lacks %q\n%s", want, scr)
		}
	}
	p.press("x")
	if p.model().mode != modeHelp {
		t.Error("an unrelated key must not close the overlay")
	}
	p.press("esc")
	if p.model().mode != modeNormal || strings.Contains(p.screen(), "Keys · Sessions") {
		t.Error("esc must close the overlay")
	}
	p.press("2", "?")
	if !strings.Contains(p.screen(), "Keys · Memories") {
		t.Errorf("per-tab help missing:\n%s", p.screen())
	}
	p.press("?", "4", "f1")
	if !strings.Contains(p.screen(), "Keys · Stats") {
		t.Errorf("stats help missing:\n%s", p.screen())
	}
	if strings.Contains(p.screen(), "switch focus") {
		t.Error("Stats help still lists tab")
	}
}

func TestHelpLinesFitAndMentionKeys(t *testing.T) {
	t.Parallel()
	t.Run("narrow screens keep ? help and q quit", func(t *testing.T) {
		dir := copyFixtures(t)
		for _, w := range []int{80, 60} {
			h := newHarness(t, dir, w, 24)
			for _, key := range []string{"1", "2", "3"} {
				h.press(key)
				lines := strings.Split(h.screen(), "\n")
				last := lines[len(lines)-1]
				if !strings.Contains(last, "? help") || !strings.Contains(last, "q quit") || strings.Contains(last, "…") {
					t.Errorf("width %d tab %s: %q", w, key, last)
				}
			}
		}
	})
	for _, secrets := range []bool{false, true} {
		dir := copyFixtures(t)
		sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
		m := New(Config{ClaudeDir: dir, Secrets: secrets, StaticCursor: true, NoAnim: true}, sessions)
		m.selected[sessions[0].Key()] = true
		m.query = "x"
		for tb := range tabCount {
			m.tab = tb
			h := m.tabHelp()
			if w := len([]rune(h)); w > 120 {
				t.Errorf("tab %d secrets=%v: help is %d cells", tb, secrets, w)
			}
			if !strings.Contains(h, "? help") {
				t.Errorf("tab %d help lacks ?", tb)
			}
			if tb == tabStats && strings.Contains(h, "tab focus") {
				t.Errorf("stats help mentions tab: %q", h)
			}
		}
		m.tab = tabSessions
		for _, k := range []string{"⏎ resume", "space select", "d delete", "/ search", "r filter", "esc show all", "u unselect"} {
			if !strings.Contains(m.tabHelp(), k) {
				t.Errorf("sessions help lacks %q: %q", k, m.tabHelp())
			}
		}
		if secrets != strings.Contains(m.tabHelp(), "S secrets") {
			t.Errorf("secrets=%v help=%q", secrets, m.tabHelp())
		}
	}
}

func TestGoldenAgentPicker(t *testing.T) {
	t.Parallel()
	p := newP5In(t, "/work/demo", nil)
	p.goTo(idP)
	p.press("A")
	golden(t, "agent_picker", normalize(p.screen(), p.dir))
}

func TestGoldenAgentView(t *testing.T) {
	t.Parallel()
	p := newP5In(t, "/work/demo", nil)
	p.goTo(idP)
	p.press("A", "enter", "n")
	golden(t, "agent_view", normalize(p.screen(), p.dir))
}

func TestGoldenLinkPicker(t *testing.T) {
	t.Parallel()
	p := newP5In(t, "/work/demo", nil)
	p.goTo(idP)
	p.press("L")
	golden(t, "link_picker", normalize(p.screen(), p.dir))
}

func TestGoldenExportDialog(t *testing.T) {
	t.Parallel()
	p := newP5In(t, "/work/demo", func(p *p5, c *Config) { c.ExportDir = "/home/user/exports" })
	p.goTo(idP)
	p.press("e", "j", "space")
	golden(t, "export_dialog", normalize(p.screen(), p.dir))
}

func TestGoldenRenamePrompt(t *testing.T) {
	t.Parallel()
	p := newP5In(t, "/work/demo", nil)
	p.goTo(idP)
	p.press("R")
	golden(t, "rename_prompt", normalize(p.screen(), p.dir))
}

func TestGoldenHelpOverlay(t *testing.T) {
	t.Parallel()
	p := newP5In(t, "/work/demo", nil)
	p.press("f1")
	golden(t, "help_overlay", normalize(p.screen(), p.dir))
}

// masked is the display form of a secret value.
func masked(v string) string {
	if len(v) >= 32 {
		return v[:4] + "…" + v[len(v)-4:]
	}
	return v[:4] + "…" + v[len(v)-2:]
}
