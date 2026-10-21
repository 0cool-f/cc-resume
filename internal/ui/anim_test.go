package ui

import (
	"fmt"
	"image/color"
	"regexp"
	"strings"
	"testing"
	"time"

	"cc-resume/internal/store"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// cmdMsgs runs cmd and every command of its batches and returns the messages
// that arrive within a short deadline; commands that block longer (a wait on a
// channel) contribute nothing.
func cmdMsgs(cmd tea.Cmd) []tea.Msg { return cmdMsgsWithin(cmd, 250*time.Millisecond) }

// jobMsgWait is how long the helpers that drive a background job wait for its
// next message: with the tests running in parallel under the race detector a
// step of real file work can take seconds, and a shorter wait would mistake
// a slow job for one that sent nothing.
const jobMsgWait = 20 * time.Second

// cmdMsgsWithin is cmdMsgs with the given deadline.
func cmdMsgsWithin(cmd tea.Cmd, wait time.Duration) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, cmdMsgsWithin(c, wait)...)
			}
			return out
		}
		return []tea.Msg{msg}
	case <-time.After(wait):
		return nil
	}
}

func hasMsg[T any](msgs []tea.Msg) bool {
	for _, m := range msgs {
		if _, ok := m.(T); ok {
			return true
		}
	}
	return false
}

