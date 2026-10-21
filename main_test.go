package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cc-resume/internal/store"
)

const cliSession = "44444444-0000-4000-8000-000000000004"

// cliDir builds a claude dir with one session holding a generated AWS key in
// its transcript and in a file-history snapshot.
func cliDir(t *testing.T) (dir, key string) {
	t.Helper()
	r := rand.New(rand.NewSource(5))
	b := make([]byte, 16)
	for i := range b {
		b[i] = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"[r.Intn(36)]
	}
	key = "AKIA" + string(b)
	dir = t.TempDir()
	proj := filepath.Join(dir, "projects", "-tmp-x")
	os.MkdirAll(proj, 0o755)
	rec := fmt.Sprintf(`{"type":"user","uuid":"u1","cwd":"/tmp/x","message":{"content":"key %s"}}`+"\n", key)
	if err := os.WriteFile(filepath.Join(proj, cliSession+".jsonl"), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	hist := filepath.Join(dir, "file-history", cliSession)
	os.MkdirAll(hist, 0o755)
	os.WriteFile(filepath.Join(hist, "f@v1"), []byte("K="+key+"\n"), 0o644)
	return dir, key
}

func scanDir(t *testing.T, dir string) []store.Session {
	t.Helper()
	s, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mainHolds(t *testing.T, dir, key string) bool {
	b, _ := os.ReadFile(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl"))
	return strings.Contains(string(b), key)
}

func TestRedactCLIRequiresConfirmation(t *testing.T) {
	dir, key := cliDir(t)
	s := scanDir(t, dir)
	if err := redactCLI(t.Context(), dir, s, []string{cliSession}, "", false, false, "", ""); err == nil || !strings.Contains(err.Error(), "--dry-run or --yes") {
		t.Errorf("err = %v", err)
	}
	if err := redactCLI(t.Context(), dir, s, nil, "", true, false, "", ""); err == nil {
		t.Error("no ids must be refused")
	}
	if err := redactCLI(t.Context(), dir, s, []string{"zzzzzzzz"}, "", true, false, "", ""); err == nil {
		t.Error("an unknown id must be refused")
	}
	if !mainHolds(t, dir, key) {
		t.Error("a refused run changed a file")
	}
}

func TestRedactCLIDryRunChangesNothing(t *testing.T) {
	dir, key := cliDir(t)
	if err := redactCLI(t.Context(), dir, scanDir(t, dir), []string{cliSession[:8]}, "", true, false, "", ""); err != nil {
		t.Fatal(err)
	}
	if !mainHolds(t, dir, key) {
		t.Error("dry run changed the transcript")
	}
}

func TestRedactCLIYesRewrites(t *testing.T) {
	dir, key := cliDir(t)
	if err := redactCLI(t.Context(), dir, scanDir(t, dir), []string{cliSession}, "", false, true, "", ""); err != nil {
		t.Fatal(err)
	}
	if mainHolds(t, dir, key) {
		t.Error("the transcript still holds the key")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "file-history", cliSession, "f@v1"))
	if strings.Contains(string(b), key) || !strings.Contains(string(b), "[REDACTED:aws-access-key-id]") {
		t.Errorf("snapshot = %q", b)
	}
}

func TestRedactCLIRefusesLive(t *testing.T) {
	dir, key := cliDir(t)
	s := scanDir(t, dir)
	s[0].Live = true
	if err := redactCLI(t.Context(), dir, s, []string{cliSession}, "", false, true, "", ""); err == nil || !strings.Contains(err.Error(), "live") {
		t.Errorf("err = %v", err)
	}
	if !mainHolds(t, dir, key) {
		t.Error("a live session was rewritten")
	}
}

const evilSession = "55555555-0000-4000-8000-000000000005"

// evilOSC is an OSC 52 clipboard write followed by BEL, a CSI clear and a C1 CSI.
const evilOSC = "\x1b]52;c;ZXZpbA==\x07\x1b[2J\u009b31m"

// evilDir builds a claude dir with a session whose custom title, working
// directory, git branch, first prompt and project directory name all carry
// terminal escape sequences, and which holds a generated key.
func evilDir(t *testing.T) (dir, key string) {
	t.Helper()
	dir, key = cliDir(t)
	esc := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	proj := filepath.Join(dir, "projects", "-tmp-evil"+"\x1b]0;pwn\x07")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Skip("the file system refuses control characters in names")
	}
	lines := `{"type":"user","uuid":"e1","timestamp":"2026-06-01T10:00:00.000Z","cwd":` + esc("/tmp/"+evilOSC+"x") + `,"gitBranch":` + esc("br"+evilOSC) +
		`,"message":{"role":"user","content":` + esc("prompt "+evilOSC+" key "+key) + `}}` + "\n" +
		`{"type":"custom-title","customTitle":` + esc("title "+evilOSC) + `,"sessionId":"` + evilSession + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(proj, evilSession+".jsonl"), []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, key
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	old := stdout
	stdout = &buf
	defer func() { stdout = old }()
	fn()
	return buf.String()
}

func wantNoControl(t *testing.T, what, out string) {
	t.Helper()
	if strings.ContainsAny(out, "\x1b\x07\u009b") {
		t.Errorf("%s holds a terminal control character: %q", what, out)
	}
}

func TestCLIOutputHasNoTerminalControls(t *testing.T) {
	dir, _ := evilDir(t)
	sessions := scanDir(t, dir)
	wantNoControl(t, "--list", captureStdout(t, func() { printList(sessions) }))
	wantNoControl(t, "--delete", captureStdout(t, func() {
		if err := deleteCLI(t.Context(), dir, sessions, []string{evilSession}, "", true, false); err != nil {
			t.Fatal(err)
		}
	}))
	wantNoControl(t, "--redact", captureStdout(t, func() {
		if err := redactCLI(t.Context(), dir, sessions, []string{evilSession}, "", true, false, "", ""); err != nil {
			t.Fatal(err)
		}
	}))
}

const cliSession2 = "55555555-0000-4000-8000-000000000005"

// linkedCLIDir is cliDir plus a second session whose file-history snapshot is
// a hard link of the first session's.
func linkedCLIDir(t *testing.T) (dir, key string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs hard links")
	}
	dir, key = cliDir(t)
	rec := `{"type":"user","uuid":"u2","cwd":"/tmp/x","message":{"content":"second"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "projects", "-tmp-x", cliSession2+".jsonl"), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	hist2 := filepath.Join(dir, "file-history", cliSession2)
	os.MkdirAll(hist2, 0o755)
	if err := os.Link(filepath.Join(dir, "file-history", cliSession, "f@v1"), filepath.Join(hist2, "f@v1")); err != nil {
		t.Skipf("hard links are not supported here: %v", err)
	}
	return dir, key
}

func TestRedactCLIBothSessionsRedactSharedFile(t *testing.T) {
	dir, key := linkedCLIDir(t)
	out := captureStdout(t, func() {
		if err := redactCLI(t.Context(), dir, scanDir(t, dir), []string{cliSession, cliSession2}, "", false, true, "", ""); err != nil {
			t.Fatal(err)
		}
	})
	for _, s := range []string{cliSession, cliSession2} {
		b, _ := os.ReadFile(filepath.Join(dir, "file-history", s, "f@v1"))
		if strings.Contains(string(b), key) || !strings.Contains(string(b), "[REDACTED:aws-access-key-id]") {
			t.Errorf("snapshot of %s = %q", s[:8], b)
		}
	}
	if strings.Contains(out, "skipped") || strings.Contains(out, "not selected") {
		t.Errorf("output = %q", out)
	}
}

func TestRedactCLIOneSessionHintsAtTheOther(t *testing.T) {
	dir, key := linkedCLIDir(t)
	out := captureStdout(t, func() {
		if err := redactCLI(t.Context(), dir, scanDir(t, dir), []string{cliSession}, "", false, true, "", ""); err != nil {
			t.Fatal(err)
		}
	})
	b, _ := os.ReadFile(filepath.Join(dir, "file-history", cliSession2, "f@v1"))
	if !strings.Contains(string(b), key) {
		t.Error("the shared file was rewritten")
	}
	for _, want := range []string{"skipped: 1 hard-linked (1 link outside the selection)",
		"1 file is shared with sessions not selected; select them too to redact these files (" + cliSession2[:8] + ")"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q: %q", want, out)
		}
	}
	if strings.Contains(out, dir) {
		t.Error("output names a path")
	}
}
