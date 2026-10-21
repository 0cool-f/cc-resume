package secrets

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestScanJSONLFindsValuesUnderSignatureKey(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(301, 16, upper)
	for name, line := range map[string]string{
		"nested string": `{"type":"assistant","message":{"content":[{"type":"tool_use","input":{"signature":"` + id + `"}}]}}`,
		"array element": `{"type":"assistant","signature":["` + id + `"]}`,
		"top level":     `{"type":"assistant","signature":"` + id + `"}`,
	} {
		fs, err := ScanJSONL(rawJSONL(t, line))
		if err != nil || len(fs) != 1 || fs[0].Hash != hashOf(id) {
			t.Errorf("%s: findings = %+v, err = %v", name, fs, err)
		}
	}
}

func TestScanFindsURLCredentialsWithEscapedSlashes(t *testing.T) {
	t.Parallel()
	pw := "Zx9qL2mPw4Rt"
	line := `{"type":"user","message":{"content":"dsn https:\/\/bob:` + pw + `@db.example.com\/x"}}`
	fs, err := ScanJSONL(rawJSONL(t, line))
	if err != nil || len(fs) != 1 || fs[0].Rule != "url-credentials" || fs[0].Hash != hashOf(pw) {
		t.Fatalf("findings = %+v, err = %v", fs, err)
	}
	p := rawJSONL(t, line)
	res, err := RedactFile(p, true, true, allRules())
	if err != nil || res.Replaced != 1 {
		t.Fatalf("redact: %+v, %v", res, err)
	}
	out := readFile(t, p)
	if strings.Contains(out, pw) || !json.Valid([]byte(strings.TrimSpace(out))) {
		t.Errorf("redacted line = %q", out)
	}
}

func TestAdversarialKeywordLineScansFast(t *testing.T) {
	// Not parallel: it measures time, which other tests running beside it
	// would distort.
	text := strings.Repeat("session_token=A", (4<<20)/len("session_token=A"))
	start := time.Now()
	Find(text)
	if d := time.Since(start); d > 2*time.Second*slowdown {
		t.Errorf("scanning 4 MB of repeated keywords took %v", d)
	}
}

func BenchmarkAdversarialKeywordLine(b *testing.B) {
	text := strings.Repeat("session_token=A", (4<<20)/len("session_token=A"))
	for i := 0; i < b.N; i++ {
		Find(text)
	}
}

func TestOversizedLineIsSkippedAndCounted(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(302, 16, upper)
	big := `{"type":"user","message":{"content":"` + strings.Repeat("z;", 17<<20) + id + `"}}`
	small := `{"type":"user","message":{"content":"` + id + `"}}`
	p := rawJSONL(t, small, big, small)
	fs, skipped, err := ScanJSONLCounted(p)
	if err != nil || skipped != 1 || len(fs) != 1 || fs[0].Count != 2 {
		t.Errorf("findings = %+v, skipped = %d, err = %v", fs, skipped, err)
	}
	orig := readFile(t, p)
	if _, err := RedactFile(p, true, true, allRules()); err == nil || readFile(t, p) != orig {
		t.Errorf("a file with a line too large to check must be refused untouched, err = %v", err)
	}
}

func TestRedactingManyDistinctSecretsOnOneLineIsLinear(t *testing.T) {
	// Not parallel: it measures time.
	const keys = 1000
	var sb strings.Builder
	sb.WriteString(`{"type":"user","message":{"content":"`)
	ids := make([]string, keys)
	for i := range ids {
		ids[i] = "AKIA" + fake(int64(1000+i), 16, upper)
		sb.WriteString("k" + strings.Repeat("x", i%7) + "=" + ids[i] + " ")
		sb.WriteString(strings.Repeat("lorem ipsum dolor ", 400)) // about 7 KB between keys
	}
	sb.WriteString(`"}}` + "\n")
	p := rawJSONL(t, sb.String())
	start := time.Now()
	res, err := RedactFile(p, true, true, allRules())
	took := time.Since(start)
	if err != nil || res.Replaced != keys {
		t.Fatalf("redact: replaced %d, err %v", res.Replaced, err)
	}
	if took > 3*time.Second*slowdown {
		t.Errorf("redacting %d distinct keys on one %d MiB line took %v", keys, sb.Len()>>20, took)
	}
	out := readFile(t, p)
	for _, id := range ids {
		if strings.Contains(out, id) {
			t.Fatal("a key is still in the file")
		}
	}
}
