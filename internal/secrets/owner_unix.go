//go:build !windows

package secrets

import (
	"os"
	"syscall"
)

// keepOwner gives name the owner and group of the file described by before,
// where the process is permitted to; a refusal is ignored.
func keepOwner(name string, before os.FileInfo) {
	if st, ok := before.Sys().(*syscall.Stat_t); ok {
		_ = os.Chown(name, int(st.Uid), int(st.Gid))
	}
}