// animModel is a model with animations on, so the tick commands are returned.
func animModel(t *testing.T, secrets bool) Model {
	t.Helper()
	dir := copyFixtures(t)
	sessions, err := store.Scan(store.Options{ClaudeDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", StaticCursor: true, Secrets: secrets}, sessions)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	return next.(Model)
}

func step(m Model, msg tea.Msg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func ctxRow(m Model) string {
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	return lines[1]
}

func hasSpinnerGlyph(s string) bool {
	for _, f := range spinner.MiniDot.Frames {
		if strings.Contains(s, f) {
			return true
		}
	}
	return false
}

func TestSpinnerShownIffJobRunning(t *testing.T) {
	t.Parallel()
	m := animModel(t, true)
	if !m.jobsRunning() || !hasSpinnerGlyph(ctxRow(m)) || !strings.Contains(ctxRow(m), "scanning secrets 0/4") {
		t.Fatalf("no spinner while the scan runs: %q", ctxRow(m))
	}
	m, _ = step(m, secretsMsg{closed: true})
	if m.jobsRunning() || hasSpinnerGlyph(ctxRow(m)) {
		t.Errorf("spinner after the scan: %q", ctxRow(m))
	}
	idle := animModel(t, false)
	if idle.jobsRunning() || hasSpinnerGlyph(ctxRow(idle)) {
		t.Errorf("spinner while idle: %q", ctxRow(idle))
	}
}

func TestSpinnerLabelsEveryJob(t *testing.T) {
	t.Parallel()
	m := animModel(t, false)
	m.mem.loading, m.orph.loading, m.stats.loading, m.searching = true, true, true, true
	p := newPalette(true)
	var txt string
	for _, s := range m.jobSegs(p) {
		txt += ansi.Strip(s.text) + "|"
	}
	for _, want := range []string{"searching…", "loading memories", "loading orphans", "loading stats"} {
		if !strings.Contains(txt, want) {
			t.Errorf("job label %q missing in %q", want, txt)
		}
	}
	if n := strings.Count(txt, spinner.MiniDot.Frames[0]); n != 1 {
		t.Errorf("the spinner glyph shows %d times, want one shared glyph", n)
	}
}

func TestSpinnerOnEveryTabWhileLoading(t *testing.T) {
	t.Parallel()
	m := animModel(t, false)
	m, _ = step(m, keyMsg("2"))
	if !m.mem.loading || !hasSpinnerGlyph(ctxRow(m)) || !strings.Contains(ctxRow(m), "loading memories") {
		t.Errorf("memories bar = %q", ctxRow(m))
	}
	m, _ = step(m, keyMsg("4"))
	if !m.stats.loading || !strings.Contains(ctxRow(m), "loading stats") {
		t.Errorf("stats bar = %q", ctxRow(m))
	}
}

func TestSpinnerTicksOnlyWhileJobRuns(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, Dark: true, StaticCursor: true, Secrets: true}, sessions)
	m, cmd := step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	if !hasMsg[spinner.TickMsg](cmdMsgs(cmd)) {
		t.Fatal("no tick scheduled although the scan runs")
	}
	// a second update with the tick chain alive must not start another chain
	m, cmd = step(m, keyMsg("j"))
	if hasMsg[spinner.TickMsg](cmdMsgs(cmd)) {
		t.Error("a second tick chain was started")
	}
	m, cmd = step(m, spinner.TickMsg{Time: time.Now(), ID: m.anim.spin.ID()})
	if !hasMsg[spinner.TickMsg](cmdMsgs(cmd)) {
		t.Error("the chain stopped while the scan runs")
	}
	m, _ = step(m, secretsMsg{closed: true})
	m, cmd = step(m, spinner.TickMsg{Time: time.Now(), ID: m.anim.spin.ID()})
	if cmd != nil || m.anim.tickOn {
		t.Errorf("tick scheduled after the last job ended: cmd=%v tickOn=%v", cmd != nil, m.anim.tickOn)
	}
	// idle: no tick for any message
	for _, msg := range []tea.Msg{keyMsg("j"), keyMsg("k"), keyMsg("s"), tea.WindowSizeMsg{Width: 100, Height: 30}, secretsMsg{closed: true}} {
		var c tea.Cmd
		m, c = step(m, msg)
		if hasMsg[spinner.TickMsg](cmdMsgs(c)) {
			t.Errorf("idle model scheduled a tick on %T", msg)
		}
	}
	// a new job restarts the chain
	m.searching = true
	if _, c := step(m, keyMsg("j")); !hasMsg[spinner.TickMsg](cmdMsgs(c)) {
		t.Error("the chain did not restart for a new job")
	}
}

func TestNoAnimNeverTicks(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, Dark: true, StaticCursor: true, NoAnim: true, Secrets: true}, sessions)
	m, cmd := step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	if hasMsg[spinner.TickMsg](cmdMsgs(cmd)) {
		t.Error("tick scheduled under NoAnim")
	}
	if got := ctxRow(m); !strings.Contains(got, spinner.MiniDot.Frames[0]+" scanning secrets 0/4") {
		t.Errorf("static glyph missing: %q", got)
	}
	before := ctxRow(m)
	m, cmd = step(m, spinner.TickMsg{Time: time.Now(), ID: m.anim.spin.ID()})
	if cmd != nil || ctxRow(m) != before {
		t.Error("a tick moved the static spinner")
	}
	// the progress bar still redraws on progress
	m, cmd = step(m, secretsMsg{ev: store.SecretEvent{ID: "nope", Done: 2, Total: 4}})
	if hasMsg[spinner.TickMsg](cmdMsgs(cmd)) || !strings.Contains(ctxRow(m), "scanning secrets 2/4   █████░░░░░") {
		t.Errorf("progress under NoAnim = %q", ctxRow(m))
	}
	m.message, m.notice = "", noticeInfo
	m.ok("done")
	m, cmd = step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	if hasMsg[flashMsg](cmdMsgs(cmd)) || m.anim.flash.active {
		t.Error("flash under NoAnim")
	}
}

func TestProgressBarWidthAndValues(t *testing.T) {
	t.Parallel()
	p := newPalette(true)
	for _, c := range []struct {
		frac   float64
		filled string
	}{{0, ""}, {0.01, ""}, {0.5, "█████"}, {0.55, "█████▌"}, {1, "██████████"}, {1.7, "██████████"}, {-1, ""}} {
		got := ansi.Strip(progressBar(p, c.frac, progressCells))
		if w := ansi.StringWidth(got); w != progressCells {
			t.Errorf("frac %v: width %d, want %d", c.frac, w, progressCells)
		}
		if !strings.HasPrefix(got, c.filled) {
			t.Errorf("frac %v: %q does not start with %q", c.frac, got, c.filled)
		}
		if rest := strings.TrimPrefix(got, c.filled); strings.ContainsAny(rest, "█▌") {
			t.Errorf("frac %v: filled cells beyond the value: %q", c.frac, got)
		}
	}
	if progressCells > 12 {
		t.Error("progress bar wider than 12 cells")
	}
}

