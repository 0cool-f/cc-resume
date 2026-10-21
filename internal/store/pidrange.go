package store

import "math"

// pidInRange reports whether pid can name a process on every supported
// system (a positive value that fits an int32, the narrowest pid type); a
// value out of range would wrap to another process's pid when converted.
func pidInRange(pid int) bool { return pid > 0 && pid <= math.MaxInt32 }
