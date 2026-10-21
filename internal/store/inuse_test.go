package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Regression tests for ways to delete or overwrite data that is still in use.

const (
	rgLive = "7e2ef667-5959-4d5c-9539-b953292fec40" // live session, after /clear
	rgLead = "1955e2fb-09e6-4539-af60-4068526b014e" // id before /clear, names the team
)

func rgWrite(t *testing.T, p, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rgAge(root string, d time.Duration) {
	old := time.Now().Add(-d)
	filepath.Walk(root, func(p string, _ os.FileInfo, _ error) error { return os.Chtimes(p, old, old) })
}

func rgTranscript(t *testing.T, dir, proj, id, extra string) string {
	p := filepath.Join(dir, "projects", proj, id+".jsonl")
	rgWrite(t, p, `{"type":"user","sessionId":"`+id+`","message":{"role":"user","content":"hi"}}`+"\n"+extra)
	return p
}

func rgLiveFile(t *testing.T, dir, id string, startedAt time.Time) {
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": id, "startedAt": startedAt.UnixMilli()})
	rgWrite(t, filepath.Join(dir, "sessions", strconv.Itoa(os.Getpid())+".json"), string(b))
}

// teamTree builds a team and task list named after rgLead's prefix.
func teamTree(t *testing.T, dir string) (team, tasks string) {
	team = filepath.Join(dir, "teams", "session-1955e2fb")
	rgWrite(t, filepath.Join(team, "config.json"), `{"leadSessionId":"`+rgLead+`"}`)
	tasks = filepath.Join(dir, "tasks", "session-1955e2fb")
	rgWrite(t, filepath.Join(tasks, "1.json"), `{}`)
	rgAge(team, 2*time.Hour)
	rgAge(tasks, 2*time.Hour)
	return team, tasks
}

func TestTeamRefsIn(t *testing.T) {
	cases := map[string][]string{
		`{"team_name":"session-1955e2fb"}`:                          {"1955e2fb"},
		`{"teammate_id":"lead@session-68ab25e9"}`:                   {"68ab25e9"},
		`{"x":"{\"team_name\": \"session-0a0b0c0d\"}"}`:             {"0a0b0c0d"},
		`{"text":"see teams/session-1955e2fb/config.json"}`:         nil,
		`{"team_name":"session-1955e2fbX"}`:                         {"1955e2fb"},
		`{"team_name":"session-1955e2fb0"}`:                         nil,
		`{"team_name":"session-1955E2FB"}`:                          nil,
		`{"a":"x@session-1234567"}`:                                 nil,
		`{"a":"a@session-11111111","team_name":"session-22222222"}`: {"11111111", "22222222"},
	}
	for line, want := range cases {
		var got []string
		teamRefsIn([]byte(line), func(p string) { got = append(got, p) })
		if len(got) != len(want) {
			t.Errorf("%s: got %v, want %v", line, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", line, got, want)
			}
		}
	}
}

// After /clear the live process works under a new id but keeps the team and
// task list of its former id; the orphan scan must not offer them.
func TestOrphansKeepTeamOfLiveSessionAfterClear(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-p", rgLive, "")
	rgLiveFile(t, dir, rgLive, time.Now().Add(-3*time.Hour))
	team, tasks := teamTree(t, dir)
	list, err := ScanOrphans(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("orphans = %v", rels(t, dir, list))
	}
	// even a stale list from before is refused at delete time
	stale := []Orphan{{Kind: OrphanTeams, Path: team, Name: filepath.Base(team)}, {Kind: OrphanTasks, Path: tasks, Name: filepath.Base(tasks)}}
	DeleteOrphansResult(t.Context(), dir, stale)
	for _, p := range []string{team, tasks} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed", filepath.Base(p))
		}
	}
}

