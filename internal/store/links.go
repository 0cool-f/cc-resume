package store

import "cc-resume/internal/safeio"

// fileID identifies one file on one device; every hard link of it shares it.
type fileID = safeio.ID

// linkCount is the number of hard links of the file at path, or 1 when it
// cannot be determined.
func linkCount(path string) uint64 {
	_, n, ok := safeio.LstatIdentity(path)
	if !ok {
		return 1
	}
	return n
}

// fileIdentity is the identity of the file at path, which every hard link of
// it shares; ok is false when it cannot be determined.
func fileIdentity(path string) (id fileID, ok bool) {
	id, _, ok = safeio.LstatIdentity(path)
	return id, ok
}
