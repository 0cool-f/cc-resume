//go:build windows

package store

import "os"

// keyFileTrusted is always true on Windows, where access is an ACL matter.
func keyFileTrusted(os.FileInfo) bool { return true }
