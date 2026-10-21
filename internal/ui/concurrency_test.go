package ui

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"cc-resume/internal/store"
)

// probeState is the part of the model the tests wait on, copied out under a
// mutex after every update.
type probeState struct {
	mu                          sync.Mutex
	scanning, rescanning, redng bool
	scanned, redacted           bool
	seq                         int
	reports                     int
	cur                         string
	wake                        chan struct{}
}

// probe wraps the model so a test driving a real tea.Program can observe it.
type probe struct {
	m  Model
	st *probeState
}

func (p probe) Init() tea.Cmd { return p.m.Init() }

func (p probe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	nm, cmd := p.m.Update(msg)
	p.m = nm.(Model)
	st := p.st
	st.mu.Lock()
	st.scanning, st.rescanning, st.redng = p.m.sec.running, p.m.rescanning, p.m.redRun.running
	st.reports = len(p.m.sec.reports)
	st.seq++
	if !p.m.sec.running && p.m.sec.total > 0 && p.m.sec.done == p.m.sec.total {
		st.scanned = true
	}
	if r, ok := msg.(redactMsg); ok && r.final != nil {
		st.redacted = true
	}
	st.cur = ""
	if s := p.m.current(); s != nil {
		st.cur = s.ID
	}
	st.mu.Unlock()
	select {
	case st.wake <- struct{}{}:
	default:
	}
	return p, cmd
}

func (p probe) View() tea.View { return p.m.View() }

// liveProgram runs the model in a real tea.Program, so its commands run on
// their own goroutines as in production.
type liveProgram struct {
	t    *testing.T
	p    *tea.Program
	st   *probeState
	done chan error
	once sync.Once
}

func startLive(t *testing.T, m Model) *liveProgram {
	t.Helper()
	st := &probeState{wake: make(chan struct{}, 1)}
	p := tea.NewProgram(probe{m: m, st: st}, tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithWindowSize(140, 40), tea.WithoutSignals())
	lp := &liveProgram{t: t, p: p, st: st, done: make(chan error, 1)}
	go func() { _, err := p.Run(); lp.done <- err }()
	t.Cleanup(func() { lp.stop() })
	return lp
}

func (lp *liveProgram) key(keys ...string) {
	for _, k := range keys {
		lp.p.Send(keyMsg(k))
	}
}

func (lp *liveProgram) ctrlR() { lp.p.Send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}) }

// waitFor blocks until cond holds for the observed state; the deadline only
// guards against a hang.
func (lp *liveProgram) waitFor(what string, cond func(*probeState) bool) {
	lp.t.Helper()
	deadline := time.After(2 * time.Minute)
	for {
		lp.st.mu.Lock()
		ok := cond(lp.st)
		lp.st.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-lp.st.wake:
		case <-deadline:
			lp.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (lp *liveProgram) stop() { lp.once.Do(lp.quit) }

func (lp *liveProgram) quit() {
	lp.p.Send(tea.QuitMsg{})
	select {
	case err := <-lp.done:
		if err != nil {
			lp.t.Errorf("program: %v", err)
		}
	case <-time.After(30 * time.Second):
		lp.t.Error("program did not quit")
	}
}

func liveModel(t *testing.T, dir string, cfgMod func(*Config)) Model {
	t.Helper()
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{ClaudeDir: dir, CacheFile: filepath.Join(t.TempDir(), "index.json"), Dark: true, Cwd: "/tmp/demo", StaticCursor: true, NoAnim: true,
		Now:     func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) },
		Secrets: true, SecretsCache: filepath.Join(t.TempDir(), "secrets.json")}
	if cfgMod != nil {
		cfgMod(&cfg)
	}
	return New(cfg, sessions)
}

// A rescan (ctrl+r) while the background secret scan runs, with the list
// moving underneath, must end with a finished scan and consistent state.
func TestRescanDuringSecretScan(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	writeSecretSession(t, dir, newSecretValues())
	lp := startLive(t, liveModel(t, dir, nil))
	for range 5 {
		lp.ctrlR()
		lp.key("j", "k", "down", "g")
	}
	lp.waitFor("the rescans and the secret scan to finish", func(s *probeState) bool {
		return s.scanned && !s.scanning && !s.rescanning && s.reports > 0
	})
	lp.stop()
}

// Redaction runs on its own goroutine and reports progress while the user
// keeps navigating; the files end up redacted and the app responsive.
func TestRedactionProgressWhileNavigating(t *testing.T) {
	t.Parallel()
	_, v, _, dir := newRedactHarness(t, nil)
	lp := startLive(t, liveModel(t, dir, nil))
	lp.waitFor("the secret scan", func(s *probeState) bool { return s.scanned && !s.scanning })
	lp.step("g")
	for i := 0; i < 10 && !lp.on(secretSession); i++ {
		lp.step("j")
	}
	if !lp.on(secretSession) {
		t.Fatal("cannot reach the secret session")
	}
	lp.key("x", "y")
	for range 30 {
		lp.key("down", "up", "pgdown", "pgup", "tab", "tab")
	}
	lp.waitFor("the redaction", func(s *probeState) bool { return s.redacted && !s.redng })
	lp.stop()
	transcript := filepath.Join(dir, "projects", "-tmp-demo", secretSession+".jsonl")
	if b, err := os.ReadFile(transcript); err != nil || len(b) == 0 || fileHas(t, transcript, v.aws) {
		t.Errorf("transcript not redacted: err %v", err)
	}
}

// step sends one key and waits until the model has processed an update after
// it.
func (lp *liveProgram) step(k string) {
	lp.t.Helper()
	lp.st.mu.Lock()
	before := lp.st.seq
	lp.st.mu.Unlock()
	lp.key(k)
	lp.waitFor("the key to be handled", func(s *probeState) bool { return s.seq > before })
}

func (lp *liveProgram) on(id string) bool {
	lp.st.mu.Lock()
	defer lp.st.mu.Unlock()
	return lp.st.cur == id
}
