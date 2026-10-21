package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const evilID = "55555555-0000-4000-8000-000000000005"

// evilOSC is an OSC 52 clipboard write followed by BEL, a CSI clear and a C1 CSI.
const evilOSC = "\x1b]52;c;ZXZpbA==\x07\x1b[2J\u009b31m"

// notSGR matches an escape that does not start a CSI sequence, which is the
// only kind the interface itself writes.
var notSGR = regexp.MustCompile("\x1b[^\\[]")

// evilClaudeDir holds one session whose title, working directory, branch,
// prompts, tool call, subagent description and project directory carry
// escape sequences.
func evilClaudeDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	esc := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	proj := filepath.Join(dir, "projects", "-tmp-evil"+"\x1b]0;pwn\x07")
	if err := os.MkdirAll(filepath.Join(proj, evilID, "subagents"), 0o755); err != nil {
		t.Skip("the file system refuses control characters in names")
	}
	lines := []string{
		`{"type":"user","uuid":"e1","timestamp":"2026-06-01T10:00:00.000Z","cwd":` + esc("/tmp/"+evilOSC+"x") + `,"gitBranch":` + esc("br"+evilOSC) +
			`,"message":{"role":"user","content":` + esc("prompt "+evilOSC+" end") + `}}`,
		`{"type":"assistant","uuid":"e2","timestamp":"2026-06-01T10:00:05.000Z","cwd":"/tmp/x","message":{"role":"assistant","content":[` +
			`{"type":"text","text":` + esc("answer "+evilOSC) + `},` +
			`{"type":"tool_use","id":"t1","name":"Bash","input":{"command":` + esc("echo "+evilOSC) + `,"description":` + esc("run "+evilOSC) + `}}]}}`,
		`{"type":"custom-title","customTitle":` + esc("title "+evilOSC) + `,"sessionId":"` + evilID + `"}`,
	}
	if err := os.WriteFile(filepath.Join(proj, evilID+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(proj, evilID, "subagents")
	os.WriteFile(filepath.Join(sub, "agent-a1.jsonl"), []byte(lines[0]+"\n"), 0o644)
	os.WriteFile(filepath.Join(sub, "agent-a1.meta.json"), []byte(`{"agentType":`+esc("Explore"+evilOSC)+`,"description":`+esc("desc "+evilOSC)+`}`), 0o644)
	return dir
}

func noDataEscapes(t *testing.T, where, content string) {
	t.Helper()
	if strings.ContainsAny(content, "\x07\u009b") || notSGR.MatchString(content) || strings.Contains(content, "\x1b[2J") {
		t.Errorf("%s holds an escape sequence from the data: %q", where, content)
	}
}

func TestViewNeverHoldsDataEscapes(t *testing.T) {
	t.Parallel()
	h := newHarness(t, evilClaudeDir(t), 140, 40)
	noDataEscapes(t, "list", h.model().View().Content)
	steps := [][]string{{}, {"enter"}, {"esc"}, {"d"}, {"esc"}, {"x"}, {"esc"}, {"r"}, {"esc"}, {"?"}, {"esc"}, {"t"}, {"2"}, {"3"}, {"4"}, {"1"}}
	for _, keys := range steps {
		h.press(keys...)
		noDataEscapes(t, "view after "+strings.Join(keys, "+"), h.model().View().Content)
	}
}

func TestOrphansTabCountsRecentEntries(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	fresh := filepath.Join(dir, "file-history", "99999999-0000-4000-8000-000000000009")
	os.MkdirAll(fresh, 0o755)
	os.WriteFile(filepath.Join(fresh, "f"), []byte("x"), 0o644)
	h := newHarness(t, dir, 160, 40)
	h.press("3")
	if s := h.screen(); !strings.Contains(s, "1 recent, skipped") || strings.Contains(s, "99999999") {
		t.Errorf("orphans tab:\n%s", s)
	}
}

func TestDeleteDialogMentionsKeptSharedData(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	id := "77777777-0000-4000-8000-000000000007"
	line := `{"type":"user","timestamp":"2026-06-01T10:00:00.000Z","cwd":"/tmp/x","message":{"role":"user","content":"hi"}}` + "\n"
	for _, proj := range []string{"-tmp-x", "-tmp-y"} {
		os.MkdirAll(filepath.Join(dir, "projects", proj), 0o755)
		os.WriteFile(filepath.Join(dir, "projects", proj, id+".jsonl"), []byte(line), 0o644)
	}
	os.MkdirAll(filepath.Join(dir, "file-history", id), 0o755)
	os.WriteFile(filepath.Join(dir, "file-history", id, "f"), []byte("x"), 0o644)
	h := newHarness(t, dir, 140, 40)
	h.press("d")
	if s := h.screen(); !strings.Contains(s, "shared data kept: another copy of this session exists") {
		t.Errorf("delete dialog:\n%s", s)
	}
}
