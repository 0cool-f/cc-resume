package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// newRedactHarness is newSecretsHarness plus a generic assignment in a
// tool-result file and a snapshot in file-history, both holding secrets
// generated for the test.
func newRedactHarness(t *testing.T, mod func(*Config)) (*harness, secretValues, string, string) {
	return newRedactHarnessWith(t, nil, mod)
}

// newRedactHarnessWith also runs prep on the claude dir before the scan.
func newRedactHarnessWith(t *testing.T, prep func(dir string), mod func(*Config)) (*harness, secretValues, string, string) {
	t.Helper()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	v := newSecretValues()
	writeSecretSession(t, dir, v)
	generic := "password=" + fakeStr(61, 20, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	tr := filepath.Join(dir, "projects", "-tmp-demo", secretSession, "tool-results")
	os.WriteFile(filepath.Join(tr, "gen.txt"), []byte("config\n"+generic+"\n"), 0o644)
	hist := filepath.Join(dir, "file-history", secretSession)
	os.MkdirAll(hist, 0o755)
	os.WriteFile(filepath.Join(hist, "deadbeef@v1"), []byte("AWS_KEY="+v.aws+"\n"), 0o644)
	if prep != nil {
		prep(dir)
	}
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true,
		Now:     func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) },
		Secrets: true, SecretsCache: filepath.Join(t.TempDir(), "secrets.json")}
	if mod != nil {
		mod(&cfg)
	}
	h := &harness{t: t, m: New(cfg, sessions)}
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	h.run(h.m.Init())
	h.gotoSecretSession()
	return h, v, generic, dir
}

func fileHas(t *testing.T, path, sub string) bool {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(b), sub)
}

func TestRedactDialogThisSession(t *testing.T) {
	t.Parallel()
	h, v, generic, _ := newRedactHarness(t, nil)
	h.press("x")
	m := h.model()
	if m.mode != modeRedact {
		t.Fatalf("mode = %v, message %q", m.mode, m.message)
	}
	s := h.screen()
	for _, want := range []string{"Redact secrets in this session", redactWarning, "[x] aws-access-key-id", "[x] private-key", "[x] github-token", "[x] jwt",
		"[ ] generic-assignment", "file-history/deadbeef@v1", "tool-result out.txt", "subagent agent-1"} {
		if !strings.Contains(s, want) {
			t.Errorf("dialog lacks %q", want)
		}
	}
	// the generic file only counts once its rule is on
	if strings.Contains(s, "tool-result gen.txt") {
		t.Error("a file holding only disabled-rule values must not be listed")
	}
	for _, secret := range []string{v.aws, v.gh, v.jwt, v.pem, generic, generic[len("password="):]} {
		if strings.Contains(s, secret) {
			t.Fatal("the dialog shows a cleartext value")
		}
	}
	if got := h.helpRow(); !strings.Contains(got, "y redact") || !strings.Contains(got, "n/esc cancel") {
		t.Errorf("help line = %q", got)
	}
}

func TestRedactDialogToggleAndCounts(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newRedactHarness(t, nil)
	h.press("x")
	rules := h.model().redact.rules
	gi := -1
	for i, r := range rules {
		if r == "generic-assignment" {
			gi = i
		}
	}
	if gi < 0 {
		t.Fatalf("rules = %v", rules)
	}
	for i := 0; i < gi; i++ {
		h.press("down")
	}
	h.press("space")
	s := h.screen()
	if !strings.Contains(s, "[x] generic-assignment") || !strings.Contains(s, "tool-result gen.txt") {
		t.Errorf("toggling the rule on did not show its file:\n%s", s)
	}
	if !strings.Contains(s, "1 finding · 1 session") {
		t.Error("per-rule counts missing")
	}
	h.press("space", "up")
	if strings.Contains(h.screen(), "[x] generic-assignment") || h.model().redact.cur != gi-1 {
		t.Error("space did not toggle back or up did not move")
	}
	h.press("k", "k", "k", "k", "k", "k", "k", "k")
	if h.model().redact.cur != 0 {
		t.Error("the cursor must stop at the first rule")
	}
}

