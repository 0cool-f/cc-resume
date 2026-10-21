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

// growth is how much longer run takes on the big input than on the small
// one, each the best of three runs. Linear work on an 8x input gives about 8,
// quadratic about 64, whatever the speed of the machine; prepare builds the
// input outside the timing.
func growth(t *testing.T, small, big int, prepare func(n int) func()) float64 {
	t.Helper()
	best := func(n int) time.Duration {
		d := time.Duration(1<<63 - 1)
		for range 3 {
			run := prepare(n)
			start := time.Now()
			run()
			d = min(d, time.Since(start))
		}
		return max(d, time.Microsecond)
	}
	return float64(best(big)) / float64(best(small))
}

// maxLinearGrowth is the growth accepted for an 8x input: well above the 8 of
// linear work, cache effects and noise, well below the 64 of quadratic work.

// skipUnderRace skips a timing test: the race detector distorts the timings
// and the test checks no concurrency.
func skipUnderRace(t *testing.T) {
	t.Helper()
	if raceEnabled {
		t.Skip("timing test, not meaningful under the race detector")
	}
}

const maxLinearGrowth = 24

func TestAdversarialKeywordLineScansFast(t *testing.T) {
	skipUnderRace(t)
	// Not parallel: it measures time, which other tests running beside it
	// would distort.
	g := growth(t, 512<<10, 4<<20, func(n int) func() {
		text := strings.Repeat("session_token=A", n/len("session_token=A"))
		return func() { Find(text) }
	})
	if g > maxLinearGrowth {
		t.Errorf("scanning repeated keywords grows %.1fx for an 8x input; want linear", g)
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
	line := func(keys int) (string, []string) {
		var sb strings.Builder
		sb.WriteString(`{"type":"user","message":{"content":"`)
		ids := make([]string, keys)
		for i := range ids {
			ids[i] = "AKIA" + fake(int64(1000+i), 16, upper)
			sb.WriteString("k" + strings.Repeat("x", i%7) + "=" + ids[i] + " ")
			sb.WriteString(strings.Repeat("lorem ipsum dolor ", 400)) // about 7 KB between keys
		}
		sb.WriteString(`"}}` + "\n")
		return sb.String(), ids
	}
	// Every key is replaced and none survives.
	text, ids := line(1000)
	p := rawJSONL(t, text)
	if res, err := RedactFile(p, true, true, allRules()); err != nil || res.Replaced != len(ids) {
		t.Fatalf("redact: replaced %d, err %v", res.Replaced, err)
	}
	out := readFile(t, p)
	for _, id := range ids {
		if strings.Contains(out, id) {
			t.Fatal("a key is still in the file")
		}
	}
	// The work grows linearly with the number of distinct keys on the line.
	if raceEnabled {
		return // timings under the race detector mean nothing
	}
	g := growth(t, 125, 1000, func(keys int) func() {
		text, _ := line(keys)
		p := rawJSONL(t, text)
		return func() {
			if _, err := RedactFile(p, true, true, allRules()); err != nil {
				t.Fatal(err)
			}
		}
	})
	if g > maxLinearGrowth {
		t.Errorf("redacting distinct keys on one line grows %.1fx for 8x the keys; want linear", g)
	}
}
