package secrets

import (
	"os"
	"runtime"
)

// permIs reports whether mode has the permission bits want. Windows keeps
// only a read-only flag, which Go reports as 0444 or 0666, so there only
// writability is compared.
func permIs(mode os.FileMode, want os.FileMode) bool {
	if runtime.GOOS == "windows" {
		return mode.Perm()&0o200 == want&0o200
	}
	return mode.Perm() == want
}
