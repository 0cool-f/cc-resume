package secrets

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestMaskShowsLessOfShorterValues(t *testing.T) {
	t.Parallel()
	long := "ghp_" + strings.Repeat("a1B2", 8) // 36 characters
	mid := "AKIA" + fake(81, 16, upper)        // 20 characters
	short := "short-value-1234"                // 16 characters
	if got, want := Mask("github-token", long), long[:4]+"…"+long[len(long)-4:]; got != want {
		t.Errorf("long mask = %q, want %q", got, want)
	}
	if got, want := Mask("aws-access-key-id", mid), mid[:4]+"…"+mid[len(mid)-2:]; got != want {
		t.Errorf("20-char mask = %q, want %q", got, want)
	}
	thirtyOne := strings.Repeat("x", 31)
	if got, want := Mask("generic-assignment", thirtyOne), "xxxx…xx"; got != want {
		t.Errorf("31-char mask = %q, want %q", got, want)
	}
	thirtyTwo := strings.Repeat("y", 32)
	if got, want := Mask("generic-assignment", thirtyTwo), "yyyy…yyyy"; got != want {
		t.Errorf("32-char mask = %q, want %q", got, want)
	}
	if got := Mask("generic-assignment", short); got != "«generic-assignment»" {
		t.Errorf("short mask = %q", got)
	}
}

func TestHashIsKeyedHMAC(t *testing.T) {
	defer SetHashKey(nil)
	v := "AKIA" + fake(82, 16, upper)
	k1, k2 := []byte(strings.Repeat("k", 32)), []byte(strings.Repeat("q", 32))
	SetHashKey(k1)
	h1 := hashOf(v)
	mac := hmac.New(sha256.New, k1)
	mac.Write([]byte(v))
	if want := hex.EncodeToString(mac.Sum(nil)); h1 != want {
		t.Errorf("hash = %s, want HMAC-SHA256 %s", h1, want)
	}
	plain := sha256.Sum256([]byte(v))
	if h1 == hex.EncodeToString(plain[:]) {
		t.Error("hash is the unsalted SHA-256")
	}
	SetHashKey(k2)
	if hashOf(v) == h1 {
		t.Error("a different key gives the same hash")
	}
	SetHashKey(k1)
	if hashOf(v) != h1 {
		t.Error("the same key gives a different hash")
	}
}
