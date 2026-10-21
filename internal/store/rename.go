package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"cc-resume/internal/safeio"
	"cc-resume/internal/textsafe"
)

// ErrLive is returned when an operation needs a session without a running
// claude process.
var ErrLive = errors.New("session is live in another claude process")

// CleanTitle collapses whitespace so a title is a single line and strips
// terminal control characters.
func CleanTitle(s string) string { return textsafe.OneLine(s) }

// Rename gives a session a custom title the way Claude Code does: it appends a
// custom-title record to the transcript and, when the session directory holds
// a custom-title.json, rewrites that file's customTitle. Live and recently
// modified sessions are refused, and so are a transcript or title file that is
// not a regular file inside the session's own location (a symlink, a
// hard-linked transcript or a path resolving elsewhere). Both targets are
// opened or prepared before anything is written, the title file is replaced
// first, and it is restored when the append fails, so an error never leaves
// the two out of step.
func Rename(claudeDir string, s Session, title string) error {
	title = CleanTitle(title)
	if title == "" {
		return errors.New("empty title")
	}
	live, err := LiveCheck(claudeDir)
	if err != nil {
		return err
	}
	if s.Live || live.IDs[s.ID] {
		return ErrLive
	}
	if RecentlyModified(claudeDir, s) {
		return ErrRecent
	}
	line, err := customTitleLine(s.ID, title)
	if err != nil {
		return err
	}
	roots := containmentRoots(claudeDir)
	if len(roots) == 0 {
		return errors.New("cannot resolve the Claude directory")
	}
	sessDir := filepath.Join(filepath.Dir(s.JSONLPath), s.ID)
	file := filepath.Join(sessDir, "custom-title.json")
	hasFile := false
	if _, err := os.Lstat(file); err == nil {
		hasFile = true
		if err := regularFileInside(resolvedRoots(sessDir), file, false); err != nil {
			return fmt.Errorf("refusing to rename: %w", err)
		}
	}
	app, err := openForAppend(roots, s.JSONLPath)
	if err != nil {
		return err
	}
	defer func() { _ = app.close() }() // already closed on success; this only cleans up after an error
	var tf *titleRewrite
	if hasFile {
		if tf, err = prepareTitleRewrite(file, title); err != nil {
			return err
		}
		defer tf.discard()
		if err := tf.commit(); err != nil {
			return err
		}
	}
	if err := appendRecord(app, line); err != nil {
		if tf != nil {
			if rerr := tf.rollback(); rerr != nil {
				return fmt.Errorf("%w; the title file could not be restored: %w", err, rerr)
			}
		}
		return err
	}
	return app.close()
}

// beforeAppend, when set, runs before the record is appended and its error
// stands for a failed write; tests use it to exercise the rollback.
var beforeAppend func() error

func appendRecord(app *appendTarget, line []byte) error {
	if beforeAppend != nil {
		if err := beforeAppend(); err != nil {
			return err
		}
	}
	return app.write(line)
}

// customTitleLine is the jsonl record, with the field order Claude Code writes.
func customTitleLine(id, title string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	rec := struct {
		Type        string `json:"type"`
		CustomTitle string `json:"customTitle"`
		SessionID   string `json:"sessionId"`
	}{"custom-title", title, id}
	if err := enc.Encode(rec); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// appendTarget is a transcript opened for appending after the checks of
// openForAppend.
type appendTarget struct {
	f  *os.File
	st os.FileInfo
}

// openForAppend opens path for appending. The file must be a regular, singly
// linked file resolving inside one of roots, and the opened file must be the
// one that was checked.
func openForAppend(roots []string, path string) (*appendTarget, error) {
	if err := regularFileInside(roots, path, true); err != nil {
		return nil, fmt.Errorf("refusing to rename: %w", err)
	}
	checked, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	f, err := safeio.OpenRegularFile(path, os.O_RDWR|os.O_APPEND)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !os.SameFile(checked, st) {
		f.Close()
		return nil, errors.New("refusing to rename: the transcript changed while it was being opened")
	}
	return &appendTarget{f: f, st: st}, nil
}

// write appends one newline-terminated line, first terminating the previous
// line when the file does not end with a newline.
func (a *appendTarget) write(line []byte) error {
	out := line
	if size := a.size(); size > 0 {
		last := make([]byte, 1)
		if _, err := a.f.ReadAt(last, size-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			out = append([]byte{'\n'}, line...)
		}
	}
	_, err := a.f.Write(out)
	return err
}

func (a *appendTarget) size() int64 {
	if st, err := a.f.Stat(); err == nil {
		return st.Size()
	}
	return a.st.Size()
}

// close closes the file; it may be called more than once.
func (a *appendTarget) close() error {
	if a.f == nil {
		return nil
	}
	err := a.f.Close()
	a.f = nil
	return err
}

// beforeTitleRename, when set, runs after the replacement title file was
// written and right before the identity check; tests use it to swap the file
// at that point.
var beforeTitleRename func()

// titleRewrite is the replacement of customTitle in a JSON object file: the
// new content waits in a uniquely named temporary file next to the original,
// whose bytes are kept so the replacement can be undone.
type titleRewrite struct {
	path string
	tmp  string
	read os.FileInfo
	orig []byte
}

// prepareTitleRewrite reads the title file through safeio.OpenRegular and
// writes the content with the new customTitle, its other fields kept, to the
// temporary file. Nothing visible changes until commit.
func prepareTitleRewrite(path, title string) (*titleRewrite, error) {
	f, err := safeio.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	read, err := f.Stat()
	if err != nil {
		return nil, err
	}
	b, err := safeio.ReadAllLimited(f, maxSmallJSON)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &fields); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	raw, _ := json.Marshal(title)
	fields["customTitle"] = raw
	out, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	_, werr := tmp.Write(append(out, '\n'))
	if err := errors.Join(werr, tmp.Close(), os.Chmod(name, read.Mode().Perm())); err != nil {
		os.Remove(name)
		return nil, err
	}
	return &titleRewrite{path: path, tmp: name, read: read, orig: b}, nil
}

// commit renames the temporary file over the title file, only when the name
// still holds the file that was read.
func (t *titleRewrite) commit() error {
	if beforeTitleRename != nil {
		beforeTitleRename()
	}
	now, err := os.Lstat(t.path)
	if err != nil || !now.Mode().IsRegular() || !os.SameFile(t.read, now) {
		return fmt.Errorf("%s changed while it was being rewritten; left unchanged", filepath.Base(t.path))
	}
	if err := os.Rename(t.tmp, t.path); err != nil {
		return err
	}
	t.tmp = ""
	return nil
}

// rollback puts the original content back through a temporary file and an
// atomic rename.
func (t *titleRewrite) rollback() error {
	tmp, err := os.CreateTemp(filepath.Dir(t.path), filepath.Base(t.path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(t.orig)
	if err := errors.Join(werr, tmp.Close(), os.Chmod(name, t.read.Mode().Perm())); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, t.path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// discard removes the temporary file when commit did not consume it.
func (t *titleRewrite) discard() {
	if t.tmp != "" {
		os.Remove(t.tmp)
	}
}
