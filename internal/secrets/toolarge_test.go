package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestScanTextOversizedFails(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "big.txt")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(maxTextFile + 1)
	f.Close()
	if err != nil {
		t.Skip(err)
	}
	if _, err := ScanText(p); !errors.Is(err, ErrTooLarge) {
		t.Errorf("ScanText err = %v, want ErrTooLarge", err)
	}
	tf, err := readText(p)
	if err != nil || tf.text != nil {
		t.Errorf("readText text=%v err=%v: the redaction reader must stay silent", tf.text != nil, err)
	}
}