func TestProgressBarDroppedBeforeLabelAndHint(t *testing.T) {
	t.Parallel()
	m := animModel(t, true)
	m, _ = step(m, secretsMsg{ev: store.SecretEvent{ID: "nope", Done: 40, Total: 80}})
	p := newPalette(true)
	segs := append(m.sessBar(p), m.jobSegs(p)...)
	full := ansi.StringWidth(joinBar(1000, segs))
	labelOnly := false
	for w := full; w >= 40; w-- {
		got := joinBar(w, segs)
		if ansi.StringWidth(got) > w {
			t.Fatalf("width %d: bar is %d cells", w, ansi.StringWidth(got))
		}
		plain := ansi.Strip(got)
		hasBar, hasLabel := strings.Contains(plain, "░"), strings.Contains(plain, "scanning secrets 40/80")
		if hasBar && !hasLabel {
			t.Fatalf("width %d: bar kept without its label: %q", w, plain)
		}
		if hasLabel && !hasBar {
			labelOnly = true
		}
		if !strings.Contains(plain, " of ") {
			t.Fatalf("width %d: the counts were dropped: %q", w, plain)
		}
	}
	if !labelOnly {
		t.Error("the bar is never dropped before its label")
	}
}

func TestSecretScanProgressBar(t *testing.T) {
	t.Parallel()
	m := animModel(t, true)
	m, _ = step(m, secretsMsg{ev: store.SecretEvent{ID: "nope", Done: 1, Total: 4}})
	if got := ctxRow(m); !strings.Contains(got, "scanning secrets 1/4   ██▌░░░░░░░") {
		t.Errorf("bar = %q", got)
	}
	// jobs without a known total show no bar
	idle := animModel(t, false)
	idle.mem.loading = true
	for _, s := range idle.jobSegs(newPalette(true)) {
		if s.prio == prioBar {
			t.Error("bar for a job without a total")
		}
	}
}

// stepRedact feeds the redaction messages to the model one by one and returns
// the progress reports it saw.
func stepRedact(t *testing.T, m Model, cmd tea.Cmd, each func(Model)) (Model, []redactMsg) {
	t.Helper()
	var seen []redactMsg
	for range 10000 {
		msgs := cmdMsgsWithin(cmd, jobMsgWait)
		var rm *redactMsg
		for _, msg := range msgs {
			if r, ok := msg.(redactMsg); ok {
				rm = &r
			}
		}
		if rm == nil {
			t.Fatal("the redaction produced no message")
		}
		seen = append(seen, *rm)
		m, cmd = step(m, *rm)
		if rm.final != nil {
			return m, seen
		}
		if each != nil {
			each(m)
		}
	}
	t.Fatal("redaction never finished")
	return m, nil
}

