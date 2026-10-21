package ui

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strings"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// badIDMessage is the refusal for a session whose id is not a plain identifier,
// which is never put on a command line.
const badIDMessage = "refusing to resume: the session id has unusual characters"

// ClipRunner runs an external clipboard tool with text on its standard input.
type ClipRunner func(name, stdin string, args ...string) error

func defaultClipRunner(name, stdin string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	return cmd.Run()
}

// clipTool is a system clipboard tool: needEnv names the environment variable
// that must be set for it to work, and each element of runs is the argument
// list of one invocation (the clipboard, then the X11 or Wayland primary
// selection when the platform has one).
type clipTool struct {
	name    string
	needEnv string
	runs    [][]string
}

// windowsSetClipboard makes PowerShell read UTF-8 from stdin, which clip.exe
// cannot do: it expects the console code page.
const windowsSetClipboard = "[Console]::InputEncoding=[Text.Encoding]::UTF8; Set-Clipboard -Value ([Console]::In.ReadToEnd())"

// clipTools lists the clipboard tools of an operating system in the order they
// are tried; the first one found in PATH is used.
func clipTools(goos string) []clipTool {
	switch goos {
	case "darwin":
		return []clipTool{{"pbcopy", "", [][]string{nil}}}
	case "windows":
		return []clipTool{
			{"powershell", "", [][]string{{"-NoProfile", "-Command", windowsSetClipboard}}},
			{"clip", "", [][]string{nil}},
		}
	}
	return []clipTool{
		{"wl-copy", "WAYLAND_DISPLAY", [][]string{nil, {"--primary"}}},
		{"xclip", "DISPLAY", [][]string{{"-selection", "clipboard"}, {"-selection", "primary"}}},
		{"xsel", "DISPLAY", [][]string{{"--clipboard", "--input"}, {"--primary", "--input"}}},
	}
}

func (m *Model) goos() string {
	if m.cfg.GOOS != "" {
		return m.cfg.GOOS
	}
	return runtime.GOOS
}

// clipErrMsg reports that the external clipboard tool failed.
type clipErrMsg struct{ err error }

// findClipTool returns the first clipboard tool of the platform that is in
// PATH and has the environment it needs.
func (m *Model) findClipTool() (clipTool, bool) {
	for _, t := range clipTools(m.goos()) {
		if t.needEnv != "" && m.getenv(t.needEnv) == "" {
			continue
		}
		if _, err := m.lookPath(t.name); err == nil {
			return t, true
		}
	}
	return clipTool{}, false
}

// copyToClipboard sends text to the terminal as an OSC 52 sequence, which
// carries no acknowledgement, and to the system clipboard (and the primary
// selection where there is one) through the platform tool. The message is green
// when a tool took the text and yellow when only the unconfirmable OSC 52
// sequence was sent.
func (m *Model) copyToClipboard(text, okMsg string) tea.Cmd {
	cmds := []tea.Cmd{tea.SetClipboard(text)}
	tool, found := m.findClipTool()
	if !found {
		m.info("copied via terminal (OSC 52); paste to check")
		return tea.Batch(cmds...)
	}
	m.ok(okMsg)
	run := m.cfg.ClipRun
	if run == nil {
		run = defaultClipRunner
	}
	return tea.Batch(append(cmds, func() tea.Msg {
		var first error
		for _, args := range tool.runs {
			if err := run(tool.name, text, args...); err != nil && first == nil {
				first = err
			}
		}
		if first != nil {
			return clipErrMsg{first}
		}
		return nil
	})...)
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellQuote quotes s for a POSIX shell, leaving plain words as they are.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// psQuoteDoubling holds every character PowerShell reads as a single quote:
// the ASCII one and the typographic ones U+2018 to U+201B.
var psQuoteDoubling = strings.NewReplacer("'", "''", "\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019", "\u201a", "\u201a\u201a", "\u201b", "\u201b\u201b")

// psQuote quotes s as a PowerShell single-quoted string, where each quote
// character is written twice.
func psQuote(s string) string { return "'" + psQuoteDoubling.Replace(s) + "'" }

// resumeCommand is the command that resumes s in its directory, written for
// PowerShell (the Windows Terminal default) on Windows and for a POSIX shell
// elsewhere. A non-empty bin replaces the plain `claude` word and is quoted
// for that shell.
func resumeCommand(s *store.Session, goos, bin string) string {
	windows := goos == "windows"
	run := "claude"
	switch {
	case bin == "":
	case windows:
		run = "& " + psQuote(bin)
	default:
		run = shellQuote(bin)
	}
	id := s.ID
	if !shellSafe.MatchString(id) {
		id = shellQuote(id)
		if windows {
			id = psQuote(s.ID)
		}
	}
	cmd := run + " --resume " + id
	switch {
	case s.Cwd == "":
	case windows:
		cmd = "Set-Location -LiteralPath " + psQuote(s.Cwd) + "; " + cmd
	default:
		cmd = "cd " + shellQuote(s.Cwd) + " && " + cmd
	}
	return cmd
}

// configuredClaudeBin is the claude path named by --claude-bin or $CLAUDE_BIN,
// resolved the way a resume resolves it when that works, or empty when none is
// configured.
func (m *Model) configuredClaudeBin() string {
	path := m.cfg.ClaudeBin
	if path == "" {
		path = m.getenv(claudeBinEnv)
	}
	if path == "" {
		return ""
	}
	if bin, ok := resolveExecutable(m.goos(), path, m.getenv("PATHEXT")); ok {
		return bin
	}
	return path
}

// copyCurrent copies the resume command of the session under the cursor on
// Sessions, or the file path of the memory or orphan on the other tabs.
func (m Model) copyCurrent() (tea.Model, tea.Cmd) {
	var text, what string
	switch m.tab {
	case tabMemories:
		if e := m.memCurrent(); e != nil && e.Path != "" {
			text, what = e.Path, "copied path"
		}
	case tabOrphans:
		if o := m.orphCurrent(); o != nil {
			text, what = o.Path, "copied path"
		}
	default:
		if s := m.current(); s != nil {
			if !store.ValidSessionID(s.ID) {
				m.fail(badIDMessage)
				return m, nil
			}
			text, what = resumeCommand(s, m.goos(), m.configuredClaudeBin()), "copied resume command"
		}
	}
	if text == "" {
		m.info("nothing to copy")
		return m, nil
	}
	cmd := m.copyToClipboard(text, what)
	return m, cmd
}

// clipFailed shows the failure of the external clipboard tool.
func (m Model) clipFailed(msg clipErrMsg) (tea.Model, tea.Cmd) {
	m.fail(fmt.Sprintf("copy failed: %v", msg.err))
	return m, nil
}
