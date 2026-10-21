package secrets

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// jsEsc is an independent JSON.stringify-style escaper for building lines.
var jsEsc = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`, "\x1b", `\u001b`)

type redactValues struct{ pem, pw, aws, secret string }

func newRedactValues() redactValues {
	body := fake(41, 64, b64)
	return redactValues{
		pem:    "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n" + body + "\n-----END RSA PRIVATE KEY-----",
		pw:     `Xq\9±` + fake(42, 10, alnum) + `&z`,
		aws:    "AKIA" + fake(43, 16, upper),
		secret: fake(44, 40, b64),
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func allRules() map[string]bool {
	on := map[string]bool{}
	for _, r := range Rules {
		on[r.Name] = r.Name != "generic-assignment"
	}
	return on
}

// goLine encodes a record with Go's encoder, which escapes <, > and &.
func goLine(t *testing.T, text string, escapeHTML bool) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(escapeHTML)
	if err := enc.Encode(map[string]any{"type": "user", "uuid": "g", "message": map[string]any{"content": text}}); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestRedactJSONLForms(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	untouched1 := `{"type":"user",   "uuid":"k1","message":{"content":"nothing here"}}` + "\n"
	untouched2 := `{ "type" : "assistant", "message" : {"content": "keyword token but no value"} }` + "\r\n"
	js := `{"type":"user","uuid":"j","message":{"content":"key ` + jsEsc.Replace(v.pem) + ` and https://deploy:` + jsEsc.Replace(v.pw) + `@example.com/r.git \u001b[0m"}}` + "\n"
	multi := goLine(t, "a "+v.aws+" b "+v.aws+" c "+v.aws+" d https://deploy:"+v.pw+"@host/x", true)
	noHTML := goLine(t, "https://deploy:"+v.pw+"@host/x then "+v.aws, false)
	last := `{"type":"user","uuid":"l","message":{"content":"aws_secret_access_key=` + v.secret + `"}}` // no trailing newline
	body := untouched1 + js + untouched2 + multi + noHTML + last
	writeFile(t, path, body, 0o640)
	mt := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	os.Chtimes(path, mt, mt)

	res, err := RedactFile(path, true, true, allRules())
	if err != nil {
		t.Fatal(err)
	}
	got := readFile(t, path)
	lines := strings.SplitAfter(got, "\n")
	if lines[0] != untouched1 || lines[2] != untouched2 {
		t.Errorf("unchanged lines were altered:\n%q\n%q", lines[0], lines[2])
	}
	for _, secret := range []string{v.pem, v.pw, v.aws, v.secret, jsEsc.Replace(v.pem), jsEsc.Replace(v.pw)} {
		if strings.Contains(got, secret) {
			t.Fatal("a secret survived in the raw file")
		}
	}
	for i, l := range lines {
		if l == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(l), &rec); err != nil {
			t.Fatalf("line %d is not valid JSON after redaction", i+1)
		}
	}
	for _, want := range []string{"[REDACTED:private-key]", "[REDACTED:url-credentials]", "[REDACTED:aws-access-key-id]", "[REDACTED:aws-secret-access-key]", `\u001b[0m`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Count(got, "[REDACTED:aws-access-key-id]") != 4 {
		t.Errorf("multiple occurrences were not all replaced")
	}
	if res.ByRule["aws-access-key-id"] != 4 || res.ByRule["private-key"] != 1 || res.ByRule["url-credentials"] != 3 || res.ByRule["aws-secret-access-key"] != 1 || res.Replaced != 9 {
		t.Errorf("counts = %+v", res)
	}
	if fs, _ := ScanJSONL(path); len(fs) != 0 {
		t.Errorf("rescan finds %d values", len(fs))
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o640 || !st.ModTime().Equal(mt) {
		t.Errorf("mode %v mtime %v", st.Mode(), st.ModTime())
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("temp files left in the directory: %d entries", len(ents))
	}
}

func TestRedactJSONLFailureLeavesFileUntouched(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	good := `{"type":"user","uuid":"a","message":{"content":"key ` + v.aws + `"}}` + "\n"
	// The password holds a lone surrogate escape, which decodes to U+FFFD: the
	// value is found but no spelling of it can be located in the raw line.
	hidden := `{"type":"user","uuid":"b","message":{"content":"` + loneSurrogateURL() + `"}}` + "\n"
	body := good + hidden
	writeFile(t, path, body, 0o600)
	res, err := RedactFile(path, true, true, allRules())
	if err == nil {
		t.Fatal("expected a failure")
	}
	if !strings.Contains(err.Error(), "line 2") || strings.Contains(err.Error(), v.aws) {
		t.Errorf("error = %q", err)
	}
	_ = res
	if readFile(t, path) != body {
		t.Error("the file changed although a line failed")
	}
	if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 1 {
		t.Error("temp file left behind")
	}
}

func TestRedactJSONLRawLine(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	body := "not json at all " + v.aws + " tail\n" + `{"type":"user","message":{"content":"ok"}}` + "\n"
	writeFile(t, path, body, 0o644)
	res, err := RedactFile(path, true, true, allRules())
	if err != nil || res.Replaced != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	want := "not json at all [REDACTED:aws-access-key-id] tail\n" + `{"type":"user","message":{"content":"ok"}}` + "\n"
	if readFile(t, path) != want {
		t.Error("raw line not redacted as expected")
	}
}

func TestRedactRuleSelection(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	generic := "password=" + fake(45, 8, alnum) + "9" + fake(46, 8, alnum)
	line := goLine(t, v.aws+" and "+generic, true)
	writeFile(t, path, line, 0o644)

	if fs, _ := ScanJSONL(path); len(fs) != 2 {
		t.Fatalf("fixture must hold an aws key and a generic assignment, got %d findings", len(fs))
	}
	// default set: generic-assignment stays
	res, err := RedactFile(path, true, true, allRules())
	if err != nil || res.Replaced != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	got := readFile(t, path)
	if !strings.Contains(got, generic) || strings.Contains(got, v.aws) {
		t.Error("only the aws key should have been redacted")
	}
	// enabling it redacts the assignment value too
	on := allRules()
	on["generic-assignment"] = true
	res, err = RedactFile(path, true, true, on)
	if err != nil || res.ByRule["generic-assignment"] != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if strings.Contains(readFile(t, path), generic[len("password="):]) {
		t.Error("generic value survived")
	}
	// no rule enabled changes nothing
	before := readFile(t, path)
	res, err = RedactFile(path, true, true, map[string]bool{})
	if err != nil || res.Replaced != 0 || readFile(t, path) != before {
		t.Error("an empty rule set must change nothing")
	}
}

func TestRedactDryRunWritesNothing(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	body := goLine(t, v.aws+" "+v.pem, true)
	writeFile(t, path, body, 0o644)
	res, err := RedactFile(path, true, false, allRules())
	if err != nil || res.Replaced != 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if readFile(t, path) != body {
		t.Error("dry run modified the file")
	}
	// a dry run reports the failure a real run would hit
	hidden := `{"message":{"content":"` + loneSurrogateURL() + `"}}` + "\n"
	writeFile(t, path, hidden, 0o644)
	if _, err := RedactFile(path, true, false, allRules()); err == nil {
		t.Error("dry run must report the failing line")
	}
}

func TestRedactText(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	path := filepath.Join(t.TempDir(), "snap")
	body := "line1\nkey = " + v.aws + "\n" + v.pem + "\nend " + v.aws
	writeFile(t, path, body, 0o600)
	res, err := RedactFile(path, false, true, allRules())
	if err != nil || res.Replaced != 3 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	want := "line1\nkey = [REDACTED:aws-access-key-id]\n[REDACTED:private-key]\nend [REDACTED:aws-access-key-id]"
	if readFile(t, path) != want {
		t.Errorf("text = %q", readFile(t, path))
	}
	if fs, _ := ScanText(path); len(fs) != 0 {
		t.Error("rescan finds values")
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestRedactTextSkipsBinary(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	path := filepath.Join(t.TempDir(), "bin")
	body := "\x00\x01 " + v.aws
	writeFile(t, path, body, 0o644)
	res, err := RedactFile(path, false, true, allRules())
	if err != nil || res.Replaced != 0 || readFile(t, path) != body {
		t.Error("a binary file must be left alone")
	}
}

func TestRedactNoCleartextInResultOrError(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, path, goLine(t, v.aws, true), 0o644)
	res, _ := RedactFile(path, true, false, allRules())
	b, _ := json.Marshal(res)
	if bytes.Contains(b, []byte(v.aws)) {
		t.Error("result holds a value")
	}
}

func TestFindInRuleFilter(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	text := "https://deploy:" + v.pw + "@h/x " + v.aws
	if n := len(findIn(text, map[string]bool{"aws-access-key-id": true})); n != 1 {
		t.Errorf("filtered matches = %d", n)
	}
	if n := len(Find(text)); n != 2 {
		t.Errorf("all matches = %d", n)
	}
}

// loneSurrogateURL is a URL whose password holds a lone surrogate escape.
func loneSurrogateURL() string {
	return `https://deploy:Qw8` + fake(45, 10, alnum) + `\ud800zz@host/x`
}