func TestRedactDialogTitleVariants(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newRedactHarness(t, nil)
	h.press("space") // select the secret session
	h.press("space") // the next row is a session without findings
	if len(h.model().selected) != 2 {
		t.Fatalf("selected = %v", h.model().selected)
	}
	h.press("x")
	if !strings.Contains(h.screen(), "Redact secrets in 2 selected sessions") {
		t.Errorf("title = %q", h.row(3))
	}
	if !strings.Contains(h.screen(), "1 session without secrets left alone") {
		t.Error("clean sessions are not mentioned")
	}
	h.press("esc", "S") // the secrets scope hides the clean session
	h.press("x")
	if !strings.Contains(h.screen(), "Redact secrets in 2 selected sessions (1 not shown in the list)") {
		t.Errorf("hidden variant: %s", h.screen())
	}
}

func TestRedactDialogKeys(t *testing.T) {
	t.Parallel()
	h, v, _, dir := newRedactHarness(t, nil)
	h.press("x")
	for _, k := range []string{"q", "d", "enter", "tab", "a", "x", "1", "?"} {
		h.press(k)
		if h.model().mode != modeRedact {
			t.Fatalf("%q left the dialog", k)
		}
	}
	for _, k := range []string{"n", "esc"} {
		h.press("x", k)
		if h.model().mode != modeNormal || h.model().message != "redaction cancelled" {
			t.Errorf("%q: mode=%v message=%q", k, h.model().mode, h.model().message)
		}
	}
	if !fileHas(t, filepath.Join(dir, "projects", "-tmp-demo", secretSession+".jsonl"), v.aws) {
		t.Error("cancelling changed a file")
	}
}

func TestRedactApply(t *testing.T) {
	t.Parallel()
	h, v, generic, dir := newRedactHarness(t, func(c *Config) { c.CacheFile = filepath.Join(os.TempDir(), "cc-resume-test-nonexistent-index.json") })
	before := h.model().current().Secrets
	if before != 5 {
		t.Fatalf("fixture findings = %d", before)
	}
	h.press("x", "y")
	m := h.model()
	want := "redacted 5 values in 4 files (1 session; 5 files checked)"
	if m.message != want || !h.styledMessage(noticeOK) {
		t.Errorf("message = %q", m.message)
	}
	if m.mode != modeNormal {
		t.Error("dialog did not close")
	}
	cur := h.model().current()
	if cur.Secrets != 1 {
		t.Errorf("⚠ count = %d, want 1 (the generic assignment stays)", cur.Secrets)
	}
	if rep := h.model().sec.reports[h.model().sessionByID(secretSession).Key()]; len(rep.Findings) != 1 || rep.Findings[0].Rule != "generic-assignment" {
		t.Errorf("report = %+v", rep.Findings)
	}
	proj := filepath.Join(dir, "projects", "-tmp-demo")
	for _, p := range []string{filepath.Join(proj, secretSession+".jsonl"), filepath.Join(proj, secretSession, "subagents", "agent-1.jsonl"),
		filepath.Join(proj, secretSession, "tool-results", "out.txt"), filepath.Join(dir, "file-history", secretSession, "deadbeef@v1")} {
		for _, secret := range []string{v.aws, v.gh, v.jwt, v.pem} {
			if fileHas(t, p, secret) {
				t.Errorf("%s still holds a value", p)
			}
		}
	}
	if !fileHas(t, filepath.Join(proj, secretSession, "tool-results", "gen.txt"), generic) {
		t.Error("the default-off rule was applied")
	}
	if !fileHas(t, filepath.Join(proj, secretSession+".jsonl"), "[REDACTED:aws-access-key-id]") {
		t.Error("token missing")
	}
	if strings.Contains(h.screen(), v.aws) {
		t.Error("screen shows a value")
	}
	// the preview reloads without the value
	h.run(h.m.(Model).requestPreviewCmd())
	if strings.Contains(h.previewContent(), v.aws) {
		t.Error("preview still shows the value")
	}
}

func (m Model) requestPreviewCmd() tea.Cmd {
	_, cmd := m.preview(false)
	return cmd
}

func TestRedactAllRulesOn(t *testing.T) {
	t.Parallel()
	h, _, generic, dir := newRedactHarness(t, nil)
	h.press("x")
	rules := h.model().redact.rules
	for i, r := range rules {
		if r == "generic-assignment" {
			for range i {
				h.press("down")
			}
			h.press("space")
		}
	}
	h.press("y")
	if h.model().current().Secrets != 0 {
		t.Errorf("⚠ = %d", h.model().current().Secrets)
	}
	if fileHas(t, filepath.Join(dir, "projects", "-tmp-demo", secretSession, "tool-results", "gen.txt"), generic[len("password="):]) {
		t.Error("generic value survived with its rule on")
	}
}

