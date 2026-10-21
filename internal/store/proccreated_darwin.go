//go:build darwin

package store

import (
	"time"

	"golang.org/x/sys/unix"
)

// procCreated is the start of process pid from the kernel's process table.
func procCreated(pid int) (time.Time, bool) {
	if !pidInRange(pid) {
		return time.Time{}, false
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp == nil || kp.Proc.P_pid != int32(pid) { //nolint:gosec // pidInRange holds
		return time.Time{}, false
	}
	tv := kp.Proc.P_starttime
	return time.Unix(tv.Sec, int64(tv.Usec)*1000), true
}
