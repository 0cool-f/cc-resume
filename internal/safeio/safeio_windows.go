//go:build windows

package safeio

import (
	"os"
	"syscall"
)

// noFollowFlags is zero: OpenRegular refuses reparse points through the Lstat
// mode, which is not regular for a symlink or a junction.
const noFollowFlags = 0

// Identity is the identity and the hard link count of an opened file; ok is
// false when they cannot be determined.
func Identity(f *os.File) (id ID, nlink uint64, ok bool) {
	var info syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info) != nil {
		return ID{}, 1, false
	}
	return ID{Dev: uint64(info.VolumeSerialNumber), Ino: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}, uint64(info.NumberOfLinks), true
}

// LstatIdentity is Identity for the file at path; a path that is not a
// regular file gives ok false.
func LstatIdentity(path string) (id ID, nlink uint64, ok bool) {
	if !IsRegular(path) {
		return ID{}, 1, false
	}
	f, err := os.Open(path)
	if err != nil {
		return ID{}, 1, false
	}
	defer f.Close()
	return Identity(f)
}
