package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ErrLivenessUnknown is returned by LiveCheck when a pid file of a running
// process or the sessions directory cannot be read, so a session may be live
// without cc-resume seeing it; writes are refused until it can be read.
var ErrLivenessUnknown = errors.New("cannot tell which sessions are live")

// Liveness is what the pid files under sessions/ say about running claude
// processes.
type Liveness struct {
	// IDs are the sessions whose process is running, or may be running where
	// cc-resume cannot check it (another host or pid namespace).
	IDs map[string]bool
	// Unverified maps the sessions of IDs whose process cannot be checked here
	// to their pid file: they count as live only because nothing proves they
	// are not, and the interface says so.
	Unverified map[string]string
	// Since is the earliest start of a running process; the zero time when none
	// runs. A process whose start is unknown makes it the Unix epoch.
	Since time.Time
	// Unknown names the pid files that could not be read while their pid is
	// running, or the sessions directory when it cannot be listed.
	Unknown []string
}

// Err is ErrLivenessUnknown naming what could not be read, or nil.
func (l Liveness) Err() error {
	if len(l.Unknown) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s unreadable; remove it if no claude process uses it", ErrLivenessUnknown, strings.Join(l.Unknown, ", "))
}

// InUse reports whether a running process may use data last modified at mt:
// it was modified after the earliest running process started. After /clear a
// process keeps using the tasks and teams entries of its former session id, so
// such an entry is never treated as unused while it is newer than that start.
func (l Liveness) InUse(mt time.Time) bool {
	return !l.Since.IsZero() && !mt.Before(l.Since)
}

// LiveReason is the sentence that explains why a write is refused for a live
// session: unverifiable records name their pid file, so the user can tell a
// stale file from another host's process.
func LiveReason(s Session) string {
	if s.LiveFile != "" {
		return "may be live: " + s.LiveFile + " names a claude process on another host or in a container, which cannot be checked from here; remove that file if no claude uses this session"
	}
	return "is live in another claude process"
}

// ApplyLive sets Live and LiveFile of s from l.
func (l Liveness) ApplyLive(s *Session) {
	s.Live, s.LiveFile = l.IDs[s.ID], ""
	if s.Live {
		s.LiveFile = l.Unverified[s.ID]
	}
}

// LiveSessions returns the ids of sessions whose claude process is running;
// see LiveState. It is for display; writes use LiveCheck.
func LiveSessions(claudeDir string) map[string]bool { return LiveState(claudeDir).IDs }

// LiveCheck is LiveState for writes: it fails with ErrLivenessUnknown when the
// state could not be read completely.
func LiveCheck(claudeDir string) (Liveness, error) {
	l := LiveState(claudeDir)
	return l, l.Err()
}

type pidRecord struct {
	SessionID string          `json:"sessionId"`
	PID       int             `json:"pid"`
	ProcStart json.RawMessage `json:"procStart"`
	StartedAt int64           `json:"startedAt"`
	PIDDomain string          `json:"pidDomain"`
	file      string          // the pid file name, for messages
}

// startWindow is how far the startedAt of a record may lie from the start of
// the process with its pid for the record to prove that its pidDomain is the
// one of this machine (claude writes it a few seconds to minutes after start).
const startWindow = 10 * time.Minute