func TestRedactRunsInBackground(t *testing.T) {
	t.Parallel()
	h, v, _, _ := newRedactHarness(t, nil)
	m := *h.model()
	m, _ = step(m, keyMsg("x"))
	if m.mode != modeRedact {
		t.Fatalf("mode %v", m.mode)
	}
	m, cmd := step(m, keyMsg("y"))
	if m.mode != modeNormal || !m.redRun.running {
		t.Fatalf("y did not start a background run: mode %v running %v", m.mode, m.redRun.running)
	}
	if strings.HasPrefix(m.message, "redacted") {
		t.Error("outcome shown before the run finished")
	}
	if !m.jobsRunning() {
		t.Error("redaction is not a running job")
	}
	refused := false
	m, seen := stepRedact(t, m, cmd, func(m Model) {
		if refused {
			return
		}
		refused = true
		if !strings.Contains(ctxRow(m), "checking") {
			t.Errorf("no progress in the context bar: %q", ctxRow(m))
		}
		for _, k := range []string{"d", "x", "R"} {
			n, c := step(m, keyMsg(k))
			if n.mode != modeNormal || n.message != writeBusy || n.notice != noticeInfo {
				t.Errorf("%s during the run: mode %v message %q", k, n.mode, n.message)
			}
			if c != nil && hasMsg[tea.QuitMsg](cmdMsgs(c)) {
				t.Errorf("%s quit", k)
			}
		}
		// navigation still works
		n, _ := step(m, keyMsg("j"))
		if n.cursor == m.cursor && len(m.view) > 1 {
			t.Error("navigation refused during the run")
		}
		// other tabs refuse their delete too
		n, _ = step(m, keyMsg("2"))
		n, _ = step(n, keyMsg("d"))
		if n.mode == modeConfirm {
			t.Error("memory delete opened during the run")
		}
	})
	if !refused {
		t.Error("the run ended without any progress report")
	}
	last := seen[len(seen)-1]
	if last.final == nil || m.redRun.running {
		t.Fatal("no final message")
	}
	prev := -1
	total := 0
	for _, r := range seen[:len(seen)-1] {
		if r.done < prev {
			t.Errorf("progress went back: %d after %d", r.done, prev)
		}
		if r.done > r.total {
			t.Errorf("done %d beyond total %d", r.done, r.total)
		}
		prev, total = r.done, r.total
	}
	if total == 0 || seen[0].total != total {
		t.Errorf("total = %d, first report %d", total, seen[0].total)
	}
	if want := "redacted 5 values in 4 files (1 session; 5 files checked)"; m.message != want || m.notice != noticeOK {
		t.Errorf("message = %q", m.message)
	}
	if s := m.sessionByID(secretSession); s == nil || s.Secrets != 1 {
		t.Errorf("session not refreshed: %+v", s)
	}
	if strings.Contains(ansi.Strip(m.View().Content), v.aws) {
		t.Error("screen shows a value")
	}
	// after the run the actions work again
	if n, _ := step(m, keyMsg("x")); n.message == writeBusy {
		t.Error("still refusing after the run")
	}
}

func TestRedactDryRunBackground(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newRedactHarness(t, func(c *Config) { c.DryRun = true })
	m := *h.model()
	m, _ = step(m, keyMsg("x"))
	m, cmd := step(m, keyMsg("y"))
	if !m.redRun.running {
		t.Fatal("dry run did not start")
	}
	m, _ = step(m, redactMsg{done: 2, total: 8})
	if got := ctxRow(m); !strings.Contains(got, "dry run checking 2/8 files   ██▌░░░░░░░") {
		t.Errorf("bar = %q", got)
	}
	m, _ = stepRedact(t, m, cmd, nil)
	if !strings.HasPrefix(m.message, "dry run: would have redacted") || m.notice != noticeInfo {
		t.Errorf("message = %q", m.message)
	}
}

var statsKinds = []statKind{statCategory, statProject, statMonth}