// A team untouched since before every running process started, and not
// referenced by any transcript, is still an orphan.
func TestOrphanTeamOlderThanEveryProcess(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-p", rgLive, "")
	rgLiveFile(t, dir, rgLive, time.Now().Add(-time.Hour))
	teamTree(t, dir)
	list, err := ScanOrphans(dir)
	if err != nil || len(list) != 2 {
		t.Fatalf("orphans = %v, err %v", rels(t, dir, list), err)
	}
}

// A transcript referencing a team keeps it even when no process runs.
func TestOrphansKeepTeamReferencedByTranscript(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-p", rgLive, `{"type":"assistant","team_name":"session-1955e2fb"}`+"\n")
	teamTree(t, dir)
	list, err := ScanOrphans(dir)
	if err != nil || len(list) != 0 {
		t.Fatalf("orphans = %v, err %v", rels(t, dir, list), err)
	}
}

// Deleting the session from before /clear leaves the team and tasks the live
// process still uses.
func TestDeletePredecessorKeepsLiveTeam(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-p", rgLead, "")
	rgTranscript(t, dir, "-p", rgLive, "")
	rgLiveFile(t, dir, rgLive, time.Now().Add(-3*time.Hour))
	team, tasks := teamTree(t, dir)
	rgAge(filepath.Join(dir, "projects"), 2*time.Hour)
	all, _ := Scan(Options{ClaudeDir: dir})
	var old Session
	for _, s := range all {
		if s.ID == rgLead {
			old = s
		}
	}
	plan, err := PlanDelete(dir, old, all)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.SharedKept || plan.OtherCopy {
		t.Errorf("plan: SharedKept %v OtherCopy %v", plan.SharedKept, plan.OtherCopy)
	}
	if _, err := DeleteChecked(dir, plan); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{team, tasks} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed", filepath.Base(p))
		}
	}
	if _, err := os.Stat(old.JSONLPath); err == nil {
		t.Error("the transcript itself was kept")
	}
}

// Same, when the live session's transcript references the team and no
// process runs any more.
func TestDeleteKeepsTeamReferencedElsewhere(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-p", rgLead, "")
	rgTranscript(t, dir, "-p", rgLive, `{"type":"assistant","teammate_id":"x@session-1955e2fb"}`+"\n")
	team, _ := teamTree(t, dir)
	all, _ := Scan(Options{ClaudeDir: dir})
	for _, s := range all {
		if s.ID != rgLead {
			continue
		}
		plan, err := PlanDelete(dir, s, all)
		if err != nil {
			t.Fatal(err)
		}
		if err := Delete(dir, plan); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(team); err != nil {
		t.Error("team referenced by another transcript removed")
	}
}

// A project directory link whose target is gone hides sessions: nothing is
// an orphan and shared data is kept.
func TestDanglingProjectLinkIsNotEmpty(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-b", "bbbbbbbb-0000-4000-8000-000000000001", "")
	if err := os.Symlink(filepath.Join(t.TempDir(), "unmounted"), filepath.Join(dir, "projects", "-a")); err != nil {
		t.Skip(err)
	}
	rgWrite(t, filepath.Join(dir, "file-history", "aaaaaaaa-0000-4000-8000-000000000001", "f@v1"), "backup")
	rgAge(filepath.Join(dir, "file-history"), 2*time.Hour)
	if _, err := ScanOrphansInfo(dir); !errors.Is(err, ErrProjectsUnreadable) {
		t.Errorf("orphan scan err = %v", err)
	}
	r, err := ScanDetailed(Options{ClaudeDir: dir})
	if err != nil || r.Unreadable != 1 {
		t.Errorf("scan: unreadable %d, err %v", r.Unreadable, err)
	}
}

func TestDanglingProjectsRootIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(t.TempDir(), "unmounted"), filepath.Join(dir, "projects")); err != nil {
		t.Skip(err)
	}
	if _, err := ScanOrphansInfo(dir); err == nil {
		t.Error("orphan scan accepted a dangling projects/ link")
	}
	if _, err := Scan(Options{ClaudeDir: dir}); err == nil {
		t.Error("scan accepted a dangling projects/ link")
	}
}

