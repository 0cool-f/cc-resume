package secrets

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"cc-resume/internal/safeio"
)

// Token is the text that replaces a redacted value of the given rule.
func Token(rule string) string { return "[REDACTED:" + rule + "]" }

// RedactResult summarizes one file: how many values were (or, in a dry run,
// would be) replaced, in total and per rule. It never holds a value.
type RedactResult struct {
	Replaced int
	ByRule   map[string]int
	// Warning is set when the file was redacted but one check could not be
	// confirmed; the content of every link name was verified.
	Warning string
}

func (r *RedactResult) add(rule string, n int) {
	if n == 0 {
		return
	}
	if r.ByRule == nil {
		r.ByRule = map[string]int{}
	}
	r.ByRule[rule] += n
	r.Replaced += n
}

// ErrChanged is returned, before anything is written, when the file is not
// the one that was planned: it was replaced, or its hard link count differs.
var ErrChanged = safeio.ErrChanged

// Target is a file to redact and what it must still be when it is written.
type Target struct {
	Path  string
	JSONL bool
	// Want is the identity (device and inode) of the file when it was planned;
	// the zero value skips the comparison.
	Want safeio.ID
	// Links lists every path of a hard-linked file, Path included, and
	// includes all its links; without it the file must have exactly one.
	Links []string
}

// ErrCancelled is returned, wrapping the context's error, with the file
// untouched when the context of a redaction was cancelled.
var ErrCancelled = errors.New("cancelled")

// RedactFile replaces every secret of the rules set in on with Token(rule) in
// the file at path; cleartext only lives inside this call. A jsonl file is
// rewritten line by line on its raw bytes and must stay valid JSON per line;
// any line that cannot be redacted completely leaves the whole file
// untouched and returns an error. With write false nothing is written but
// the same checks run. Errors never contain file content.
func RedactFile(path string, jsonl, write bool, on map[string]bool) (RedactResult, error) {
	return RedactTarget(context.Background(), Target{Path: path, JSONL: jsonl}, write, on)
}

// RedactTarget is RedactFile for a Target. The file is opened without following
// symlinks and must be the planned one (ErrChanged otherwise). A file with
// several links is replaced under every link name, one atomic rename each, so
// every intermediate state is a valid file; the links stop sharing an inode.
// ctx is checked before each line and each chunk of text; once it is done the
// file is left untouched and ErrCancelled is returned.
func RedactTarget(ctx context.Context, t Target, write bool, on map[string]bool) (RedactResult, error) {
	src, err := openTarget(t)
	if err != nil {
		return RedactResult{}, err
	}
	defer src.Close()
	if t.JSONL {
		return redactJSONL(ctx, t, src, on, write)
	}
	return redactText(ctx, t, src, on, write)
}

// cancelled is ErrCancelled wrapping the reason ctx ended, or nil while it runs.
func cancelled(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrCancelled, context.Cause(ctx))
}

func linkCount(t Target) uint64 {
	if len(t.Links) > 0 {
		return uint64(len(t.Links))
	}
	return 1
}

