//go:build windows

package secrets

import "testing"

type fsizeLimit struct{}

func limitFileSize(t *testing.T, max uint64) *fsizeLimit {
	t.Skip("no file size limit on Windows")
	return nil
}

func (l *fsizeLimit) apply() {}
func (l *fsizeLimit) undo()  {}