func TestStatsGradientEndpointsAndMonotonic(t *testing.T) {
	t.Parallel()
	lum := func(c color.Color) float64 {
		r, g, b, _ := c.RGBA()
		return 0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)
	}
	for _, dark := range []bool{true, false} {
		intenses := map[uint32]bool{}
		for _, kind := range statsKinds {
			soft, intense := rampStops(dark, kind)
			r, g, b, _ := intense.RGBA()
			intenses[r>>8<<16|g>>8<<8|b>>8] = true
			ramp := gradientRamp(dark, kind, 24)
			if len(ramp) != 24 {
				t.Fatalf("ramp length %d", len(ramp))
			}
			if !near(ramp[0], soft) || !near(ramp[len(ramp)-1], intense) {
				t.Errorf("dark=%v kind=%v: endpoints are not the soft and intense stops", dark, kind)
			}
			// soft is the end closer to the background: darker on dark, lighter on light
			sign := 1.0
			if !dark {
				sign = -1
			}
			for i := 1; i < len(ramp); i++ {
				if sign*(lum(ramp[i])-lum(ramp[i-1])) < 0 {
					t.Errorf("dark=%v kind=%v: ramp not monotonic at %d", dark, kind, i)
					break
				}
			}
			if sign*(lum(intense)-lum(soft)) <= 0 {
				t.Errorf("dark=%v kind=%v: intense end is not the stronger one", dark, kind)
			}
			if r := gradientRamp(dark, kind, 1); len(r) != 1 || !near(r[0], intense) {
				t.Errorf("dark=%v kind=%v: single-bar ramp is not the intense color", dark, kind)
			}
			if gradientRamp(dark, kind, 0) != nil {
				t.Error("empty ramp")
			}
		}
		if len(intenses) != len(statsKinds) {
			t.Errorf("dark=%v: sections share a hue", dark)
		}
	}
}

var fgSeq = regexp.MustCompile(`38;2;\d+;\d+;\d+`)

func fgCode(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("38;2;%d;%d;%d", r>>8, g>>8, b>>8)
}

// barColors returns, per row kind, the foreground code of each drawn bar in
// row order, failing when a bar is not a single solid color.
func barColors(t *testing.T, m Model, p palette) map[statKind]map[int]string {
	t.Helper()
	rows := m.statRows()
	lines := m.statsLines(p, 160, len(rows))
	out := map[statKind]map[int]string{}
	for i, line := range lines {
		r := rows[i]
		at := strings.Index(line, "█")
		if at < 0 {
			at = strings.Index(line, "▌")
		}
		if at < 0 {
			continue
		}
		if r.kind != statCategory && r.kind != statProject && r.kind != statMonth {
			t.Fatalf("bar on a %v row", r.kind)
		}
		if got := fgSeq.FindAllString(line[at:], -1); len(got) != 0 {
			t.Errorf("row %q: bar holds extra colors %v", r.label, got)
		}
		pre := fgSeq.FindAllString(line[:at], -1)
		if len(pre) == 0 {
			t.Fatalf("row %q: bar has no color", r.label)
		}
		if out[r.kind] == nil {
			out[r.kind] = map[int]string{}
		}
		out[r.kind][r.rank] = pre[len(pre)-1]
	}
	return out
}

func statsModel(t *testing.T, dark bool) Model {
	h := newHarness(t, copyFixtures(t), 160, 45)
	m := h.model()
	m.cfg.Dark = dark
	h.m = *m
	h.press("4")
	return *h.model()
}

func TestStatsBarsAreSolidAndRampPerSection(t *testing.T) {
	t.Parallel()
	for _, dark := range []bool{true, false} {
		m := statsModel(t, dark)
		got := barColors(t, m, newPalette(dark))
		rows := m.statRows()
		want := map[statKind]int{}
		for _, r := range rows {
			if r.kind == statCategory || r.kind == statProject || r.kind == statMonth {
				if r.ofTotal > 0 {
					want[r.kind] = r.ofTotal
				}
			}
		}
		for _, kind := range statsKinds {
			n := want[kind]
			if n < 2 {
				t.Fatalf("dark=%v kind=%v: fixture has %d bars", dark, kind, n)
			}
			ramp := gradientRamp(dark, kind, n)
			if len(got[kind]) > n || len(got[kind]) < 2 {
				t.Fatalf("dark=%v kind=%v: %d bars drawn of %d", dark, kind, len(got[kind]), n)
			}
			for i, c := range got[kind] { // i is the rank
				if exp := fgCode(ramp[n-1-i]); c != exp {
					t.Errorf("dark=%v kind=%v bar %d: color %s, want %s", dark, kind, i, c, exp)
				}
			}
			seen := map[string]bool{}
			for _, c := range got[kind] {
				seen[c] = true
			}
			if len(seen) != len(got[kind]) {
				t.Errorf("dark=%v kind=%v: bars share a color", dark, kind)
			}
		}
	}
}

