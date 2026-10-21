//go:build !linux && !darwin && !windows

package store

import "time"

// procCreated cannot read a process start on this platform.
func procCreated(int) (time.Time, bool) { return time.Time{}, false }