// openTarget opens the file of t and checks its identity and link count.
func openTarget(t Target) (*os.File, error) {
	f, err := safeio.OpenRegular(t.Path)
	if err != nil {
		return nil, err
	}
	if err := verifyOpen(f, t); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// verifyOpen checks the opened file against the identity and link count of t.
func verifyOpen(f *os.File, t Target) error {
	id, n, ok := safeio.Identity(f)
	if !ok {
		return nil
	}
	if (t.Want != safeio.ID{} && id != t.Want) || n != linkCount(t) {
		return fmt.Errorf("%s: %w", filepath.Base(t.Path), ErrChanged)
	}
	return nil
}

// verifyWritten rescans every path of t and fails when a value of the enabled
// rules remains.
func verifyWritten(t Target, on map[string]bool) error {
	paths := t.Links
	if len(paths) == 0 {
		paths = []string{t.Path}
	}
	for _, p := range paths {
		var left []Finding
		var err error
		if t.JSONL {
			left, err = scanJSONL(p, on)
		} else {
			left, err = scanText(p, on)
		}
		if err != nil || len(left) > 0 {
			return errors.New("verification failed: secrets remain after the rewrite")
		}
	}
	return nil
}

type fillFunc func(io.Writer) (RedactResult, error)

// redactLine redacts one jsonl line (with its trailing newline, if any) and
// returns it unchanged when it holds no value of the enabled rules. Every value
// found anywhere in the line, keys and duplicate keys included, is replaced in
// the raw bytes by all its escaped spellings; the result must still be valid
// JSON when the input was, and must hold none of the values.
func redactLine(b []byte, on map[string]bool) ([]byte, RedactResult, error) {
	var res RedactResult
	if !lineMayMatch(b) {
		return b, res, nil
	}
	content, nl := b, []byte(nil)
	if bytes.HasSuffix(b, []byte("\n")) {
		content, nl = b[:len(b)-1], b[len(b)-1:]
	}
	text, _, ms := lineMatches(content, on)
	if len(ms) == 0 {
		return b, res, nil
	}
	valid := json.Valid(content)
	type found struct{ value, rule string }
	var vals []found
	seen := map[string]bool{}
	for _, m := range ms {
		if val := text[m.Start:m.End]; !seen[val] {
			seen[val] = true
			vals = append(vals, found{val, m.Rule})
		}
	}
	// Longer values first, so a value that contains another is replaced whole.
	sort.SliceStable(vals, func(i, j int) bool { return len(vals[i].value) > len(vals[j].value) })

	// Every value is replaced in one pass over the line: first under each of
	// its escaped spellings, then under any other spelling that decodes to it,
	// such as \\u0041 for A.
	forms, decoded, literal := newByteTrie(), newRuneTrie(), newByteTrie()
	repl := make([]string, len(vals))
	for i, f := range vals {
		repl[i] = Token(f.rule)
		for _, form := range escapedForms(f.value) {
			forms.add(form, i+1)
		}
		if !valid {
			forms.add(f.value, i+1)
		}
		decoded.add(f.value, i+1)
		literal.add(f.value, i+1)
	}
	cur, counts := forms.replace(string(content), repl)
	for id, n := range counts {
		res.add(vals[id-1].rule, n)
	}
	cur, counts = decoded.replaceDecoded(cur, repl)
	for id, n := range counts {
		res.add(vals[id-1].rule, n)
	}
	if valid && !json.Valid([]byte(cur)) {
		return b, res, errors.New("the redacted line would not be valid JSON")
	}
	left, _, lms := lineMatches([]byte(cur), on)
	if len(lms) > 0 || literal.contains(left) {
		return b, res, errors.New("a value is still present after replacing its escaped forms")
	}
	return append([]byte(cur), nl...), res, nil
}

// redactSpans replaces the matches of text by position; it is used for plain
// text files.
func redactSpans(ctx context.Context, text []byte, on map[string]bool) ([]byte, RedactResult, error) {
	var res RedactResult
	s := string(text)
	ms, err := findLongCtx(ctx, s, on)
	if err != nil {
		return text, res, err
	}
	if len(ms) == 0 {
		return text, res, nil
	}
	var b strings.Builder
	last := 0
	for _, m := range ms {
		b.WriteString(s[last:m.Start])
		b.WriteString(Token(m.Rule))
		last = m.End
		res.add(m.Rule, 1)
	}
	b.WriteString(s[last:])
	left, err := findLongCtx(ctx, b.String(), on)
	if err != nil {
		return text, res, err
	}
	if len(left) > 0 {
		return text, res, errors.New("a value is still present after redaction")
	}
	return []byte(b.String()), res, nil
}

// escapedForms lists the JSON string-body encodings of v that a writer may
// have used: JSON.stringify, then Go's encoder with and without HTML escaping.
func escapedForms(v string) []string {
	forms := []string{jsStringify(v)}
	for _, html := range []bool{true, false} {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(html)
		if enc.Encode(v) != nil {
			continue
		}
		f := strings.TrimSuffix(buf.String(), "\n")
		f = f[1 : len(f)-1]
		dup := false
		for _, o := range forms {
			dup = dup || o == f
		}
		if !dup {
			forms = append(forms, f)
		}
	}
	return forms
}

// jsStringify is the body of JSON.stringify(v): quote, backslash and control
// characters are escaped, everything else is written as is.
func jsStringify(v string) string {
	var b strings.Builder
	for _, r := range v {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// processJSONL streams r through redactLine, writing the result to w when it
// is not nil; a line longer than maxLine is an error, because it cannot be
// checked.
func processJSONL(ctx context.Context, r io.Reader, on map[string]bool, w io.Writer) (RedactResult, error) {
	var total RedactResult
	br := bufio.NewReaderSize(r, 256<<10)
	for line := 1; ; line++ {
		if err := cancelled(ctx); err != nil {
			return total, err
		}
		b, tooLong, rerr := readLine(br, maxLine)
		if tooLong {
			return total, fmt.Errorf("line %d is too large to check", line)
		}
		if len(b) > 0 {
			out, r, err := redactLine(b, on)
			if err != nil {
				return total, fmt.Errorf("line %d: %w", line, err)
			}
			for rule, n := range r.ByRule {
				total.add(rule, n)
			}
			if w != nil {
				if _, err := w.Write(out); err != nil {
					return total, err
				}
			}
		}
		if errors.Is(rerr, io.EOF) {
			return total, nil
		}
		if rerr != nil {
			return total, rerr
		}
	}
}

func redactJSONL(ctx context.Context, t Target, src *os.File, on map[string]bool, write bool) (RedactResult, error) {
	before, err := src.Stat()
	if err != nil {
		return RedactResult{}, err
	}
	res, err := processJSONL(ctx, src, on, nil)
	if err != nil || res.Replaced == 0 || !write {
		return res, err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return res, err
	}
	res, err = replace(t, src, before, func(w io.Writer) (RedactResult, error) { return processJSONL(ctx, src, on, w) })
	if err != nil {
		return res, err
	}
	return res, verifyWritten(t, on)
}

func redactText(ctx context.Context, t Target, src *os.File, on map[string]bool, write bool) (RedactResult, error) {
	var res RedactResult
	before, err := src.Stat()
	if err != nil {
		return res, err
	}
	tf, err := readTextFrom(src)
	if err != nil || tf.text == nil {
		return res, err
	}
	out, res, err := redactSpans(ctx, tf.text, on)
	if err != nil || res.Replaced == 0 || !write {
		return res, err
	}
	if tf.enc.utf16 {
		if !bytes.Equal(encodeUTF16(string(tf.text), tf.enc), tf.raw) {
			return res, errors.New("cannot redact: the UTF-16 file does not round-trip")
		}
		out = encodeUTF16(string(out), tf.enc)
	}
	res, err = replace(t, src, before, func(w io.Writer) (RedactResult, error) {
		_, err := w.Write(out)
		return res, err
	})
	if err != nil {
		return res, err
	}
	return res, verifyWritten(t, on)
}

var errChangedWhileRedacting = errors.New("the file changed while it was being redacted")

// replace installs what fill writes over the file of t, atomically for a
// file with one link and link by link for a hard-linked one.
func replace(t Target, src *os.File, before os.FileInfo, fill fillFunc) (RedactResult, error) {
	if len(t.Links) == 0 {
		return replaceFile(t, src, before, fill)
	}
	return replaceLinked(t, src, before, fill)
}

// stillTheSame fails unless the opened file kept its size, modification time,
// identity and link count and t.Path still names it.
func stillTheSame(t Target, src *os.File, before os.FileInfo) error {
	now, err := src.Stat()
	if err != nil || now.Size() != before.Size() || !now.ModTime().Equal(before.ModTime()) {
		return errChangedWhileRedacting
	}
	if err := verifyOpen(src, t); err != nil {
		return err
	}
	if lst, err := os.Lstat(t.Path); err != nil || !os.SameFile(lst, now) {
		return errChangedWhileRedacting
	}
	return nil
}

// writeTemp creates a synced temporary file in dir holding what fill writes,
// with the owner (where permitted), permissions and modification time of
// before. Extended attributes and ACLs are not carried over. The file is
// removed again when anything fails.
func writeTemp(dir string, before os.FileInfo, fill fillFunc) (string, RedactResult, error) {
	var res RedactResult
	tmp, err := os.CreateTemp(dir, ".cc-resume-redact-*")
	if err != nil {
		return "", res, err
	}
	name := tmp.Name()
	bw := bufio.NewWriterSize(tmp, 256<<10)
	res, err = fill(bw)
	if err == nil {
		err = bw.Flush()
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = finishTemp(name, before)
	}
	if err != nil {
		os.Remove(name)
		return "", res, err
	}
	return name, res, nil
}

// finishTemp gives name the owner, permissions and modification time of before.
func finishTemp(name string, before os.FileInfo) error {
	keepOwner(name, before)
	if err := os.Chmod(name, before.Mode().Perm()); err != nil && runtime.GOOS != "windows" { // permission bits are advisory on Windows
		return err
	}
	return os.Chtimes(name, time.Now(), before.ModTime())
}

// replaceFile atomically replaces t.Path with what fill writes; the rename is
// refused when the original changed meanwhile. Windows cannot rename over a
// file that is open, because Go opens files without FILE_SHARE_DELETE, so
// there the original is closed after the last check and the name compared
// once more before the rename.
func replaceFile(t Target, src *os.File, before os.FileInfo, fill fillFunc) (RedactResult, error) {
	name, res, err := writeTemp(filepath.Dir(t.Path), before, fill)
	if err != nil {
		return res, err
	}
	defer os.Remove(name) // no-op once renamed
	if err := stillTheSame(t, src, before); err != nil {
		return res, err
	}
	if releaseBeforeRename {
		orig, _ := src.Stat()
		src.Close()
		if err := sameAsOriginal(t.Path, orig); err != nil {
			return res, err
		}
	}
	return res, os.Rename(name, t.Path)
}

// releaseBeforeRename is set where a file cannot be renamed over while open.
var releaseBeforeRename = runtime.GOOS == "windows"

// beforeLinkedCommit, when set by a test, runs after the redacted temporary
// file is complete and before the links are checked.
var beforeLinkedCommit func()

// afterLinkReplaced, when set by a test, runs after link i was replaced.
var afterLinkReplaced func(i int)

// replaceLinked builds the redacted content once, then replaces every link
// name with its own fresh copy by an atomic rename. The original stays open
// and is checked against every link name right before replacing; afterwards
// it must have no link left. Each link ends as a separate file.
func replaceLinked(t Target, src *os.File, before os.FileInfo, fill fillFunc) (RedactResult, error) {
	name, res, err := writeTemp(filepath.Dir(t.Path), before, fill)
	if err != nil {
		return res, err
	}
	defer os.Remove(name)
	if beforeLinkedCommit != nil {
		beforeLinkedCommit()
	}
	if err := stillTheSame(t, src, before); err != nil {
		return res, err
	}
	orig, err := src.Stat()
	if err != nil {
		return res, err
	}
	for _, l := range t.Links {
		if err := sameAsOriginal(l, orig); err != nil {
			return res, err
		}
	}
	holdsOriginal := !releaseBeforeRename
	if !holdsOriginal {
		src.Close()
	}
	for i, l := range t.Links {
		// The names were all checked above; a name that changed since then
		// stops the run with the earlier links already replaced.
		err := sameAsOriginal(l, orig)
		if err == nil {
			err = installCopy(name, l, before)
		}
		if err != nil {
			return res, fmt.Errorf("%d of %d links were replaced, the others still hold the original content: %w", i, len(t.Links), err)
		}
		if afterLinkReplaced != nil {
			afterLinkReplaced(i)
		}
	}
	if holdsOriginal {
		if _, n, ok := safeio.Identity(src); ok && n != 0 {
			// Every named link was replaced; a remaining count may come from a link
			// outside the selection or from a file system that reports it late.
			for _, l := range t.Links {
				if err := sameAsOriginal(l, orig); err == nil {
					return res, fmt.Errorf("%s still holds the original content", filepath.Base(l))
				}
			}
			if otherLinkNearby(t.Links, orig) {
				return res, fmt.Errorf("a link outside the selection appeared; it still holds the original content (%d)", n)
			}
			res.Warning = "could not confirm that the original file was released; every link of the batch holds the redacted content"
		}
	}
	return res, nil
}

// sameAsOriginal checks that path is a regular file with the identity of orig.
func sameAsOriginal(path string, orig os.FileInfo) error {
	lst, err := os.Lstat(path)
	if err != nil || !lst.Mode().IsRegular() || !os.SameFile(lst, orig) {
		return fmt.Errorf("%s: %w", filepath.Base(path), ErrChanged)
	}
	return nil
}

// installCopy renames a fresh copy of the file at from over link, creating the
// copy in the directory of link.
func installCopy(from, link string, before os.FileInfo) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(link), ".cc-resume-redact-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op once renamed
	_, err = io.Copy(tmp, in)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = finishTemp(name, before)
	}
	if err != nil {
		return err
	}
	return os.Rename(name, link)
}

// decodeAt returns the character that starts at raw[i] once JSON string
// escapes are decoded, and the number of raw bytes it spans; an invalid escape
// is read as a literal backslash.
func decodeAt(raw string, i int) (rune, int) {
	if raw[i] != '\\' || i+1 >= len(raw) {
		r, w := utf8.DecodeRuneInString(raw[i:])
		return r, w
	}
	switch c := raw[i+1]; c {
	case '"', '\\', '/':
		return rune(c), 2
	case 'b':
		return '\b', 2
	case 'f':
		return '\f', 2
	case 'n':
		return '\n', 2
	case 'r':
		return '\r', 2
	case 't':
		return '\t', 2
	case 'u':
		r, n := hex4(raw[i+2:])
		if n == 0 {
			break
		}
		w := 2 + n
		if utf16.IsSurrogate(r) && strings.HasPrefix(raw[i+w:], `\u`) {
			if r2, n2 := hex4(raw[i+w+2:]); n2 > 0 {
				if d := utf16.DecodeRune(r, r2); d != utf8.RuneError {
					return d, w + 2 + n2
				}
			}
		}
		return r, w
	}
	return '\\', 1
}

// otherLinkNearby reports whether a file next to one of links is another name
// of the original file.
func otherLinkNearby(links []string, orig os.FileInfo) bool {
	seen := map[string]bool{}
	for _, l := range links {
		dir := filepath.Dir(l)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if st, err := os.Lstat(filepath.Join(dir, e.Name())); err == nil && st.Mode().IsRegular() && os.SameFile(st, orig) {
				return true
			}
		}
	}
	return false
}