// With no transcript at all, orphans are listed but never deleted.
func TestOrphanDeleteRefusedWithoutSessions(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "projects"), 0o755)
	fh := filepath.Join(dir, "file-history", "aaaaaaaa-0000-4000-8000-000000000001")
	rgWrite(t, filepath.Join(fh, "f@v1"), "backup")
	rgAge(filepath.Join(dir, "file-history"), 2*time.Hour)
	scan, err := ScanOrphansInfo(dir)
	if err != nil || !scan.NoSessions || len(scan.Orphans) != 1 {
		t.Fatalf("scan %+v err %v", scan, err)
	}
	r := DeleteOrphansResult(t.Context(), dir, scan.Orphans)
	if _, err := os.Stat(fh); err != nil || r.Err == nil {
		t.Errorf("deleted without sessions: %+v", r)
	}
}

// An orphan modified after the scan is kept.
func TestOrphanChangedSinceScanIsKept(t *testing.T) {
	dir := t.TempDir()
	rgTranscript(t, dir, "-p", "bbbbbbbb-0000-4000-8000-000000000001", "")
	fh := filepath.Join(dir, "file-history", "aaaaaaaa-0000-4000-8000-000000000001")
	rgWrite(t, filepath.Join(fh, "f@v1"), "backup")
	rgAge(filepath.Join(dir, "file-history"), 2*time.Hour)
	scan, _ := ScanOrphansInfo(dir)
	if len(scan.Orphans) != 1 {
		t.Fatalf("orphans %v", rels(t, dir, scan.Orphans))
	}
	rgWrite(t, filepath.Join(fh, "f@v2"), "new")
	DeleteOrphansResult(t.Context(), dir, scan.Orphans)
	if _, err := os.Stat(fh); err != nil {
		t.Error("an orphan written after the scan was removed")
	}
}

// A pid file of a running process that cannot be parsed makes every write
// refuse instead of treating its session as not live.
func TestUnreadablePidFileRefusesWrites(t *testing.T) {
	dir := t.TempDir()
	jl := rgTranscript(t, dir, "-p", rgLive, "")
	rgAge(filepath.Join(dir, "projects"), 2*time.Hour)
	all, _ := Scan(Options{ClaudeDir: dir})
	plan, err := PlanDelete(dir, all[0], all)
	if err != nil {
		t.Fatal(err)
	}
	rgWrite(t, filepath.Join(dir, "sessions", strconv.Itoa(os.Getpid())+".json"), `{"pid":`+strconv.Itoa(os.Getpid())+`,"sessionId":"`+rgLive)
	if _, err := LiveCheck(dir); !errors.Is(err, ErrLivenessUnknown) {
		t.Fatalf("LiveCheck err = %v", err)
	}
	if err := Rename(dir, all[0], "x"); !errors.Is(err, ErrLivenessUnknown) {
		t.Errorf("Rename err = %v", err)
	}
	if _, err := PlanDelete(dir, all[0], all); !errors.Is(err, ErrLivenessUnknown) {
		t.Errorf("PlanDelete err = %v", err)
	}
	if _, err := DeleteChecked(dir, plan); !errors.Is(err, ErrLivenessUnknown) {
		t.Errorf("DeleteChecked err = %v", err)
	}
	if _, err := os.Stat(jl); err != nil {
		t.Error("transcript removed")
	}
	if _, err := ScanOrphansInfo(dir); !errors.Is(err, ErrLivenessUnknown) {
		t.Errorf("orphan scan err = %v", err)
	}
	// the file of a pid that does not run is ignored
	os.Remove(filepath.Join(dir, "sessions", strconv.Itoa(os.Getpid())+".json"))
	rgWrite(t, filepath.Join(dir, "sessions", "999999999.json"), `{"pid":`)
	if _, err := LiveCheck(dir); err != nil {
		t.Errorf("dead pid file: %v", err)
	}
}

