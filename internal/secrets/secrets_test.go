package secrets

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fake builds a random string of n characters from alphabet; the seed makes
// the values reproducible and obviously synthetic.
func fake(seed int64, n int, alphabet string) string {
	r := rand.New(rand.NewSource(seed))
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

const (
	alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	upper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b64   = alnum + "/+"
)

func rules(text string) []string {
	var out []string
	for _, m := range Find(text) {
		out = append(out, m.Rule)
	}
	return out
}

func wantRule(t *testing.T, text, rule string) {
	t.Helper()
	if slices.Contains(rules(text), rule) {
		return
	}
	t.Errorf("no %s finding in %q (got %v)", rule, text, rules(text))
}

func wantNone(t *testing.T, text string) {
	t.Helper()
	if r := rules(text); len(r) != 0 {
		t.Errorf("unexpected findings %v in %q", r, text)
	}
}

func TestAWSAccessKeyID(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(1, 16, upper)
	wantRule(t, "key "+id+" here", "aws-access-key-id")
	wantRule(t, "ASIA"+fake(2, 16, upper), "aws-access-key-id")
	wantNone(t, "AKIAIOSFODNN7EXAMPLE")
	wantNone(t, "ASIA"+fake(3, 9, upper)+"EXAMPLE")
	wantNone(t, "xAKIA"+fake(1, 16, upper))
	wantNone(t, "AKIA"+fake(1, 16, upper)+"ZZ")
}

func TestAWSSecretAccessKey(t *testing.T) {
	t.Parallel()
	v := fake(4, 40, b64)
	wantRule(t, "aws_secret_access_key = "+v, "aws-secret-access-key")
	wantRule(t, "AWS_SECRET_ACCESS_KEY="+v+"\n", "aws-secret-access-key")
	wantRule(t, `"SecretAccessKey": "`+v+`",`, "aws-secret-access-key")
	wantRule(t, `{\"SecretAccessKey\": \"`+v+`\"}`, "aws-secret-access-key")
	wantNone(t, "aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
	wantNone(t, "aws_secret_access_key = "+strings.Repeat("a", 40))
	wantNone(t, "aws_secret_access_key = $AWS_SECRET")
	wantNone(t, "aws_secret_access_key = "+fake(4, 39, b64)+" short")
}

func TestAWSSessionToken(t *testing.T) {
	t.Parallel()
	v := fake(5, 300, b64)
	wantRule(t, "aws_session_token="+v, "aws-session-token")
	wantRule(t, `"SessionToken": "`+v+`"`, "aws-session-token")
	wantNone(t, "aws_session_token="+strings.Repeat("ab", 80))
	wantNone(t, "aws_session_token=$TOKEN")
}

func TestPrivateKey(t *testing.T) {
	t.Parallel()
	body := fake(6, 64, b64)
	key := "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n" + body + "\n-----END RSA PRIVATE KEY-----"
	wantRule(t, "here:\n"+key+"\nafter", "private-key")
	wantRule(t, "-----BEGIN OPENSSH PRIVATE KEY-----\n"+body, "private-key")
	wantRule(t, "-----BEGIN PRIVATE KEY-----\\n"+body+"\\n-----END PRIVATE KEY-----", "private-key")
	// a bare mention of the header is not a key
	wantNone(t, "grep for -----BEGIN RSA PRIVATE KEY----- in the repo")
	wantNone(t, "-----BEGIN RSA PRIVATE KEY-----\n-----END RSA PRIVATE KEY-----")
	ms := Find("x\n" + key + "\ny")
	if len(ms) != 1 || ms[0].Masked != "«private-key»" {
		t.Fatalf("matches = %+v", ms)
	}
	if got := "x\n" + key + "\ny"; got[ms[0].Start:ms[0].End] != key {
		t.Error("private-key span must cover header, body and END line")
	}
}

func TestTokens(t *testing.T) {
	t.Parallel()
	wantRule(t, "ghp_"+fake(7, 36, alnum), "github-token")
	wantRule(t, "github_pat_"+fake(8, 70, alnum+"_"), "github-token")
	wantNone(t, "ghp_"+strings.Repeat("x", 36))
	wantNone(t, "ghp_short")
	wantRule(t, "glpat-"+fake(9, 24, alnum), "gitlab-token")
	wantNone(t, "glpat-"+strings.Repeat("a", 24))
	wantRule(t, "xoxb-"+fake(10, 12, "0123456789")+"-"+fake(11, 12, alnum), "slack-token")
	wantNone(t, "xoxb-your-token-here")
	wantNone(t, "xoxb-"+strings.Repeat("x", 20))
	wantRule(t, "sk-ant-api03-"+fake(12, 40, alnum), "anthropic-key")
	wantNone(t, "sk-ant-"+strings.Repeat("x", 30))
	wantRule(t, "sk-"+fake(13, 48, alnum), "openai-key")
	wantRule(t, "sk-proj-"+fake(14, 48, alnum+"_-"), "openai-key")
	wantNone(t, "disk-"+fake(13, 48, alnum))
	wantNone(t, "sk-learn-is-a-python-library-name")
}

func TestAnthropicNotOpenAI(t *testing.T) {
	t.Parallel()
	ms := Find("sk-ant-api03-" + fake(15, 40, alnum))
	if len(ms) != 1 || ms[0].Rule != "anthropic-key" {
		t.Errorf("matches = %+v", ms)
	}
}

func TestJWT(t *testing.T) {
	t.Parallel()
	jwt := "eyJ" + fake(16, 20, alnum) + ".eyJ" + fake(17, 30, alnum) + "." + fake(18, 43, alnum+"_-")
	wantRule(t, "Authorization: Bearer "+jwt, "jwt")
	wantNone(t, "eyJhbGciOi.notajwt")
}

func TestURLCredentials(t *testing.T) {
	t.Parallel()
	pw := fake(19, 16, alnum)
	wantRule(t, "git clone https://deploy:"+pw+"@example.com/r.git", "url-credentials")
	wantRule(t, "postgres://app:"+pw+"@db:5432/x", "url-credentials")
	for _, p := range []string{"pass", "password", "${DB_PASS}", "<password>", "***", "$PASS", "xxxx", "changeme"} {
		wantNone(t, "https://user:"+p+"@example.com/")
	}
	wantNone(t, "https://example.com:8080/path")
	wantNone(t, "git@github.com:org/repo.git")
}

func TestGenericAssignment(t *testing.T) {
	t.Parallel()
	v := fake(20, 24, alnum)
	wantRule(t, "password = "+v, "generic-assignment")
	wantRule(t, `"api_key": "`+v+`"`, "generic-assignment")
	wantRule(t, "export GITHUB_TOKEN="+v, "generic-assignment")
	wantRule(t, "client-secret: '"+v+"'", "generic-assignment")
	wantNone(t, "password = $DB_PASSWORD_VALUE_X")
	wantNone(t, "password = ${DB_PASSWORD}")
	wantNone(t, "token = xxxxxxxxxxxxxxxx")
	wantNone(t, "token = aaaaaaaaaaaaaaaa")
	wantNone(t, "token = your_token_here_1234")
	wantNone(t, "password = changeme123456")
	wantNone(t, "secret = get_secret_from_vault")
	wantNone(t, "token = 123456789012345")
	wantNone(t, "token = ababababab12")
	wantNone(t, "token = 550e8400-e29b-41d4-a716-446655440000")
	wantNone(t, "token = /usr/local/share/token1234")
	wantNone(t, "max_tokens = 4096")
	wantNone(t, "token: short1")
}

func TestOverlapPriority(t *testing.T) {
	t.Parallel()
	tok := "ghp_" + fake(21, 36, alnum)
	ms := Find("https://x-access-token:" + tok + "@github.com/o/r token=" + tok)
	for _, m := range ms {
		if m.Rule == "generic-assignment" || m.Rule == "url-credentials" {
			t.Errorf("overlap resolved to %s, want github-token", m.Rule)
		}
	}
	if len(ms) == 0 {
		t.Error("no match")
	}
}

func TestMask(t *testing.T) {
	t.Parallel()
	v := "AKIA" + fake(22, 16, upper)
	m := Mask("aws-access-key-id", v)
	if m != v[:4]+"…"+v[len(v)-2:] {
		t.Errorf("mask = %q", m)
	}
	if strings.Contains(m, v[4:len(v)-2]) || strings.Contains(m, v[8:12]) {
		t.Error("mask leaks the middle of the value")
	}
	if got := Mask("generic-assignment", "short-value12"); strings.Contains(got, "short") {
		t.Errorf("short value mask = %q", got)
	}
}

func TestRedact(t *testing.T) {
	t.Parallel()
	v := "AKIA" + fake(23, 16, upper)
	out := Redact("id " + v + " end")
	if strings.Contains(out, v) || strings.Contains(out, v[4:16]) {
		t.Errorf("cleartext in %q", out)
	}
	if !strings.Contains(out, MarkOpen+v[:4]+"…"+v[len(v)-2:]+MarkClose) {
		t.Errorf("redaction = %q", out)
	}
	if Redact("nothing here at all") != "nothing here at all" {
		t.Error("text without secrets must be unchanged")
	}
}

func TestAsciiLowerKeepsOffsets(t *testing.T) {
	t.Parallel()
	s := "İ" + "PASSWORD = " + fake(24, 20, alnum)
	if len(asciiLower(s)) != len(s) {
		t.Error("lowering changed the length")
	}
	wantRule(t, s, "generic-assignment")
}

func writeJSONL(t *testing.T, lines ...any) string {
	t.Helper()
	var b strings.Builder
	for _, l := range lines {
		raw, _ := json.Marshal(l)
		b.Write(raw)
		b.WriteByte('\n')
	}
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestScanJSONLDecodesEscapes(t *testing.T) {
	t.Parallel()
	body := fake(25, 64, b64)
	key := "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n" + body + "\n-----END RSA PRIVATE KEY-----\n"
	id := "AKIA" + fake(26, 16, upper)
	p := writeJSONL(t,
		map[string]any{"type": "user", "uuid": "u-1", "message": map[string]any{"content": "hello"}},
		map[string]any{"type": "assistant", "uuid": "u-2", "message": map[string]any{"content": []any{
			map[string]any{"type": "text", "text": "here is a key:\n" + key},
			map[string]any{"type": "tool_use", "input": map[string]any{"command": "export K=" + id}},
		}}},
	)
	fs, err := ScanJSONL(p)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Finding{}
	for _, f := range fs {
		got[f.Rule] = f
	}
	pk, ok := got["private-key"]
	if !ok || pk.Line != 2 || pk.UUID != "u-2" {
		t.Errorf("private key finding = %+v (all %+v)", pk, fs)
	}
	if k, ok := got["aws-access-key-id"]; !ok || k.Line != 2 {
		t.Errorf("aws key finding = %+v", k)
	}
}

func TestScanJSONLDedupe(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(27, 16, upper)
	other := "AKIA" + fake(28, 16, upper)
	rec := func(u, s string) map[string]any {
		return map[string]any{"type": "user", "uuid": u, "message": map[string]any{"content": s}}
	}
	p := writeJSONL(t, rec("a", "k "+id), rec("b", "again "+id+" and "+other), rec("c", "third "+id))
	fs, _ := ScanJSONL(p)
	if len(fs) != 2 {
		t.Fatalf("findings = %+v", fs)
	}
	if fs[0].Count != 3 || fs[0].Line != 1 || fs[0].UUID != "a" || fs[1].Count != 1 {
		t.Errorf("dedupe = %+v", fs)
	}
}

func TestScanJSONLSkipsIdentifiersAndBlobs(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(29, 16, upper)
	blob := strings.Repeat(fake(30, 64, b64), 200)
	p := writeJSONL(t,
		map[string]any{"type": "user", "uuid": "u-1", "signature": blob + id, "message": map[string]any{"content": []any{
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": blob + "AKIA" + fake(31, 16, upper)}},
		}}})
	fs, _ := ScanJSONL(p)
	if len(fs) != 0 {
		t.Errorf("findings in skipped fields: %+v", fs)
	}
}

func TestScanJSONLRawFallback(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(32, 16, upper)
	p := filepath.Join(t.TempDir(), "bad.jsonl")
	os.WriteFile(p, []byte("not json "+id+"\n"), 0o644)
	fs, _ := ScanJSONL(p)
	if len(fs) != 1 || fs[0].Line != 1 {
		t.Errorf("findings = %+v", fs)
	}
}

func TestScanText(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(33, 16, upper)
	p := filepath.Join(t.TempDir(), "r.txt")
	os.WriteFile(p, []byte("a\nb\nkey="+id+"\n"), 0o644)
	fs, _ := ScanText(p)
	if len(fs) != 1 || fs[0].Line != 3 || fs[0].Offset != 8 {
		t.Errorf("findings = %+v", fs)
	}
	bin := filepath.Join(t.TempDir(), "b.bin")
	os.WriteFile(bin, append([]byte{0, 1, 2}, []byte(id)...), 0o644)
	if fs, _ := ScanText(bin); len(fs) != 0 {
		t.Error("binary file scanned")
	}
}

func TestFindingsHoldNoCleartext(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(34, 16, upper)
	p := writeJSONL(t, map[string]any{"type": "user", "message": map[string]any{"content": id}})
	fs, _ := ScanJSONL(p)
	raw, _ := json.Marshal(fs)
	if strings.Contains(string(raw), id) || strings.Contains(string(raw), id[4:16]) {
		t.Errorf("serialized findings contain the value: %s", raw)
	}
}
