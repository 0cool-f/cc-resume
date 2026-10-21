package ui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// Runner starts an external command and waits for it.
type Runner func(name string, args ...string) error

func defaultRunner(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

// liveRefreshDelay is the wait before sessions/ is re-read after a resume
// window was opened; liveRefreshTries bounds the re-reads.
var liveRefreshDelay = 1500 * time.Millisecond

const liveRefreshTries = 3

// maxWindowName is the length cap of a tmux window name.
const maxWindowName = 24

type tmuxDoneMsg struct {
	id   string
	name string
	err  error
}

type liveMsg struct {
	id      string
	live    store.Liveness
	attempt int
}

func (m *Model) getenv(k string) string {
	if m.cfg.Getenv != nil {
		return m.cfg.Getenv(k)
	}
	return os.Getenv(k)
}

func (m *Model) lookPath(name string) (string, error) {
	if m.cfg.LookPath != nil {
		return m.cfg.LookPath(name)
	}
	return exec.LookPath(name)
}

func (m *Model) run(name string, args ...string) error {
	if m.cfg.Run != nil {
		return m.cfg.Run(name, args...)
	}
	return defaultRunner(name, args...)
}

// windowName is a short single-line tmux window name for a session title.
func windowName(title string) string {
	var b strings.Builder
	for _, r := range oneLine(title) {
		if r >= ' ' && r != 0x7f {
			b.WriteRune(r)
		}
	}
	r := []rune(b.String())
	if len(r) > maxWindowName {
		r = append(r[:maxWindowName-1], '…')
	}
	if len(r) == 0 {
		return "claude"
	}
	return string(r)
}

// tmuxArgs builds the arguments of `tmux new-window` that resumes a session
// in its working directory; the command is passed as separate arguments and the
// id was checked with store.ValidSessionID, so it holds no shell metacharacter.
func tmuxArgs(cwd, name, claude, id string) []string {
	return []string{"new-window", "-c", cwd, "-n", name, claude, "--resume", id}
}

// startTmux resumes the session under the cursor in a new tmux window and
// keeps the interface open.
func (m Model) startTmux() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() {
		return m, nil
	}
	s := m.current()
	if s == nil {
		return m, nil
	}
	if m.goos() == "windows" {
		m.info("tmux is not available on Windows; press ⏎ to resume here")
		return m, nil
	}
	if m.getenv("TMUX") == "" {
		m.fail("not inside tmux ($TMUX is not set); press ⏎ to resume here")
		return m, nil
	}
	if !store.ValidSessionID(s.ID) {
		m.fail(badIDMessage)
		return m, nil
	}
	if s.Live {
		m.fail(liveRefusal(*s, "resume"))
		return m, nil
	}
	if st, err := os.Stat(s.Cwd); err != nil || !st.IsDir() {
		m.fail("cannot resume: working directory no longer exists")
		return m, nil
	}
	claude, err := m.claudeBin()
	if err != nil {
		m.fail(err.Error())
		return m, nil
	}
	tmux, err := m.lookPath("tmux")
	if err != nil {
		m.fail("cannot resume: tmux not found in PATH")
		return m, nil
	}
	name := windowName(s.Title)
	args := tmuxArgs(s.Cwd, name, claude, s.ID)
	id := s.ID
	return m, func() tea.Msg {
		return tmuxDoneMsg{id: id, name: name, err: m.run(tmux, args...)}
	}
}

func (m Model) afterTmux(msg tmuxDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.fail("tmux failed: " + msg.err.Error())
		return m, nil
	}
	m.ok(fmt.Sprintf("opened tmux window %q", msg.name))
	return m, m.refreshLive(msg.id, 1)
}

// refreshLive re-reads sessions/ after a delay to mark a resumed session live.
func (m Model) refreshLive(id string, attempt int) tea.Cmd {
	dir := m.cfg.ClaudeDir
	return tick(liveRefreshDelay, func(time.Time) tea.Msg {
		return liveMsg{id: id, live: store.LiveState(dir), attempt: attempt}
	})
}

func (m Model) afterLive(msg liveMsg) (tea.Model, tea.Cmd) {
	for i := range m.all {
		msg.live.ApplyLive(&m.all[i])
	}
	if !msg.live.IDs[msg.id] && msg.attempt < liveRefreshTries {
		return m, m.refreshLive(msg.id, msg.attempt+1)
	}
	return m, nil
}