func TestUnreadableSessionsDirRefusesWrites(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs permission bits")
	}
	dir := t.TempDir()
	rgLiveFile(t, dir, rgLive, time.Now())
	sd := filepath.Join(dir, "sessions")
	os.Chmod(sd, 0o000)
	defer os.Chmod(sd, 0o755)
	if _, err := LiveCheck(dir); !errors.Is(err, ErrLivenessUnknown) {
		t.Errorf("err = %v", err)
	}
}

// isolateDomains keeps the proven pid domains of a test in memory only.
func isolateDomains(t *testing.T) {
	saved := domainsFile
	domainsFile = func() string { return "" }
	forgetDomains()
	t.Cleanup(func() { domainsFile = saved; forgetDomains() })
}

func pidRec(t *testing.T, dir string, pid int, id, domain string, startedAt time.Time) {
	m := map[string]any{"pid": pid, "sessionId": id, "pidDomain": domain}
	if !startedAt.IsZero() {
		m["startedAt"] = startedAt.UnixMilli()
	}
	b, _ := json.Marshal(m)
	rgWrite(t, filepath.Join(dir, "sessions", strconv.Itoa(pid)+".json"), string(b))
}

// A record of a domain nothing proves to be this machine counts as live, and
// is reported as unverifiable with its pid file.
func TestUnverifiableDomainIsLiveAndExplained(t *testing.T) {
	isolateDomains(t)
	dir := t.TempDir()
	pidRec(t, dir, 999999999, rgLive, "linux:otherhost:pid:[1]", time.Now())
	l := LiveState(dir)
	if !l.IDs[rgLive] || l.Unverified[rgLive] != "sessions/999999999.json" {
		t.Fatalf("live %v unverified %v", l.IDs, l.Unverified)
	}
	s := Session{ID: rgLive}
	l.ApplyLive(&s)
	if !s.Live || s.LiveFile == "" || !strings.Contains(LiveReason(s), "may be live") || !strings.Contains(LiveReason(s), "sessions/999999999.json") {
		t.Errorf("session %+v reason %q", s, LiveReason(s))
	}
	if r := LiveReason(Session{ID: "x", Live: true}); strings.Contains(r, "may be") {
		t.Errorf("verified reason %q", r)
	}
}

// A running process of this machine proves its domain: a dead pid of the
// same domain is then not live, also after the process ended (remembered).
func TestProvenDomainChecksPids(t *testing.T) {
	if _, ok := procCreated(os.Getpid()); !ok {
		t.Skip("process start unknown here")
	}
	isolateDomains(t)
	created, _ := procCreated(os.Getpid())
	dir := t.TempDir()
	dom := "linux:thishost:" + selfPIDNamespace()
	pidRec(t, dir, os.Getpid(), rgLive, dom, created.Add(2*time.Second))
	pidRec(t, dir, 999999999, rgLead, dom, time.Now().Add(-time.Hour))
	l := LiveState(dir)
	if !l.IDs[rgLive] || l.IDs[rgLead] || len(l.Unverified) != 0 {
		t.Fatalf("live %v unverified %v", l.IDs, l.Unverified)
	}
	os.Remove(filepath.Join(dir, "sessions", strconv.Itoa(os.Getpid())+".json"))
	if l := LiveState(dir); l.IDs[rgLead] {
		t.Errorf("a remembered domain's dead pid counts as live: %v", l.IDs)
	}
}

// A startedAt far from the process's real start (the pid was reused) does not
// prove the domain.
func TestReusedPidDoesNotProveDomain(t *testing.T) {
	if _, ok := procCreated(os.Getpid()); !ok {
		t.Skip("process start unknown here")
	}
	isolateDomains(t)
	dir := t.TempDir()
	created, _ := procCreated(os.Getpid())
	pidRec(t, dir, os.Getpid(), rgLive, "darwin:elsewhere:pid:[0]", created.Add(-48*time.Hour))
	if l := LiveState(dir); len(l.Unverified) != 1 {
		t.Errorf("unverified %v", l.Unverified)
	}
}

