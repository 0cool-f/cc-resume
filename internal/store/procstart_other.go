//go:build !linux

package store

// procStartOf cannot read a process start time: the format of procStart is
// only known on Linux, so elsewhere the creation time (procCreated) is used.
func procStartOf(int) (string, bool) { return "", false }

// selfPIDNamespace is unknown outside Linux.
func selfPIDNamespace() string { return "" }

// foreignNamespace cannot tell pid namespaces apart outside Linux.
func foreignNamespace(string) bool { return false }
