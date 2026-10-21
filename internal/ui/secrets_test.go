package ui

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"

	"github.com/charmbracelet/x/ansi"
)

const secretSession = "99999999-0000-4000-8000-000000000009"

// secretValues are synthetic credentials generated at test time.
type secretValues struct{ aws, gh, jwt, pem string }

func fakeStr(seed int64, n int, alphabet string) string {
	r := rand.New(rand.NewSource(seed))
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

func newSecretValues() secretValues {
	const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	body := fakeStr(4, 64, alnum+"/+")
	return secretValues{
		aws: "AKIA" + fakeStr(1, 16, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"),
		gh:  "ghp_" + fakeStr(2, 36, alnum),
		jwt: "eyJ" + fakeStr(3, 20, alnum) + ".eyJ" + fakeStr(5, 30, alnum) + "." + fakeStr(6, 43, alnum),
		pem: "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n" + body + "\n-----END RSA PRIVATE KEY-----",
	}
}

// writeSecretSession adds a session whose main transcript has the AWS key in
// assistant text after 15 filler exchanges and the GitHub token in a Bash
// command, whose subagent holds a JWT and whose tool result holds a key.
func writeSecretSession(t *testing.T, dir string, v secretValues) {
	t.Helper()
	proj := filepath.Join(dir, "projects", "-tmp-demo")
	var b strings.Builder
	n := 0
	add := func(typ string, content any) {
		n++
		ts := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Minute).Format("2006-01-02T15:04:05.000Z")
		raw, _ := json.Marshal(map[string]any{"type": typ, "uuid": fmt.Sprintf("uuid-%d", n), "timestamp": ts, "cwd": "/tmp/demo",
			"message": map[string]any{"role": typ, "content": content}})
		b.Write(raw)
		b.WriteByte('\n')
	}
	text := func(s string) []map[string]any { return []map[string]any{{"type": "text", "text": s}} }
	for i := range 15 {
		add("user", fmt.Sprintf("filler question %d", i))
		add("assistant", text(fmt.Sprintf("filler answer %d", i)))
	}
	add("user", "which credentials are configured?")
	add("assistant", text("The access key is "+v.aws+" in the profile."))
	add("assistant", []map[string]any{{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "export GH=" + v.gh, "description": "Set token"}}})
	for i := range 15 {
		add("user", fmt.Sprintf("later question %d", i))
		add("assistant", text(fmt.Sprintf("later answer %d", i)))
	}
	if err := os.WriteFile(filepath.Join(proj, secretSession+".jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(proj, secretSession, "subagents")
	os.MkdirAll(sub, 0o755)
	raw, _ := json.Marshal(map[string]any{"type": "user", "uuid": "s1", "message": map[string]any{"content": "token " + v.jwt}})
	os.WriteFile(filepath.Join(sub, "agent-1.jsonl"), append(raw, '\n'), 0o644)
	tr := filepath.Join(proj, secretSession, "tool-results")
	os.MkdirAll(tr, 0o755)
	os.WriteFile(filepath.Join(tr, "out.txt"), []byte("output\n"+v.pem+"\n"), 0o644)
}

func newSecretsHarness(t *testing.T) (*harness, secretValues, string) {
	t.Helper()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	v := newSecretValues()
	writeSecretSession(t, dir, v)
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) }
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", Now: now, StaticCursor: true, NoAnim: true,
		Secrets: true, SecretsCache: filepath.Join(t.TempDir(), "secrets.json")}, sessions)
	h := &harness{t: t, m: m}
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	h.run(h.m.Init())
	return h, v, dir
}

// gotoSecretSession moves the cursor to the session with findings.
func (h *harness) gotoSecretSession() {
	h.t.Helper()
	h.press("g")
	for i := 0; i < 10 && h.curID() != secretSession; i++ {
		h.press("j")
	}
	if h.curID() != secretSession {
		h.t.Fatalf("cannot reach the secret session, cursor on %s", h.curID())
	}
}

// previewContent is the whole preview text, ANSI-stripped.
func (h *harness) previewContent() string { return ansi.Strip(h.model().vp.GetContent()) }

