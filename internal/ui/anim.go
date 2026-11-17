package ui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Success flash: a green message is drawn in reverse video and eases back to
// plain green over flashFrames frames of flashFrameDur each.
const (
	flashFrames   = 6
	flashFrameDur = 170 * time.Millisecond
)

// progressCells is the width of the progress bar of the context bar.
const progressCells = 10

// flashMsg advances the success flash; gen drops the frames of a flash that
// a newer message replaced.
type flashMsg struct{ gen int }

// animState is the spinner shared by every background job and the success
// flash. tickOn is true while a spinner tick is in flight, so at most one
// tick chain exists and none is scheduled while no job runs.
type animState struct {
	spin   spinner.Model
	tickOn bool
	flash  flashState
}

// flashState is the current flash; want asks Update to start one and active
// says its frames are still running.
type flashState struct {
	gen, frame int
	want       bool
	active     bool
}

// redactRun is the background redaction: its progress channel and the files
// processed so far.
type redactRun struct {
	ch      chan redactMsg
	running bool
	done    int
	total   int
}

func newAnim(dark bool) animState {
	return animState{spin: spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(newPalette(dark).accent))}
}

// jobsRunning reports whether any background job is active: the secret scan,
// the full-text search, the loading of the memories, orphans and stats data,
// a redaction or a rescan.
func (m Model) jobsRunning() bool {
	return (m.secretsEnabled() && m.sec.running) || m.searching || m.mem.loading || m.orph.loading ||
		m.stats.loading || m.redRun.running || m.rescanning || m.job != nil || m.planning
}

// Update implements tea.Model: updateMsg plus the animation commands. The spinner tick starts
// when a job appears and stops by itself when none is left, and a success
// message starts its flash.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.updateMsg(msg)
	nm, ok := next.(Model)
	if !ok {
		return next, cmd
	}
	if nm.quitAfter && nm.job == nil && !nm.quit {
		nm.quit = true
		cmd = tea.Batch(cmd, tea.Quit)
	}
	if more := nm.animCmd(); more != nil {
		cmd = tea.Batch(cmd, more)
	}
	return nm, cmd
}

// animCmd returns the commands that start the spinner or a flash; it returns
// nothing when animations are off.
func (m *Model) animCmd() tea.Cmd {
	if m.cfg.NoAnim {
		m.anim.flash.want = false
		return nil
	}
	var cmds []tea.Cmd
	if !m.anim.tickOn && m.jobsRunning() {
		m.anim.tickOn = true
		cmds = append(cmds, m.anim.spin.Tick)
	}
	if f := &m.anim.flash; f.want {
		f.want, f.active, f.frame = false, true, 0
		f.gen++
		cmds = append(cmds, flashTick(f.gen))
	}
	return tea.Batch(cmds...)
}

func flashTick(gen int) tea.Cmd {
	return tick(flashFrameDur, func(time.Time) tea.Msg { return flashMsg{gen} })
}

// spinnerTick advances the spinner and schedules the next frame while a job
// runs; with no job it ends the tick chain.
func (m Model) spinnerTick(msg spinner.TickMsg) (tea.Model, tea.Cmd) {
	if m.cfg.NoAnim || !m.jobsRunning() {
		m.anim.tickOn = false
		return m, nil
	}
	var cmd tea.Cmd
	m.anim.spin, cmd = m.anim.spin.Update(msg)
	return m, cmd
}

// flashStep moves the flash to its next frame and ends it after the last.
func (m Model) flashStep(msg flashMsg) (tea.Model, tea.Cmd) {
	f := &m.anim.flash
	if !f.active || msg.gen != f.gen {
		return m, nil
	}
	f.frame++
	if f.frame >= flashFrames {
		f.active = false
		return m, nil
	}
	return m, flashTick(f.gen)
}

// flashStyle is the style of the green message at frame of the flash: reverse
// video first, then bold text easing from a peak color to the plain green.
func flashStyle(dark bool, frame int) lipgloss.Style {
	st := newPalette(dark).green
	if frame <= 0 {
		return st.Bold(true).Reverse(true)
	}
	ld := lipgloss.LightDark(dark)
	peak := ld(lipgloss.Color("#0b3d1a"), lipgloss.Color("#eaffee"))
	green := ld(lipgloss.Color("#1a7f37"), lipgloss.Color("#7ee787"))
	ramp := lipgloss.Blend1D(flashFrames-1, peak, green)
	c := ramp[min(frame-1, len(ramp)-1)]
	return st.Foreground(c).Bold(frame <= 2)
}

