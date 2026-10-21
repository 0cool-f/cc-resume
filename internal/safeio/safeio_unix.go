//go:build !windows

package safeio

import (
	"os"
	"syscall"
)

// noFollowFlags make the open refuse a symlink and return at once for a FIFO.
const noFollowFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func identityOf(st os.FileInfo) (id ID, nlink uint64, ok bool) {
	sys, isStat := st.Sys().(*syscall.Stat_t)
	if !isStat {
		return ID{}, 1, false
	}
	// On darwin Dev is an int32; its bit pattern, not its sign, identifies the
	// device, so the conversion only has to be the same everywhere.
	return ID{Dev: uint64(sys.Dev), Ino: uint64(sys.Ino)}, uint64(sys.Nlink), true //nolint:unconvert,gosec,nolintlint // see above; needed on darwin only
}

// Identity is the identity and the hard link count of an opened file; ok is
// false when they cannot be determined.
func Identity(f *os.File) (id ID, nlink uint64, ok bool) {
	st, err := f.Stat()
	if err != nil {
		return ID{}, 1, false
	}
	return identityOf(st)
}

// LstatIdentity is Identity for the file at path, a symlink not followed.
func LstatIdentity(path string) (id ID, nlink uint64, ok bool) {
	st, err := os.Lstat(path)
	if err != nil {
		return ID{}, 1, false
	}
	return identityOf(st)
}
