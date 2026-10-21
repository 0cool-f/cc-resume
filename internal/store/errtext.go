package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ShortErr is the text of err for a message to the user: every file system
// error that names a path ("lstat /full/path: no such file or directory")
// becomes "<base name>: <short phrase>", and an error that joins several is
// written on one line.
func ShortErr(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	for _, e := range pathErrors(err) {
		text = strings.Replace(text, e.full, e.short, 1)
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "\n", "; ")), " ")
}

type shortened struct{ full, short string }

// pathErrors collects the *fs.PathError and *os.LinkError values in the tree
// of err.
func pathErrors(err error) []shortened {
	var out []shortened
	var walk func(error)
	walk = func(e error) {
		switch v := e.(type) { //nolint:errorlint // walks the whole tree itself, so every node is matched unwrapped
		case nil:
			return
		case *fs.PathError:
			out = append(out, shortened{v.Error(), filepath.Base(v.Path) + ": " + phrase(v.Err)})
			return
		case *os.LinkError:
			out = append(out, shortened{v.Error(), filepath.Base(v.New) + ": " + phrase(v.Err)})
			return
		case interface{ Unwrap() []error }:
			for _, c := range v.Unwrap() {
				walk(c)
			}
		case interface{ Unwrap() error }:
			walk(v.Unwrap())
		}
	}
	walk(err)
	return out
}

// phrase is the short wording of an operating system error.
func phrase(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "file no longer exists"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, fs.ErrExist):
		return "already exists"
	}
	return err.Error()
}