func TestStatsRampFollowsDisplayedOrder(t *testing.T) {
	t.Parallel()
	m := statsModel(t, true)
	p := newPalette(true)
	for i := range 3 {
		m.stats.sort = store.GroupSort(i)
		rows := m.statRows()
		var n int
		for _, r := range rows {
			if r.kind == statProject {
				n = r.ofTotal
			}
		}
		ramp := gradientRamp(true, statProject, n)
		rank := 0
		for _, r := range rows {
			if r.kind != statProject {
				continue
			}
			if r.rank != rank {
				t.Errorf("sort %d: project %s rank %d, want %d", i, r.label, r.rank, rank)
			}
			rank++
		}
		got := barColors(t, m, p)[statProject]
		for j, c := range got {
			if exp := fgCode(ramp[n-1-j]); c != exp {
				t.Errorf("sort %d bar %d: color %s, want %s", i, j, c, exp)
			}
		}
	}
}

func TestStatsRampStableOnScroll(t *testing.T) {
	t.Parallel()
	m := statsModel(t, true)
	p := newPalette(true)
	rows := m.statRows()
	full := m.statsLines(p, 160, len(rows))
	for top := 1; top < len(rows); top += 3 {
		m.stats.top = top
		part := m.statsLines(p, 160, 6)
		for i, line := range part {
			if line != full[top+i] {
				t.Fatalf("top %d row %d differs from the unscrolled render", top, i)
			}
		}
	}
}

func TestGradientBar(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		frac float64
	}{{1}, {0.5}, {0.525}, {0.04}} {
		raw := gradientBar(true, statProject, 2, 5, c.frac, 20)
		got := ansi.Strip(raw)
		if got != bar(c.frac, 20) {
			t.Errorf("frac %v: glyphs %q differ from the flat bar", c.frac, got)
		}
		if n := len(fgSeq.FindAllString(raw, -1)); n != 1 {
			t.Errorf("frac %v: %d colors, want 1", c.frac, n)
		}
	}
	for _, kind := range statsKinds {
		_, intense := rampStops(true, kind)
		if got := gradientBar(true, kind, 0, 1, 1, 8); !strings.Contains(got, fgCode(intense)) {
			t.Errorf("kind=%v: single bar is not intense: %q", kind, got)
		}
		soft, _ := rampStops(true, kind)
		if got := gradientBar(true, kind, 4, 5, 1, 8); !strings.Contains(got, fgCode(soft)) {
			t.Errorf("kind=%v: last bar is not soft: %q", kind, got)
		}
	}
}

func TestFlashFramesEndOnPlainSuccess(t *testing.T) {
	t.Parallel()
	m := animModel(t, false)
	p := newPalette(true)
	m.ok("renamed to \"x\"")
	m, cmd := step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	if !m.anim.flash.active || !hasMsg[flashMsg](cmdMsgsWithin(cmd, jobMsgWait)) {
		t.Fatal("no flash scheduled for a success message")
	}
	var seq []string
	seq = append(seq, m.noticeSeg(p).text)
	if seq[0] == p.green.Render(m.message) {
		t.Error("first frame is already plain")
	}
	gen := m.anim.flash.gen
	steps := 0
	for m.anim.flash.active && steps < 50 {
		var c tea.Cmd
		m, c = step(m, flashMsg{gen})
		steps++
		if m.anim.flash.active {
			seq = append(seq, m.noticeSeg(p).text)
			if !hasMsg[flashMsg](cmdMsgsWithin(c, jobMsgWait)) {
				t.Fatal("flash chain broke before the last frame")
			}
		} else if c != nil {
			t.Error("a tick is scheduled after the last frame")
		}
	}
	if steps != flashFrames || len(seq) != flashFrames {
		t.Errorf("steps %d, frames %d, want %d", steps, len(seq), flashFrames)
	}
	if len(uniq(seq)) < 4 {
		t.Errorf("the frames hardly differ: %d distinct", len(uniq(seq)))
	}
	if got := m.noticeSeg(p).text; got != p.green.Render(m.message) {
		t.Errorf("flash does not end on the plain success style: %q", got)
	}
	// stale frames of a replaced flash change nothing
	if n, c := step(m, flashMsg{gen - 1}); c != nil || n.anim.flash.active {
		t.Error("a stale flash frame was accepted")
	}
}

