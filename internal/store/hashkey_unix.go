//go:build !windows

package store

import (
	"os"
	"syscall"
)

// keyFileTrusted reports whether the key file belongs to the current user and
// is not accessible to anyone else.
func keyFileTrusted(st os.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && st.Mode().Perm()&0o077 == 0 && int(sys.Uid) == os.Geteuid()
}
