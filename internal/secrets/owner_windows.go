//go:build windows

package secrets

import "os"

// keepOwner does nothing on Windows, where ownership is an ACL matter.
func keepOwner(string, os.FileInfo) {}
