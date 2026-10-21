// Package safeio opens files for reading or writing only when they are
// regular files, so a symlink, a FIFO or a device never gets followed or
// waited on, and reports the identity of an opened file.
package safeio

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// ID identifies one file on one device; every hard link of a file shares it.
type ID struct{ Dev, Ino uint64 }

// Errors returned by OpenRegular.
var (
	// ErrNotRegular means the path is a symlink, a FIFO, a device or a directory.
	ErrNotRegular = errors.New("not a regular file")
	// ErrChanged means the file at the path was replaced while it was opened.
	ErrChanged = errors.New("changed since planning")
)

// OpenRegular opens path read-only after checking, with Lstat, that it is a
// regular file; the open itself refuses symlinks and never blocks on a FIFO,
// and the opened file must be the one Lstat saw.
func OpenRegular(path string) (*os.File, error) { return OpenRegularFile(path, os.O_RDONLY) }

// OpenRegularFile is OpenRegular with the given open flags (os.O_RDWR,
// os.O_APPEND, ...).
func OpenRegularFile(path string, flag int) (*os.File, error) {
	lst, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !lst.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), ErrNotRegular)
	}
	f, err := os.OpenFile(path, flag|noFollowFlags, 0)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), ErrNotRegular)
	}
	if !os.SameFile(lst, st) {
		f.Close()
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), ErrChanged)
	}
	return f, nil
}

// IsRegular reports whether path is a regular file, not a symlink.
func IsRegular(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

// StatRegular is Lstat that fails with ErrNotRegular unless path is a regular
// file.
func StatRegular(path string) (os.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), ErrNotRegular)
	}
	return st, nil
}

// ErrTooLarge means a file is larger than the limit given to ReadRegularLimited.
var ErrTooLarge = errors.New("file too large")

// ReadRegularLimited reads a whole regular file, opened with OpenRegular, and
// fails with ErrTooLarge when it holds more than max bytes, so a device or a
// huge file never exhausts memory. Every read of a file under the Claude
// directory goes through it or through OpenRegular.
func ReadRegularLimited(path string, max int64) ([]byte, error) {
	f, err := OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := ReadAllLimited(f, max)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return b, nil
}

// ReadAllLimited reads r to the end and fails with ErrTooLarge when it holds
// more than max bytes.
func ReadAllLimited(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, ErrTooLarge
	}
	return b, nil
}