func TestRedactNoRuleEnabled(t *testing.T) {
	t.Parallel()
	h, _, _, dir := newRedactHarness(t, nil)
	h.press("x")
	for i := range h.model().redact.rules {
		if i > 0 {
			h.press("down")
		}
		if h.model().redact.on[h.model().redact.rules[i]] {
			h.press("space")
		}
	}
	h.press("y")
	m := h.model()
	if m.mode != modeRedact || !strings.Contains(m.message, "no rule enabled") {
		t.Errorf("mode=%v message=%q", m.mode, m.message)
	}
	_ = dir
}

func TestRedactDryRun(t *testing.T) {
	t.Parallel()
	h, v, _, dir := newRedactHarness(t, nil)
	h.setDryRun()
	h.press("x")
	if !strings.Contains(h.screen(), "dry run: nothing will actually be changed") {
		t.Error("dialog lacks the dry-run notice")
	}
	snap := treeSnapshot(t, dir)
	h.press("y")
	if m := h.model(); !strings.HasPrefix(m.message, "dry run: would have redacted 5 values in 4 files (1 session; 5 files checked)") || m.current().Secrets != 5 {
		t.Errorf("message = %q secrets = %d", m.message, m.current().Secrets)
	}
	if treeSnapshot(t, dir) != snap {
		t.Error("a dry run changed files")
	}
	_ = v
}

func treeSnapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			c, _ := os.ReadFile(p)
			st, _ := os.Stat(p)
			fmt.Fprintf(&b, "%s|%s|%d\n", p, c, st.ModTime().UnixNano())
		}
		return nil
	})
	return b.String()
}

func TestRedactRefusesLiveSessions(t *testing.T) {
	t.Parallel()
	h, _, _, dir := newRedactHarness(t, nil)
	m := h.model()
	m.current().Live = true
	h.m = *m
	snap := treeSnapshot(t, dir)
	h.press("x")
	if h.model().mode != modeNormal || !strings.Contains(h.model().message, "cannot be rewritten") {
		t.Errorf("mode=%v message=%q", h.model().mode, h.model().message)
	}
	// in a selection the live session is listed as skipped and the rest goes on
	h.press("space")
	h.press("g", "j", "space")
	h.press("x")
	if h.model().mode == modeRedact && !strings.Contains(h.screen(), "skipped (live)") {
		t.Error("live session not listed as skipped")
	}
	if treeSnapshot(t, dir) != snap {
		t.Error("a live session was touched")
	}
}

func TestRedactNeedsScan(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newRedactHarness(t, func(c *Config) { c.Secrets = false })
	h.press("x")
	if h.model().mode != modeNormal || !strings.Contains(h.model().message, "needs the secret scan") {
		t.Errorf("message = %q", h.model().message)
	}
}

func TestRedactNothingToDo(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newRedactHarness(t, nil)
	h.press("g", "j") // another session, without findings
	if h.curID() == secretSession {
		h.press("j")
	}
	h.press("x")
	if h.model().mode != modeNormal || h.model().message != "no secrets found in the selected sessions" {
		t.Errorf("mode=%v message=%q", h.model().mode, h.model().message)
	}
}

func TestRedactUnavailableOnOtherTabs(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newRedactHarness(t, nil)
	for _, tab := range []string{"2", "3"} {
		h.press(tab, "x")
		if !strings.HasPrefix(h.model().message, "not available on ") || h.model().mode != modeNormal {
			t.Errorf("tab %s: message=%q", tab, h.model().message)
		}
	}
}

