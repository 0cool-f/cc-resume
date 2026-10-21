package secrets

import (
	"strings"
	"testing"
)

func TestRedactJSONLKeepsCRLF(t *testing.T) {
	t.Parallel()
	v := newRedactValues()
	path := t.TempDir() + "/s.jsonl"
	body := `{"type":"user","uuid":"a","message":{"content":"key ` + v.aws + `"}}` + "\r\n" +
		`{"type":"user","uuid":"b","message":{"content":"plain"}}` + "\r\n"
	writeFile(t, path, body, 0o600)
	res, err := RedactFile(path, true, true, allRules())
	if err != nil || res.Replaced != 1 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	got := readFile(t, path)
	if strings.Contains(got, v.aws) || strings.Count(got, "\r\n") != 2 || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Errorf("line endings or value changed: %q", got)
	}
}
