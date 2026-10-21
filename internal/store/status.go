package store

import (
	"os"
	"path/filepath"
	"sort"
)

// Status is the state marker of a session; Live wins over Stub, Stub over
// Empty and Empty over Continued.
type Status int

const (
	StatusNormal Status = iota
	StatusLive
	StatusEmpty     // no real user prompt
	StatusStub      // the jsonl holds metadata records only
	StatusContinued // superseded by a session that exists
	// StatusMaybeLive is a session treated as live because its pid file names
	// a process on another host or in a container, which cannot be checked
	// from here (Session.LiveFile).
	StatusMaybeLive
)

func (s Status) String() string {
	return [...]string{"", "live", "empty", "stub", "continued", "live?"}[s]
}

// Status returns the marker of s; it relies on Continued, which Scan sets
// through MarkContinued.
func (s Session) Status() Status {
	switch {
	case s.Live && s.LiveFile != "":
		return StatusMaybeLive
	case s.Live:
		return StatusLive
	case s.Stub:
		return StatusStub
	case s.Prompts == 0:
		return StatusEmpty
	case s.Continued:
		return StatusContinued
	}
	return StatusNormal
}

// MarkContinued sets Continued on every session that has a continued-in
// record whose target is in the list.
func MarkContinued(all []Session) {
	ids := make(map[string]bool, len(all))
	for _, s := range all {
		ids[s.ID] = true
	}
	for i := range all {
		all[i].Continued = false
		for _, id := range all[i].ContinuedIn {
			if id != all[i].ID && ids[id] {
				all[i].Continued = true
				break
			}
		}
	}
}

// SizePart is one contributor to the disk size of a session.
type SizePart struct {
	Label string
	Bytes int64
}

// SizeBreakdown splits the size of s (all, the full session list, decides
// tasks/teams ownership) into the jsonl, each entry of the session directory
// and every other owned directory, largest first; empty parts are left out.
func SizeBreakdown(claudeDir string, s Session, all []Session) []SizePart {
	var parts []SizePart
	add := func(label string, n int64) {
		if n > 0 {
			parts = append(parts, SizePart{label, n})
		}
	}
	sessDir := filepath.Join(claudeDir, "projects", s.ProjectDir, s.ID)
	for _, p := range ownedPaths(claudeDir, s, newIDIndex(claudeDir, all).ownership(s)) {
		switch p {
		case filepath.Join(claudeDir, "projects", s.ProjectDir, s.ID+".jsonl"):
			add("jsonl", pathSize(p))
		case sessDir:
			entries, _ := os.ReadDir(sessDir)
			for _, e := range entries {
				add(e.Name(), pathSize(filepath.Join(sessDir, e.Name())))
			}
		default:
			add(filepath.Base(filepath.Dir(p)), pathSize(p))
		}
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].Bytes > parts[j].Bytes })
	return parts
}