func TestSecretsScanCompletes(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	m := h.model()
	if m.sec.running {
		t.Error("scan still running")
	}
	if s := m.sessionByID(secretSession); s == nil || s.Secrets != 4 {
		t.Errorf("session secrets = %+v", s)
	}
	for _, id := range []string{idA, idB, idC, idD} {
		if m.sessionByID(id).Secrets != 0 {
			t.Errorf("fixture session %s has findings", id)
		}
	}
}

func TestSecretsMarkerAndFilter(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	if !strings.Contains(h.screen(), "⚠ 4 ") {
		t.Errorf("no marker in list:\n%s", h.screen())
	}
	h.gotoSecretSession()
	if n := strings.Count(h.screen(), "⚠ 4 "); n != 2 {
		t.Errorf("marker shown %d times, want the list row and the preview header", n)
	}
	h.press("g")
	h.press("S")
	if ids := h.viewIDs(); len(ids) != 1 || ids[0] != secretSession {
		t.Errorf("S view = %v", ids)
	}
	if !strings.Contains(h.screen(), "secrets") {
		t.Error("status line lacks the filter")
	}
	h.press("esc")
	if len(h.viewIDs()) != 5 {
		t.Errorf("esc must clear the filter, view has %d", len(h.viewIDs()))
	}
	h.press("S", "S")
	if len(h.viewIDs()) != 5 {
		t.Error("S twice must restore the list")
	}
}

func TestSecretsFilterCombinesWithOthers(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	h.press("S", "/")
	h.typeText("nomatchhere")
	if len(h.viewIDs()) != 0 {
		t.Errorf("combined filters kept %v", h.viewIDs())
	}
}

func TestSecretsPreviewHeader(t *testing.T) {
	t.Parallel()
	h, v, _ := newSecretsHarness(t)
	h.gotoSecretSession()
	hdr := strings.Join(h.previewHeader(), "\n")
	if !strings.Contains(hdr, "⚠ 4 secrets") || !strings.Contains(hdr, "(n/N)") {
		t.Errorf("header lacks the secrets summary:\n%s", hdr)
	}
	for _, gone := range []string{"Secrets:", "listed only", "main"} {
		if strings.Contains(hdr, gone) {
			t.Errorf("header still carries %q:\n%s", gone, hdr)
		}
	}
	body := h.previewContent()
	for _, want := range []string{
		"Secrets in this session: 4", "aws-access-key-id", "private-key", "github-token", "jwt",
		v.aws[:4] + "…" + v.aws[len(v.aws)-2:], "«private-key»", "main", "subagent agent-1", "tool-result out.txt",
		"n/N jump: 1 · listed only: 3",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("findings block lacks %q\n%s", want, body)
		}
	}
	// The block sits above the first exchange.
	if blk, you := strings.Index(body, "Secrets in this session"), strings.Index(body, "▌ You"); blk < 0 || you < 0 || blk > you {
		t.Errorf("findings block at %d, first exchange at %d", blk, you)
	}
}

func TestSecretsNeverRenderCleartext(t *testing.T) {
	t.Parallel()
	h, v, _ := newSecretsHarness(t)
	h.gotoSecretSession()
	h.press("t")
	all := h.previewContent() + h.screen()
	for _, secret := range []string{v.aws, v.gh, v.jwt, v.pem} {
		for _, frag := range []string{secret, secret[8 : len(secret)-8]} {
			if strings.Contains(all, frag) {
				t.Fatalf("cleartext fragment in preview: %q", frag[:6]+"…")
			}
		}
	}
	if !strings.Contains(h.previewContent(), v.aws[:4]+"…"+v.aws[len(v.aws)-2:]) {
		t.Error("masked AWS key not shown in the transcript")
	}
}

func TestSecretsToolDetailsMasked(t *testing.T) {
	t.Parallel()
	h, v, _ := newSecretsHarness(t)
	h.gotoSecretSession()
	h.press("t")
	content := h.previewContent()
	if !strings.Contains(content, "export GH=") || !strings.Contains(content, v.gh[:4]+"…"+v.gh[len(v.gh)-4:]) {
		t.Errorf("Bash details not masked:\n%s", content)
	}
	if strings.Contains(content, v.gh) {
		t.Error("cleartext token in tool details")
	}
}

