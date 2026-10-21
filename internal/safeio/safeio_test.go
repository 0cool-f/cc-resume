package safeio

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenRegularRefusesSymlinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "t")
	os.WriteFile(target, []byte("x"), 0o644)
	link := filepath.Join(dir, "l")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if _, err := OpenRegular(link); !errors.Is(err, ErrNotRegular) {
		t.Errorf("err = %v", err)
	}
	f, err := OpenRegular(target)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestIdentityReportsLinkCount(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("needs hard links")
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(a, []byte("x"), 0o644)
	if err := os.Link(a, b); err != nil {
		t.Skip(err)
	}
	f, err := OpenRegular(a)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, n, ok := Identity(f)
	lid, ln, lok := LstatIdentity(b)
	if !ok || !lok || n != 2 || ln != 2 || id != lid {
		t.Errorf("fd: %v %d %v; path: %v %d %v", id, n, ok, lid, ln, lok)
	}
	os.Remove(a)
	if _, n, _ := Identity(f); n != 1 {
		t.Errorf("link count after removing one name = %d", n)
	}
}

func TestReadRegularLimited(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	os.WriteFile(p, []byte("12345"), 0o644)
	if b, err := ReadRegularLimited(p, 5); err != nil || string(b) != "12345" {
		t.Errorf("at the limit: %q, %v", b, err)
	}
	if _, err := ReadRegularLimited(p, 4); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over the limit: err = %v", err)
	}
	if _, err := ReadRegularLimited(dir, 100); !errors.Is(err, ErrNotRegular) {
		t.Errorf("directory: err = %v", err)
	}
}