func TestFlashOnlyForSuccess(t *testing.T) {
	t.Parallel()
	m := animModel(t, false)
	p := newPalette(true)
	m.fail("boom")
	m, cmd := step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	if m.anim.flash.active || hasMsg[flashMsg](cmdMsgs(cmd)) || m.noticeSeg(p).text != p.red.Render("boom") {
		t.Error("an error message flashed")
	}
	m.info("note")
	m, cmd = step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	if m.anim.flash.active || hasMsg[flashMsg](cmdMsgs(cmd)) || m.noticeSeg(p).text != p.yellow.Render("note") {
		t.Error("an info message flashed")
	}
	m.ok("good")
	m, _ = step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m.fail("later error")
	if _, c := step(m, flashMsg{m.anim.flash.gen}); c != nil {
		t.Error("the flash kept running over a newer error")
	}
}

func TestFlashStyleRamp(t *testing.T) {
	t.Parallel()
	for _, dark := range []bool{true, false} {
		first := flashStyle(dark, 0)
		if !first.GetReverse() || !first.GetBold() {
			t.Errorf("dark=%v: frame 0 is not reverse bold", dark)
		}
		last := flashStyle(dark, flashFrames-1)
		if last.GetReverse() || last.GetBold() {
			t.Errorf("dark=%v: the last frame still emphasizes", dark)
		}
		plain := newPalette(dark).green
		if !near(last.GetForeground(), plain.GetForeground()) {
			t.Errorf("dark=%v: the last frame is not the plain green", dark)
		}
	}
}

func TestDeleteFlashesAfterSuccess(t *testing.T) {
	t.Parallel()
	m := animModel(t, false)
	m, cmd := step(m, deleteDoneMsg{removed: map[string]bool{}, planned: 1})
	if m.notice != noticeOK || !m.anim.flash.active || !hasMsg[flashMsg](cmdMsgsWithin(cmd, jobMsgWait)) {
		t.Errorf("delete success did not flash: %q", m.message)
	}
	m, cmd = step(m, exportDoneMsg{paths: []string{"/tmp/x.md"}})
	if m.notice != noticeOK || !m.anim.flash.active || !hasMsg[flashMsg](cmdMsgsWithin(cmd, jobMsgWait)) {
		t.Errorf("export success did not flash: %q", m.message)
	}
}

// near reports whether two colors differ by less than a blending round trip.
func near(a, b color.Color) bool {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	d := func(x, y uint32) uint32 {
		if x > y {
			return x - y
		}
		return y - x
	}
	return d(ar, br) < 0x0400 && d(ag, bg) < 0x0400 && d(ab, bb) < 0x0400
}

func TestGoldenScanProgress(t *testing.T) {
	t.Parallel()
	dir := copyFixtures(t)
	fixedMtimes(t, dir)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	now := func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) }
	h := &harness{t: t, m: New(Config{ClaudeDir: dir, Dark: true, Cwd: "/tmp/demo", Now: now, StaticCursor: true, NoAnim: true, Secrets: true}, sessions)}
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	h.feed(secretsMsg{ev: store.SecretEvent{ID: "none", Done: 23, Total: 81}})
	golden(t, "scan_progress", normalize(h.screen(), dir))
}

func TestGoldenRedactProgress(t *testing.T) {
	t.Parallel()
	h, _, _, dir := newRedactHarness(t, func(c *Config) { c.DryRun = true })
	m := *h.model()
	m, _ = step(m, keyMsg("x"))
	m, _ = step(m, keyMsg("y"))
	m, _ = step(m, redactMsg{done: 7, total: 20})
	h.m = m
	golden(t, "redact_progress", normalize(h.screen(), dir))
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