func TestRedactFailureMessageCountsBoth(t *testing.T) {
	t.Parallel()
	// a password with a lone surrogate escape cannot be located in the raw line
	key := "Qw8" + fakeStr(77, 16, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	line := `{"type":"user","uuid":"z","message":{"content":"https://deploy:` + key + `\ud800zz@host/x"}}` + "\n"
	var sub string
	h, _, _, _ := newRedactHarnessWith(t, func(dir string) {
		sub = filepath.Join(dir, "projects", "-tmp-demo", secretSession, "subagents", "agent-1.jsonl")
		os.WriteFile(sub, []byte(line), 0o644)
	}, nil)
	h.press("x", "y")
	m := h.model()
	if !strings.Contains(m.message, "redacted 4 values in 3 files (1 session; 5 files checked); 1 file failed in 1 session") || m.notice != noticeErr {
		t.Errorf("message = %q", m.message)
	}
	if strings.Contains(m.message, key) {
		t.Error("message holds a value")
	}
	if b, _ := os.ReadFile(sub); string(b) != line {
		t.Error("the failed file changed")
	}
}

func TestGoldenRedactDialog(t *testing.T) {
	t.Parallel()
	h, _, _, dir := newRedactHarness(t, nil)
	h.press("x")
	golden(t, "redact_dialog", normalize(h.screen(), dir))
}

func TestRedactSecretsCacheHoldsNoCleartext(t *testing.T) {
	t.Parallel()
	cache := filepath.Join(t.TempDir(), "secrets.json")
	h, v, generic, _ := newRedactHarness(t, func(c *Config) { c.SecretsCache = cache })
	h.press("x", "y")
	raw, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{v.aws, v.gh, v.jwt, generic[len("password="):]} {
		if strings.Contains(string(raw), secret) {
			t.Error("cache holds cleartext")
		}
	}
}

const sharedSession = "aaaaaaaa-0000-4000-8000-0000000000aa"

// newSharedHarness adds a second session whose file-history snapshot is a hard
// link of the secret session's; it returns the two link paths.
func newSharedHarness(t *testing.T) (h *harness, v secretValues, a, b string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs hard links")
	}
	skip := false
	h, v, _, dir := newRedactHarnessWith(t, func(dir string) {
		os.WriteFile(filepath.Join(dir, "projects", "-tmp-demo", sharedSession+".jsonl"),
			[]byte(`{"type":"user","uuid":"u1","timestamp":"2026-06-02T10:00:00.000Z","cwd":"/tmp/demo","message":{"role":"user","content":"shared snapshot"}}`+"\n"), 0o644)
		a = filepath.Join(dir, "file-history", secretSession, "deadbeef@v1")
		b = filepath.Join(dir, "file-history", sharedSession, "deadbeef@v1")
		os.MkdirAll(filepath.Dir(b), 0o755)
		if err := os.Link(a, b); err != nil {
			skip = true
		}
	}, nil)
	if skip {
		t.Skip("hard links are not supported here")
	}
	_ = dir
	return h, v, a, b
}

func TestRedactSelectionOfBothSessionsRedactsSharedFile(t *testing.T) {
	t.Parallel()
	h, v, a, b := newSharedHarness(t)
	m := h.model()
	m.selected = map[string]bool{m.sessionByID(secretSession).Key(): true, m.sessionByID(sharedSession).Key(): true}
	h.m = *m
	h.press("x")
	if h.model().mode != modeRedact || strings.Contains(h.screen(), "not selected") {
		t.Fatalf("dialog: %s", h.screen())
	}
	h.press("y")
	msg := h.model().message
	if strings.Contains(msg, "skipped") || !strings.Contains(msg, "redacted 5 values in 4 files") {
		t.Errorf("message = %q", msg)
	}
	for _, p := range []string{a, b} {
		if fileHas(t, p, v.aws) || !fileHas(t, p, "[REDACTED:aws-access-key-id]") {
			t.Errorf("%s was not redacted", filepath.Base(filepath.Dir(p)))
		}
	}
}

func TestRedactSelectionOfOneSessionHintsAtTheOther(t *testing.T) {
	t.Parallel()
	h, v, a, b := newSharedHarness(t)
	h.press("x")
	if h.model().mode != modeRedact || !strings.Contains(h.screen(), "1 file is shared with sessions not selected; select them too to redact these files (aaaaaaaa)") {
		t.Fatalf("dialog: %s", h.screen())
	}
	h.press("y")
	msg := h.model().message
	if !strings.Contains(msg, "skipped: 1 hard-linked (1 link outside the selection)") || !strings.Contains(msg, "aaaaaaaa") {
		t.Errorf("message = %q", msg)
	}
	for _, p := range []string{a, b} {
		if !fileHas(t, p, v.aws) {
			t.Errorf("%s was rewritten although a link is outside the selection", filepath.Base(filepath.Dir(p)))
		}
	}
}