// A missing startedAt falls back to the process's own start, so Since is not
// the epoch for a process running here.
func TestSinceFallsBackToProcessStart(t *testing.T) {
	created, ok := procCreated(os.Getpid())
	if !ok {
		t.Skip("process start unknown here")
	}
	isolateDomains(t)
	dir := t.TempDir()
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": rgLive})
	rgWrite(t, filepath.Join(dir, "sessions", strconv.Itoa(os.Getpid())+".json"), string(b))
	l := LiveState(dir)
	if d := l.Since.Sub(created); d < -time.Second || d > time.Second {
		t.Errorf("Since %v, process created %v", l.Since, created)
	}
}

func TestStartedAtUnits(t *testing.T) {
	ms, _ := startedAt(1792360031386)
	s, _ := startedAt(1792360031)
	if !ms.Equal(s.Add(386 * time.Millisecond)) {
		t.Errorf("ms %v s %v", ms, s)
	}
	if _, ok := startedAt(0); ok {
		t.Error("zero accepted")
	}
	if _, ok := startedAt(time.Now().Add(time.Hour).UnixMilli()); ok {
		t.Error("future accepted")
	}
}

// Delete refuses a plan whose session was written after planning.
func TestDeleteRefusesChangeSincePlan(t *testing.T) {
	dir := t.TempDir()
	jl := rgTranscript(t, dir, "-p", rgLive, "")
	rgAge(filepath.Join(dir, "projects"), 2*time.Hour)
	all, _ := Scan(Options{ClaudeDir: dir})
	plan, err := PlanDelete(dir, all[0], all)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(jl, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"assistant"}` + "\n")
	f.Close()
	if _, err := DeleteChecked(dir, plan); !errors.Is(err, ErrChangedSincePlan) {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(jl); err != nil {
		t.Error("transcript removed")
	}
}

// projects/<name> linked outside, with a name of a top-level directory, does
// not make its target a deletable memory.
func TestMemoryPathThroughNestedTopLevelName(t *testing.T) {
	dir := t.TempDir()
	out := t.TempDir()
	rgWrite(t, filepath.Join(out, "memory", "notes.md"), "precious")
	os.MkdirAll(filepath.Join(dir, "projects"), 0o755)
	if err := os.Symlink(out, filepath.Join(dir, "projects", "tasks")); err != nil {
		t.Skip(err)
	}
	if err := CheckMemoryPath(dir, filepath.Join(dir, "projects", "tasks", "memory", "notes.md")); err == nil {
		t.Error("memory outside the Claude directory accepted")
	}
	rgWrite(t, filepath.Join(dir, "projects", "-p", "memory", "ok.md"), "x")
	if err := CheckMemoryPath(dir, filepath.Join(dir, "projects", "-p", "memory", "ok.md")); err != nil {
		t.Errorf("a regular memory file refused: %v", err)
	}
}

// The lock sweep never removes files through a linked project directory.
func TestSweepStaysInsideTheClaudeDirectory(t *testing.T) {
	dir := t.TempDir()
	out := t.TempDir()
	victim := filepath.Join(out, RedactTempPrefix+"user-file")
	rgWrite(t, victim, "x")
	inside := filepath.Join(dir, "projects", "-p", RedactTempPrefix+"1")
	rgWrite(t, inside, "x")
	if err := os.Symlink(out, filepath.Join(dir, "projects", "-ext")); err != nil {
		t.Skip(err)
	}
	l, err := TryLock(LockPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
	if _, err := os.Stat(victim); err != nil {
		t.Error("swept a file outside the Claude directory")
	}
	if _, err := os.Stat(inside); err == nil {
		t.Error("left a temporary inside the Claude directory")
	}
}

// Cwd, linked session ids and stub record types are stripped and masked at
// parse time, in the session and in the index cache.
func TestMetadataFieldsAreCleaned(t *testing.T) {
	dir := t.TempDir()
	key := "AKIA" + strings.Repeat("Q7", 8)
	cache := filepath.Join(t.TempDir(), "idx.json")
	id := "aaaaaaaa-0000-4000-8000-000000000001"
	stub := "aaaaaaaa-0000-4000-8000-000000000002"
	rgWrite(t, filepath.Join(dir, "projects", "-tmp-x", id+".jsonl"), strings.Join([]string{
		`{"type":"user","cwd":"/tmp/a  b\u001b]0;pwn\u0007 ` + key + `","message":{"role":"user","content":"hi"}}`,
		`{"type":"continued-in","continuedInSessionId":"zz\u001b[2J ` + key + `"}`,
		`{"type":"continued-in","continuedInSessionId":"` + stub + `"}`,
		`{"type":"fork-context-ref","parentSessionId":"yy\u001b[31m"}`,
	}, "\n")+"\n")
	rgWrite(t, filepath.Join(dir, "projects", "-tmp-x", stub+".jsonl"), `{"type":"x\u001b]52;c;QUJD\u0007 `+key+`"}`+"\n")
	list, err := Scan(Options{ClaudeDir: dir, CacheFile: cache})
	if err != nil || len(list) != 2 {
		t.Fatal(err, len(list))
	}
	for _, s := range list {
		for name, v := range map[string]string{"Cwd": s.Cwd, "LastCwd": s.LastCwd, "ContinuedIn": strings.Join(s.ContinuedIn, ","),
			"ForkOf": strings.Join(s.ForkOf, ","), "MetaTypes": strings.Join(s.MetaTypes, ",")} {
			if strings.ContainsAny(v, "\x1b\x07") || strings.Contains(v, key) {
				t.Errorf("%s.%s = %q", s.ID[:8], name, v)
			}
		}
		if s.ID == id {
			if len(s.ContinuedIn) != 1 || s.ContinuedIn[0] != stub || len(s.ForkOf) != 0 {
				t.Errorf("linked ids %v %v", s.ContinuedIn, s.ForkOf)
			}
			if !strings.HasPrefix(s.Cwd, "/tmp/a  b") {
				t.Errorf("cwd lost its spacing: %q", s.Cwd)
			}
		}
	}
	b, _ := os.ReadFile(cache)
	if strings.Contains(string(b), key) || strings.Contains(string(b), `\u001b`) {
		t.Error("the index cache holds a cleartext key or an escape")
	}
}

// Memory deletion leaves a project whose memory was written just now.
func TestMemoryDeleteRefusesRecentProject(t *testing.T) {
	saved := RecentWindow
	RecentWindow = time.Minute
	defer func() { RecentWindow = saved }()
	dir := t.TempDir()
	mem := filepath.Join(dir, "projects", "-p", "memory")
	rgWrite(t, filepath.Join(mem, "a.md"), "---\nname: a\n---\nbody\n")
	rgWrite(t, filepath.Join(mem, IndexFile), "- [a](a.md)\n")
	mems, err := ScanMemories(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	var pick []Memory
	for _, m := range mems {
		if !m.IsIndex {
			pick = append(pick, m)
		}
	}
	plan, err := PlanMemoryDelete(dir, pick)
	if err != nil {
		t.Fatal(err)
	}
	r := ApplyMemoryPlanResult(t.Context(), dir, plan)
	if r.Failed != 1 {
		t.Errorf("result %+v", r)
	}
	if _, err := os.Stat(filepath.Join(mem, "a.md")); err != nil {
		t.Error("recent memory removed")
	}
	rgAge(mem, time.Hour)
	if r := ApplyMemoryPlanResult(t.Context(), dir, plan); r.Failed != 0 {
		t.Errorf("after the window: %+v", r)
	}
}
