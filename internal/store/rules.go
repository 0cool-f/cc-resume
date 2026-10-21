package store

import "time"

// Rule is a set of combinable selection criteria; a session matches when it
// satisfies every enabled one, and a rule with none enabled matches nothing.
type Rule struct {
	Empty      bool // no real user prompt; includes stubs
	Continued  bool // superseded: a continued-in target exists
	Older      bool
	OlderDays  int // last activity more than this many days ago
	Fewer      bool
	FewerMsgs  int // fewer than this many messages
	InProject  bool
	Project    string // ProjectKey the session must belong to
	Larger     bool
	LargerMiB  int  // more than this many MiB on disk
	HasSecrets bool // the secret scan found at least one value
}

// Enabled reports whether at least one criterion is on.
func (r Rule) Enabled() bool {
	return r.Empty || r.Continued || r.Older || r.Fewer || r.InProject || r.Larger || r.HasSecrets
}

// RuleResult is the outcome of applying a rule to a session list.
type RuleResult struct {
	IDs   []string // matching sessions that are not live
	Bytes int64    // disk size of IDs
	Live  int      // matching sessions skipped because they are live
}

// ProjectKey identifies the project of a session: its working directory, or
// the projects/ directory name when the transcript records none.
func ProjectKey(s Session) string {
	if s.Cwd != "" {
		return s.Cwd
	}
	return s.ProjectDir
}

// Matches reports whether s satisfies r at time now, ignoring liveness.
func (r Rule) Matches(s Session, now time.Time) bool {
	if !r.Enabled() {
		return false
	}
	if r.Empty && s.Prompts != 0 {
		return false
	}
	if r.Continued && !s.Continued {
		return false
	}
	if r.Older && now.Sub(s.LastActive) <= time.Duration(r.OlderDays)*24*time.Hour {
		return false
	}
	if r.Fewer && s.Messages >= r.FewerMsgs {
		return false
	}
	if r.InProject && ProjectKey(s) != r.Project {
		return false
	}
	if r.Larger && s.Bytes <= int64(r.LargerMiB)<<20 {
		return false
	}
	if r.HasSecrets && s.Secrets == 0 {
		return false
	}
	return true
}

// ApplyRule returns the sessions matching r; live sessions are counted but
// never listed.
func ApplyRule(sessions []Session, r Rule, now time.Time) RuleResult {
	var res RuleResult
	for _, s := range sessions {
		if !r.Matches(s, now) {
			continue
		}
		if s.Live {
			res.Live++
			continue
		}
		res.IDs = append(res.IDs, s.ID)
		res.Bytes += s.Bytes
	}
	return res
}