// progressBar draws frac of exactly cells cells: the filled part with half-cell
// resolution, then the empty track.
func progressBar(p palette, frac float64, cells int) string {
	frac = max(min(frac, 1), 0)
	fill := bar(frac, cells)
	return p.accent.Render(fill) + p.muted.Render(strings.Repeat("░", max(cells-ansi.StringWidth(fill), 0)))
}

// jobSegs is the part of the context bar that names the running jobs behind
// the shared spinner, and the progress bar of the job whose total is known.
func (m Model) jobSegs(p palette) []barSeg {
	if !m.jobsRunning() {
		return nil
	}
	var labels []string
	frac, haveBar := 0.0, false
	if m.rescanning {
		labels = append(labels, "rescanning")
	}
	if m.secretsEnabled() && m.sec.running {
		labels = append(labels, fmt.Sprintf("scanning secrets %d/%d", m.sec.done, m.sec.total))
		if m.sec.total > 0 {
			frac, haveBar = float64(m.sec.done)/float64(m.sec.total), true
		}
	}
	if m.searching {
		labels = append(labels, "searching…")
	}
	if m.planning {
		if m.planTotal > 0 {
			labels = append(labels, fmt.Sprintf("planning %d/%d", m.planDone, m.planTotal))
			if !haveBar {
				frac, haveBar = float64(m.planDone)/float64(m.planTotal), true
			}
		} else {
			labels = append(labels, "planning delete…")
		}
	}
	if m.mem.loading {
		labels = append(labels, "loading memories")
	}
	if m.orph.loading {
		labels = append(labels, "loading orphans")
	}
	if m.stats.loading {
		labels = append(labels, "loading stats")
	}
	if m.redRun.running {
		what := "checking"
		if m.cfg.DryRun {
			what = "dry run checking"
		}
		if m.redRun.total > 0 {
			what += fmt.Sprintf(" %d/%d files", m.redRun.done, m.redRun.total)
			frac, haveBar = float64(m.redRun.done)/float64(m.redRun.total), true
		} else {
			what += "…"
		}
		labels = append(labels, what)
	} else if m.job != nil {
		labels = append(labels, "writing")
	}
	segs := []barSeg{{m.anim.spin.View() + " " + p.yellow.Render(strings.Join(labels, " · ")), prioProgress}}
	if haveBar {
		segs = append(segs, barSeg{progressBar(p, frac, progressCells), prioBar})
	}
	return segs
}

// rampStops are the soft and intense ends of the color ramp of a stats
// section: amber for categories, green for months, blue for projects.
func rampStops(dark bool, kind statKind) (soft, intense color.Color) {
	ld := lipgloss.LightDark(dark)
	switch kind {
	case statCategory:
		return ld(lipgloss.Color("#f0d3a0"), lipgloss.Color("#5e4318")), ld(lipgloss.Color("#b45309"), lipgloss.Color("#ffb454"))
	case statMonth:
		return ld(lipgloss.Color("#a6d8b3"), lipgloss.Color("#2c5a34")), ld(lipgloss.Color("#1a7f37"), lipgloss.Color("#7ee787"))
	}
	return ld(lipgloss.Color("#a9cde8"), lipgloss.Color("#2d4f73")), ld(lipgloss.Color("#005f87"), lipgloss.Color("#5fafff"))
}

// gradientRamp is n colors from the soft to the intense end of the section
// of kind, one per bar of the section.
func gradientRamp(dark bool, kind statKind, n int) []color.Color {
	soft, intense := rampStops(dark, kind)
	switch {
	case n <= 0:
		return nil
	case n == 1:
		return []color.Color{intense}
	}
	return lipgloss.Blend1D(n, soft, intense)
}

// gradientBar draws frac of width cells with half-cell resolution in one solid
// color: bar rank of total bars in its section, rank 0 being the most intense.
func gradientBar(dark bool, kind statKind, rank, total int, frac float64, width int) string {
	ramp := gradientRamp(dark, kind, total)
	if rank < 0 || rank >= len(ramp) {
		return bar(frac, width)
	}
	return lipgloss.NewStyle().Foreground(ramp[len(ramp)-1-rank]).Render(bar(frac, width))
}
