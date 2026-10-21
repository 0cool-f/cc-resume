package secrets

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func rawJSONL(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// blindSpotLines are valid JSON lines that hide id where the old scanner did
// not look.
func blindSpotLines(id, secret string) map[string]string {
	long := strings.Repeat("ab;", 3000) + id + ";" + strings.Repeat("cd;", 3000)
	return map[string]string{
		"long string without whitespace":    `{"type":"user","message":{"content":"` + long + `"}}`,
		"skipped key cwd":                   `{"type":"user","cwd":"/work/` + id + `/x","message":{"content":"hi"}}`,
		"skipped key version":               `{"type":"user","version":"` + id + `","message":{"content":"hi"}}`,
		"object key":                        `{"type":"user","message":{"` + id + `":"value"}}`,
		"shadowed duplicate key":            `{"type":"user","message":{"content":"` + id + `","content":"clean"}}`,
		"unicode escape":                    `{"type":"user","message":{"content":"x \u0041` + id[1:] + ` y"}}`,
		"key and value as separate strings": `{"type":"user","toolUseResult":{"env":{"AWS_SECRET_ACCESS_KEY":"` + secret + `"}}}`,
	}
}

func TestScanJSONLBlindSpots(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(201, 16, upper)
	secret := fake(202, 40, b64) + ""
	for name, line := range blindSpotLines(id, secret) {
		p := rawJSONL(t, line)
		fs, err := ScanJSONL(p)
		if err != nil {
			t.Fatal(err)
		}
		if len(fs) == 0 {
			t.Errorf("%s: no finding", name)
		}
	}
}

func TestRedactJSONLBlindSpots(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(201, 16, upper)
	secret := fake(202, 40, b64)
	for name, line := range blindSpotLines(id, secret) {
		p := rawJSONL(t, line)
		res, err := RedactFile(p, true, true, allRules())
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if res.Replaced == 0 {
			t.Errorf("%s: nothing replaced", name)
		}
		out := readFile(t, p)
		for _, v := range []string{id, secret, id[1:]} {
			if strings.Contains(out, v) {
				t.Errorf("%s: cleartext remains", name)
			}
		}
		for l := range strings.SplitSeq(strings.TrimSuffix(out, "\n"), "\n") {
			if !json.Valid([]byte(l)) {
				t.Errorf("%s: invalid JSON after redaction", name)
			}
		}
	}
}

func TestScanJSONLStillSkipsBase64Data(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(203, 16, upper)
	blob := strings.Repeat(fake(204, 64, b64), 200) + "/" + id + "/"
	p := writeJSONL(t,
		map[string]any{"type": "user", "signature": blob, "message": map[string]any{"content": []any{
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": blob}},
		}}})
	if fs, _ := ScanJSONL(p); len(fs) != 0 {
		t.Errorf("findings in base64 data: %+v", fs)
	}
}

func TestScanJSONLLongStringChunks(t *testing.T) {
	t.Parallel()
	id1 := "AKIA" + fake(205, 16, upper)
	id2 := "AKIA" + fake(206, 16, upper)
	pad := strings.Repeat("z;", 600<<10) // 1.2 MB of text, no whitespace
	text := id1 + ";" + pad + id2 + ";" + pad + id1 + ";"
	raw, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": text}})
	p := rawJSONL(t, string(raw))
	fs, _ := ScanJSONL(p)
	counts := map[string]int{}
	for _, f := range fs {
		counts[f.Hash] = f.Count
	}
	if len(fs) != 2 || counts[hashOf(id1)] != 2 || counts[hashOf(id2)] != 1 {
		t.Errorf("chunked scan = %+v", fs)
	}
}

// utf16Bytes encodes s as UTF-16 with an optional byte order mark.
func utf16Bytes(s string, bigEndian, bom bool) []byte {
	var b []byte
	put := func(u uint16) {
		if bigEndian {
			b = append(b, byte(u>>8), byte(u))
		} else {
			b = append(b, byte(u), byte(u>>8))
		}
	}
	if bom {
		put(0xfeff)
	}
	for _, u := range utf16.Encode([]rune(s)) {
		put(u)
	}
	return b
}

func TestUTF16TextScannedAndRedactedInPlace(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(207, 16, upper)
	text := "line one\r\nAWS_ACCESS_KEY_ID=" + id + "\r\nend\r\n"
	cases := map[string][]byte{
		"LE with BOM":    utf16Bytes(text, false, true),
		"BE with BOM":    utf16Bytes(text, true, true),
		"LE without BOM": utf16Bytes(text, false, false),
		"BE without BOM": utf16Bytes(text, true, false),
	}
	for name, content := range cases {
		p := filepath.Join(t.TempDir(), "h.txt")
		os.WriteFile(p, content, 0o640)
		fs, err := ScanText(p)
		if err != nil || len(fs) != 1 || fs[0].Line != 2 {
			t.Errorf("%s: scan = %+v, %v", name, fs, err)
			continue
		}
		res, err := RedactFile(p, false, true, allRules())
		if err != nil || res.Replaced != 1 {
			t.Errorf("%s: redact = %+v, %v", name, res, err)
			continue
		}
		got, _ := os.ReadFile(p)
		bigEndian := strings.Contains(name, "BE")
		want := utf16Bytes(strings.Replace(text, id, Token("aws-access-key-id"), 1), bigEndian, strings.Contains(name, "with BOM"))
		if !bytes.Equal(got, want) {
			t.Errorf("%s: the file was not written back in its encoding", name)
		}
	}
}

func TestBinaryWithNULsStillSkipped(t *testing.T) {
	t.Parallel()
	id := "AKIA" + fake(208, 16, upper)
	p := filepath.Join(t.TempDir(), "b.bin")
	os.WriteFile(p, append([]byte{0, 1, 0, 2, 0, 0, 3}, []byte(" "+id)...), 0o644)
	if fs, _ := ScanText(p); len(fs) != 0 {
		t.Error("a binary file was scanned")
	}
}
