package secrets

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/safeio"
)

// linkedPair writes a text file holding an AWS key and a second hard link to
// it; the test is skipped where hard links are not available.
func linkedPair(t *testing.T) (path, twin, key string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs hard links")
	}
	v := newRedactValues()
	dir := t.TempDir()
	path, twin = filepath.Join(dir, "a@v1"), filepath.Join(dir, "b@v1")
	writeFile(t, path, "K="+v.aws+"\n", 0o640)
	if err := os.Link(path, twin); err != nil {
		t.Skipf("hard links are not supported here: %v", err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(path, old, old)
	return path, twin, v.aws
}

func linkedTarget(path, twin string) Target {
	return Target{Path: path, Links: []string{path, twin}}
}

func noTemps(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if left, _ := filepath.Glob(filepath.Join(d, ".cc-resume-redact-*")); len(left) > 0 {
			t.Errorf("temporary files left: %v", left)
		}
	}
}

func TestRedactLinkedFileReplacesEveryLink(t *testing.T) {
	t.Parallel()
	path, twin, key := linkedPair(t)
	before, _ := os.Stat(path)
	res, err := RedactTarget(context.Background(), linkedTarget(path, twin), true, allRules())
	if err != nil || res.Replaced != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	a, _ := os.Stat(path)
	b, _ := os.Stat(twin)
	if os.SameFile(a, before) || os.SameFile(b, before) || os.SameFile(a, b) {
		t.Error("every link must be a separate new file")
	}
	for _, p := range []string{path, twin} {
		if got := readFile(t, p); strings.Contains(got, key) || !strings.Contains(got, Token("aws-access-key-id")) {
			t.Errorf("%s = %q", filepath.Base(p), got)
		}
	}
	if !a.ModTime().Equal(before.ModTime()) || !permIs(a.Mode(), 0o640) || !permIs(b.Mode(), 0o640) {
		t.Errorf("mtime %v mode %v, want %v and 0640", a.ModTime(), a.Mode().Perm(), before.ModTime())
	}
	noTemps(t, filepath.Dir(path))
}

func TestRedactLinkedFileWriteFailureKeepsLinksIntact(t *testing.T) {
	restore := limitFileSize(t, 8) // skips where file size limits do not exist
	path, twin, _ := linkedPair(t)
	orig := readFile(t, path)
	beforeLinkedCommit = restore.apply
	t.Cleanup(func() { beforeLinkedCommit = nil })
	if _, err := RedactTarget(context.Background(), linkedTarget(path, twin), true, allRules()); err == nil {
		t.Fatal("the failed write was not reported")
	}
	restore.undo()
	for _, p := range []string{path, twin} {
		if got := readFile(t, p); got != orig {
			t.Errorf("%s holds %d bytes after the failed rewrite", filepath.Base(p), len(got))
		}
	}
	noTemps(t, filepath.Dir(path))
}

func TestRedactLinkedFilePartialFailureLeavesValidFilesAndCanBeRerun(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("directory permissions do not stop root")
	}
	path, _, key := linkedPair(t)
	other := t.TempDir()
	twin := filepath.Join(other, "b@v1")
	if err := os.Link(path, twin); err != nil {
		t.Skip(err)
	}
	os.Remove(filepath.Join(filepath.Dir(path), "b@v1"))
	orig := readFile(t, path)
	os.Chmod(other, 0o500) // the second link's directory refuses a new file
	t.Cleanup(func() { os.Chmod(other, 0o755) })
	_, err := RedactTarget(context.Background(), linkedTarget(path, twin), true, allRules())
	if err == nil || !strings.Contains(err.Error(), "1 of 2 links were replaced") {
		t.Fatalf("err = %v", err)
	}
	if got := readFile(t, path); strings.Contains(got, key) || !strings.Contains(got, Token("aws-access-key-id")) {
		t.Errorf("the first link = %q", got)
	}
	if got := readFile(t, twin); got != orig {
		t.Errorf("the second link = %q, want the intact original", got)
	}
	os.Chmod(other, 0o755)
	if res, err := RedactFile(twin, false, true, allRules()); err != nil || res.Replaced != 1 {
		t.Fatalf("rerun: %+v, %v", res, err)
	}
	if strings.Contains(readFile(t, twin), key) {
		t.Error("the rerun left the key")
	}
	noTemps(t, filepath.Dir(path), other)
}

func TestRedactLinkedFileRefusesChangedLinks(t *testing.T) {
	for name, change := range map[string]func(path, twin string){
		"extra link": func(path, twin string) { os.Link(path, filepath.Join(filepath.Dir(path), "c@v1")) },
		"link replaced by another file": func(path, twin string) {
			os.Remove(twin)
			os.WriteFile(twin, []byte("other\n"), 0o644)
		},
		"appended": func(path, twin string) {
			f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString("more\n")
			f.Close()
		},
	} {
		t.Run(name, func(t *testing.T) {
			path, twin, key := linkedPair(t)
			beforeLinkedCommit = func() { change(path, twin) }
			defer func() { beforeLinkedCommit = nil }()
			_, err := RedactTarget(context.Background(), linkedTarget(path, twin), true, allRules())
			if err == nil {
				t.Fatal("no error")
			}
			if got := readFile(t, path); !strings.Contains(got, key) {
				t.Errorf("the original was replaced: %q", got)
			}
			noTemps(t, filepath.Dir(path))
		})
	}
}