func TestSecretsJumpNextPrevious(t *testing.T) {
	t.Parallel()
	h, v, _ := newSecretsHarness(t)
	h.gotoSecretSession()
	h.press("t")
	m := h.model()
	if len(m.sec.marks) != 2 {
		t.Fatalf("marks = %v, want the AWS key and the Bash token", m.sec.marks)
	}
	h.press("tab", "g")
	if m := h.model(); m.vp.YOffset() != 0 {
		t.Fatalf("g left the preview at %d", m.vp.YOffset())
	}
	lineAt := func(h *harness) string {
		m := h.model()
		return strings.Split(h.previewContent(), "\n")[m.vp.YOffset()+jumpOffset]
	}
	h.press("n")
	if !strings.Contains(lineAt(h), v.aws[:4]+"…") {
		t.Errorf("first n lands on %q", lineAt(h))
	}
	first := h.model().vp.YOffset()
	h.press("n")
	if h.model().vp.YOffset() <= first || !strings.Contains(lineAt(h), v.gh[:4]+"…") {
		t.Errorf("second n lands on %q", lineAt(h))
	}
	h.press("n")
	if !strings.Contains(h.model().message, "no later finding") {
		t.Errorf("past the last finding: %q", h.model().message)
	}
	h.press("N")
	if h.model().vp.YOffset() != first {
		t.Errorf("N went to %d, want %d", h.model().vp.YOffset(), first)
	}
	h.press("N")
	if !strings.Contains(h.model().message, "no earlier finding") {
		t.Errorf("before the first finding: %q", h.model().message)
	}
}

func TestSecretsJumpWithoutFindings(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	h.press("j")
	h.press("n")
	if !strings.Contains(h.model().message, "no findings") {
		t.Errorf("message = %q", h.model().message)
	}
}

func TestSecretsRulesCriterion(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	h.press("r")
	for range ruleRows - 1 {
		h.press("j")
	}
	h.press("space")
	scr := h.screen()
	if !strings.Contains(scr, "[x] has secrets") || !strings.Contains(scr, "matches 1 sessions") {
		t.Errorf("dialog:\n%s", scr)
	}
	h.press("enter")
	if ids := h.viewIDs(); len(ids) != 1 || ids[0] != secretSession {
		t.Errorf("view = %v", ids)
	}
}

func TestSecretsStatsLine(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretsHarness(t)
	h.press("4")
	if !strings.Contains(h.screen(), "sessions with secrets: 1 (4 findings)") {
		t.Errorf("stats lacks the line:\n%s", h.screen())
	}
}

func TestSecretsStatusProgress(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true, Secrets: true}, sessions)
	h := &harness{t: t, m: m}
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	if !strings.Contains(h.screen(), "scanning secrets 0/4") {
		t.Errorf("no progress before the scan:\n%s", h.screen())
	}
	h.feed(secretsMsg{ev: store.SecretEvent{ID: idA, Done: 3, Total: 4}})
	if !strings.Contains(h.screen(), "scanning secrets 3/4") {
		t.Errorf("no progress:\n%s", h.screen())
	}
}

func TestSecretsDisabledByDefault(t *testing.T) {
	t.Parallel()
	h := newHarness(t, copyFixtures(t), 140, 40)
	h.press("S", "n")
	if len(h.viewIDs()) != 4 || strings.Contains(h.screen(), "⚠") || strings.Contains(h.screen(), "Secrets") {
		t.Error("secret features visible while the scan is disabled")
	}
}

func TestGoldenSecretsPreview(t *testing.T) {
	t.Parallel()
	h, _, dir := newSecretsHarness(t)
	h.gotoSecretSession()
	h.press("n")
	golden(t, "secrets_preview", normalize(h.screen(), dir))
}

// previewHeader is the pinned header lines of the preview, ANSI-stripped.
func (h *harness) previewHeader() []string {
	var out []string
	for _, l := range h.model().hdr {
		out = append(out, ansi.Strip(l))
	}
	return out
}