// LiveState reads claudeDir/sessions/<pid>.json. A record whose pidDomain is
// proven to be this machine's (some record of that domain names a running
// process whose start matches it) counts as running when its pid exists and,
// on Linux, its procStart matches. Any other record with a pidDomain cannot be
// checked here: it counts as running and its session is listed in Unverified.
// A file named after a running pid that cannot be read or parsed, and a
// sessions directory that cannot be listed, are reported in Unknown.
func LiveState(claudeDir string) Liveness {
	l := Liveness{IDs: map[string]bool{}, Unverified: map[string]string{}}
	dir := filepath.Join(claudeDir, "sessions")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			l.Unknown = append(l.Unknown, "sessions/")
		}
		return l
	}
	var recs []pidRecord
	for _, e := range ents {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		namePID, _ := strconv.Atoi(strings.TrimSuffix(name, ".json"))
		var v pidRecord
		b, err := readRegular(filepath.Join(dir, name), maxSmallJSON)
		if err != nil || json.Unmarshal(b, &v) != nil || v.SessionID == "" || v.PID <= 0 {
			if namePID > 0 && pidAlive(namePID) {
				l.Unknown = append(l.Unknown, "sessions/"+cleanLine(name))
			}
			continue
		}
		v.file = "sessions/" + cleanLine(name)
		recs = append(recs, v)
	}
	ours := map[string]bool{}
	known := knownDomains()
	for _, v := range recs {
		if v.PIDDomain == "" || ours[v.PIDDomain] || foreignNamespace(v.PIDDomain) {
			continue
		}
		if known[v.PIDDomain] || provesDomain(v) {
			ours[v.PIDDomain] = true
			rememberDomain(v.PIDDomain, known)
		}
	}
	verified := map[string]bool{}
	for _, v := range recs {
		running := false
		unverified := v.PIDDomain != "" && !ours[v.PIDDomain]
		switch {
		case unverified:
			running = true
		case pidAlive(v.PID):
			start := recordedStart(v)
			actual, ok := procStartOf(v.PID)
			running = start == "" || !ok || actual == start
		}
		if !running {
			continue
		}
		l.IDs[v.SessionID] = true
		if unverified {
			if _, seen := l.Unverified[v.SessionID]; !seen {
				l.Unverified[v.SessionID] = v.file
			}
		} else {
			verified[v.SessionID] = true
		}
		started := recordStart(v, !unverified)
		if l.Since.IsZero() || started.Before(l.Since) {
			l.Since = started
		}
	}
	for id := range verified {
		delete(l.Unverified, id)
	}
	return l
}

// provesDomain reports whether v's process runs here: its pid exists and its
// start matches the record (procStart exactly on Linux, else the process
// creation time within startWindow of startedAt).
func provesDomain(v pidRecord) bool {
	if !pidAlive(v.PID) {
		return false
	}
	if start := recordedStart(v); start != "" {
		if actual, ok := procStartOf(v.PID); ok {
			return actual == start
		}
	}
	created, ok := procCreated(v.PID)
	at, valid := startedAt(v.StartedAt)
	if !ok || !valid {
		return false
	}
	d := at.Sub(created)
	return d > -startWindow && d < startWindow
}

// startedAt reads a startedAt value: milliseconds since the epoch, or seconds
// for a value too small to be milliseconds; zero, negative and future values
// beyond ClockSkew are not valid.
func startedAt(v int64) (time.Time, bool) {
	var t time.Time
	switch {
	case v <= 0:
		return t, false
	case v < 1e11:
		t = time.Unix(v, 0)
	default:
		t = time.UnixMilli(v)
	}
	return t, !t.After(now().Add(ClockSkew))
}

// recordStart is the earliest known start of a running record's process: its
// startedAt and, when the process runs here, its creation time. With neither
// it is the Unix epoch, so every tasks and teams entry counts as in use.
func recordStart(v pidRecord, local bool) time.Time {
	start, ok := startedAt(v.StartedAt)
	if local {
		if created, cok := procCreated(v.PID); cok && (!ok || created.Before(start)) {
			start, ok = created, true
		}
	}
	if !ok {
		return time.Unix(0, 0)
	}
	return start
}

func recordedStart(v pidRecord) string {
	start := string(bytes.Trim(bytes.TrimSpace(v.ProcStart), `"`))
	if start == "null" {
		return ""
	}
	return start
}

// statStartTime returns field 22 (starttime) of the content of
// /proc/<pid>/stat. The command name in field 2 may hold spaces and
// parentheses, so fields are counted after its last ')'.
func statStartTime(stat string) (string, bool) {
	_, after, ok := strings.CutLast(stat, ")")
	if !ok {
		return "", false
	}
	// The fields after ')' are numbered from 3 (state), so starttime is index 19.
	fields := strings.Fields(after)
	if len(fields) < 20 {
		return "", false
	}
	return fields[19], true
}