func TestRedactLinkedFileReportsLinkThatAppearsDuringReplacement(t *testing.T) {
	path, twin, key := linkedPair(t)
	third := filepath.Join(filepath.Dir(path), "c@v1")
	afterLinkReplaced = func(i int) {
		if i == 0 {
			os.Link(twin, third) // twin is not replaced yet, so this links the original
		}
	}
	defer func() { afterLinkReplaced = nil }()
	_, err := RedactTarget(context.Background(), linkedTarget(path, twin), true, allRules())
	if err == nil || !strings.Contains(err.Error(), "a link outside the selection appeared; it still holds the original content") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), third) {
		t.Errorf("the error names content or a path: %v", err)
	}
	if got := readFile(t, third); !strings.Contains(got, key) {
		t.Errorf("the outside link = %q", got)
	}
}

func TestRedactTargetChecksIdentityAndLinkCount(t *testing.T) {
	t.Parallel()
	path, twin, key := linkedPair(t)
	// Two links, but the target says one.
	if _, err := RedactTarget(context.Background(), Target{Path: path}, true, allRules()); !errors.Is(err, ErrChanged) {
		t.Errorf("a linked file without its links: err = %v", err)
	}
	os.Remove(twin)
	if _, err := RedactTarget(context.Background(), Target{Path: path, Want: safeio.ID{Dev: 1, Ino: 2}}, true, allRules()); !errors.Is(err, ErrChanged) {
		t.Errorf("another identity: err = %v", err)
	}
	f, _ := os.Open(path)
	id, _, _ := safeio.Identity(f)
	f.Close()
	if res, err := RedactTarget(context.Background(), Target{Path: path, Want: id}, true, allRules()); err != nil || res.Replaced != 1 {
		t.Errorf("planned file: %+v, %v", res, err)
	}
	if strings.Contains(readFile(t, path), key) {
		t.Error("not redacted")
	}
}

func TestRedactRefusesSymlinkAndFIFO(t *testing.T) {
	t.Parallel()
	path, twin, key := linkedPair(t)
	os.Remove(twin)
	link := filepath.Join(filepath.Dir(path), "ln")
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}
	if _, err := RedactFile(link, false, true, allRules()); !errors.Is(err, safeio.ErrNotRegular) {
		t.Errorf("symlink: err = %v", err)
	}
	if got := readFile(t, path); !strings.Contains(got, key) {
		t.Error("the symlink target was rewritten")
	}
}

func TestRedactLinkedFileDryRunWritesNothing(t *testing.T) {
	t.Parallel()
	path, twin, _ := linkedPair(t)
	orig := readFile(t, path)
	res, err := RedactTarget(context.Background(), linkedTarget(path, twin), false, allRules())
	if err != nil || res.Replaced != 1 || readFile(t, path) != orig || readFile(t, twin) != orig {
		t.Errorf("res=%+v err=%v", res, err)
	}
}

func TestRedactLinkedFileWarnsWhenTheOriginalIsNotReportedAsReleased(t *testing.T) {
	path, twin, key := linkedPair(t)
	elsewhere := filepath.Join(t.TempDir(), "outside@v1")
	afterLinkReplaced = func(i int) {
		if i == 0 {
			os.Link(twin, elsewhere) // not found next to the batch, like a stale count on a network file system
		}
	}
	defer func() { afterLinkReplaced = nil }()
	res, err := RedactTarget(context.Background(), linkedTarget(path, twin), true, allRules())
	if err != nil || res.Warning == "" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for _, p := range []string{path, twin} {
		if strings.Contains(readFile(t, p), key) {
			t.Errorf("%s still holds the key", filepath.Base(p))
		}
	}
	if strings.Contains(res.Warning, key) || strings.Contains(res.Warning, elsewhere) {
		t.Errorf("the warning names content or a path: %q", res.Warning)
	}
}

func TestRedactStopsBetweenLinesWhenCancelled(t *testing.T) {
	t.Parallel()
	var sb strings.Builder
	for i := range 50 {
		sb.WriteString(`{"type":"user","message":{"content":"` + "AKIA" + fake(int64(i), 16, upper) + `"}}` + "\n")
	}
	p := rawJSONL(t, sb.String())
	before := readFile(t, p)
	// The context ends after a few checks, midway through the first pass;
	// the file stays as it was.
	_, err := RedactTarget(&endsAfter{Context: context.Background(), n: 3}, Target{Path: p, JSONL: true}, true, allRules())
	if !errors.Is(err, ErrCancelled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, p) != before {
		t.Error("a cancelled redaction changed the file")
	}
}
