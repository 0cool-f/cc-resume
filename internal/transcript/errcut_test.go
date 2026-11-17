package transcript

import (
	"strings"
	"testing"
)

func TestCutErrTextDropsTokenCutInHalf(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("a", maxErrChars-10) + " "
	key := "AKIA" + strings.Repeat("Q", 16)
	got := cutErrText(head + key + " tail")
	if strings.Contains(got, "AKIA") {
		t.Fatalf("cut kept part of the token: %q", got[len(got)-20:])
	}
	if !strings.HasSuffix(got, " …") || len(got) > maxErrChars+len(" …") {
		t.Errorf("unexpected cut: len %d, end %q", len(got), got[len(got)-5:])
	}
	if s := strings.Repeat("b", 10) + " " + key; cutErrText(s) != s {
		t.Errorf("short text changed")
	}
	if got := cutErrText(strings.Repeat("c", maxErrChars+1)); got != "…" {
		t.Errorf("text without spaces: %q", got)
	}
}
