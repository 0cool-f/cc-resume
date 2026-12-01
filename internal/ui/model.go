// Package ui implements the Bubble Tea interface of cc-resume.
package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"cc-resume/internal/store"
	"cc-resume/internal/transcript"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

type mode int

const (
	modeNormal mode = iota
	modeSearch
	modeConfirm
	modeRules
	modePicker
	modeRename
	modeExport
	modeHelp
	modeRedact
)

type sortMode int

const (
	sortDate sortMode = iota
	sortSize
	sortProject
)

func (s sortMode) String() string { return [...]string{"date", "size", "project"}[s] }

// tick schedules every timer of the model; tests replace it so timers are
// dropped or fired deterministically instead of being raced against a clock.
var tick = tea.Tick

// debounceDelay delays the preview render after list movement.
var debounceDelay = 150 * time.Millisecond

const (
	initialExchanges = 40
	moreExchanges    = 40
	sideBySideMin    = 100

	// minWidth and minHeight are the smallest window every tab, the preview and
	// the dialogs fit in; below them View draws only the too-small notice.
	minWidth  = 60
	minHeight = 12
)

// Config carries the startup parameters of the interface.
type Config struct {
	// Context ends the read-only background jobs (the secret scan) when the
	// program stops; nil means they run to the end.
	Context   context.Context
	ClaudeDir string
	CacheFile string
	Dark      bool
	// NoColor drops every foreground and background color and keeps the text
	// attributes (bold, faint, reverse) and the status glyphs; Profile then
	// selects no syntax highlighting.
	NoColor bool
	// NoMouse leaves mouse capture off, so the terminal's own text selection
	// works.
	NoMouse bool
	// Profile is the terminal color profile that picks the syntax highlighting
	// formatter; the zero value means 256 colors.
	Profile colorprofile.Profile
	DryRun  bool
	Cwd     string // directory the program was started in, for the project filter
	// Paint makes the view paint its own background and text colors instead of
	// keeping the terminal defaults.
	Paint bool
	Now   func() time.Time // clock for relative dates; defaults to time.Now
	// StaticCursor stops the text input cursor from blinking, which keeps the
	// model free of timer commands.
	StaticCursor bool
	// NoAnim turns the spinner into a static glyph and drops the success flash,
	// so no animation timer is ever scheduled; progress bars still redraw on
	// each progress message.
	NoAnim bool
	// Secrets starts the background secret scan; SecretsCache is its cache file,
	// empty to disable caching.
	Secrets      bool
	SecretsCache string
	// ExportDir receives exported sessions; it defaults to Cwd.
	ExportDir string
	// LockFile is the cross-process write lock every destructive action holds
	// while it runs (see store.TryLock); empty means store.LockPath of ClaudeDir.
	LockFile string
	// Unreadable is the number of project directories the startup scan could
	// not read; the context bar says so.
	Unreadable int
	// ClaudeBin is the claude executable named by --claude-bin; when empty,
	// $CLAUDE_BIN and then PATH decide.
	ClaudeBin string
	// Run starts an external command for the tmux resume; Getenv and LookPath
	// resolve $TMUX, $CLAUDE_BIN and the claude and tmux binaries. They default
	// to the os/exec implementations.
	Run      Runner
	Getenv   func(string) string
	LookPath func(string) (string, error)
	// ClipRun runs the system clipboard tool with the copied text on stdin and
	// GOOS picks which tools apply; Clock times the clicks of a double or triple
	// click. They default to os/exec, runtime.GOOS and time.Now.
	ClipRun ClipRunner
	GOOS    string
	Clock   func() time.Time
}

// ResumeTarget is the session chosen with Enter.
type ResumeTarget struct {
	ID  string
	Cwd string
	Bin string // resolved claude executable
}

type renderedMsg struct {
	key     string
	itemKey string
	id      string
	res     transcript.Result
	items   []transcript.Item
	more    bool
}

type debounceMsg struct {
	token int
	id    string
}

type searchDoneMsg struct {
	query string
	hits  map[string]bool
	// tooLarge counts the lines too large to be searched.
	tooLarge int
}

// searchSnap is the search state of the Sessions list.
type searchSnap struct {
	query, text string
	hits        map[string]bool
	searching   bool
}

// noticeKind classifies the message of the context bar: it picks the color.
type noticeKind int

const (
	noticeInfo noticeKind = iota // yellow
	noticeOK                     // green
	noticeErr                    // red
)

func (m *Model) info(s string) {
	s += m.sweepNote()
	m.message, m.notice = s, noticeInfo
	m.anim.flash.active, m.anim.flash.want = false, false
}

// ok shows a success message; Update starts its flash.
func (m *Model) ok(s string) {
	s += m.sweepNote()
	m.message, m.notice = s, noticeOK
	m.anim.flash.want = true
}

func (m *Model) fail(s string) {
	s += m.sweepNote()
	m.message, m.notice = s, noticeErr
	m.anim.flash.active, m.anim.flash.want = false, false
}

type deleteDoneMsg struct {
	removed    map[string]bool // keys of the removed sessions, see Session.Key
	removedIDs []string
	sharedKept int   // sessions whose shared data was kept because another session appeared
	gone       int   // removed sessions whose data was already gone when the delete reached it
	freed      int64 // bytes actually removed
	errs       []string
	planned    int
	notRun     int // sessions left untouched because the job was cancelled
	dry        bool
}

// Model is the root Bubble Tea model.
type Model struct {
	cfg  Config
	all  []store.Session
	view []int // indexes into all, after filter and sort
	window
	selected map[string]bool

	mode      mode
	input     textinput.Model
	renameKey string // Key of the session the rename prompt was opened for
	// query is the live titles and metadata search; searchQuery with its hits is
	// the full-text search. At most one of the two is set.
	query       string
	searchQuery string
	searchHits  map[string]bool
	searching   bool
	textDepth   bool       // the search prompt is on the full-text depth
	prevSearch  searchSnap // search state when the prompt opened, restored by esc
	prevQuery   string     // search of the memories or orphans list when the prompt opened
	applied     store.Rule // criteria of the Filter dialog applied to the list
	projectOnly bool
	projFilter  string // project key set by the stats tab, matched exactly; empty means the launch directory and its subdirectories
	sort        sortMode
	sortRev     bool // the active sort runs against its default direction

	width, height int
	previewFocus  bool
	tools         bool
	vp            viewport.Model
	// hdr is the pinned header drawn above the viewport, separator included;
	// pos locates the prompts of the content shown and keep is the position the
	// next render of the same content restores.
	hdr        []string
	pos        promptPos
	hit        hitState
	promptJump *pendingPrompt
	keep       *anchor

	token       int
	exchanges   int
	loading     bool
	hidden      int
	curKey      string
	prevLines   int
	loadingMore bool
	toTop       bool // scroll to the first line once the older exchanges are rendered
	rendered    *lru[transcript.Result]
	itemCache   *lru[[]transcript.Item]

	tab    tab
	mem    memView
	orph   orphView
	stats  statsView
	rules  rulesState
	sec    secretsState
	redact redactState
	redRun redactRun
	anim   animState
	sel    selState

	sub       *subState
	picker    pickerState
	exp       exportState
	subsCache *lru[[]store.Subagent]
	restoreY  *int // preview offset to restore on the next apply
	helpTop   int  // first line shown by the help overlay

	plans   []store.Plan
	skipped []store.Session
	// delSelection and delHidden describe the target of the open delete dialog:
	// the selection (with how many of its rows the list does not show) or the
	// row under the cursor.
	delSelection bool
	delHidden    int
	delFuture    int                      // files of the planned sessions dated in the future
	delRecent    map[string]time.Duration // planned sessions modified within the recency window, by key, with their age
	// planning is set while a delete batch is planned off the update loop;
	// planGen numbers background plans (delete batches, redaction hints) so
	// the result of an older request is dropped.
	planning bool
	planGen  int
	// planDone and planTotal are the sessions planned so far and in the batch
	// (zero until the first report).
	planDone, planTotal int
	// searchStop cancels the full-text search that is running, if any; a new
	// search replaces it.
	searchStop context.CancelFunc
	message    string
	notice     noticeKind
	// quit is set once the program is leaving, which ends the live poll chain;
	// rescanning is true while a full rescan runs in the background.
	quit       bool
	rescanning bool
	// unreadable counts the project directories the last scan could not read.
	unreadable int
	// writeGen counts the write jobs that ended; a rescan that started before
	// the latest one is discarded and run again.
	writeGen int
	// job is the write job that runs now, nil when none does; quitAfter asks
	// the program to quit once it ends.
	job       *writeJob
	quitAfter bool
	// swept is the number of leftover redaction temporary files the write lock of
	// the job that just ended removed, for sweepNote.
	swept int

	// Resume is set when the user pressed Enter on a session.
	Resume *ResumeTarget
}

// New builds the model for the given sessions.
func New(cfg Config, sessions []store.Session) Model {
	ti := textinput.New()
	ti.Prompt = ""
	if cfg.StaticCursor {
		st := ti.Styles()
		st.Cursor.Blink = false
		ti.SetStyles(st)
	}
	m := Model{
		cfg: cfg, all: sessions, selected: map[string]bool{}, unreadable: cfg.Unreadable,
		input: ti, vp: viewport.New(),
		exchanges: initialExchanges,
		mem:       memView{list: newListState()},
		orph:      orphView{list: newListState()},
		rendered:  newLRU[transcript.Result](24),
		itemCache: newLRU[[]transcript.Item](4),
		subsCache: newLRU[[]store.Subagent](16),
		anim:      newAnim(cfg.Dark),
	}
	if cfg.Secrets {
		m.sec = secretsState{ch: make(chan store.SecretEvent, len(sessions)+1), reports: map[string]store.SecretReport{}, running: true, total: len(sessions), mark: -1, markAt: -1}
	}
	m.recompute()
	return m
}

func (m Model) now() time.Time {
	if m.cfg.Now != nil {
		return m.cfg.Now()
	}
	return time.Now()
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return tea.Batch(m.startSecrets(), m.pollLive()) }

func (m *Model) current() *store.Session {
	if m.cursor < 0 || m.cursor >= len(m.view) {
		return nil
	}
	return &m.all[m.view[m.cursor]]
}

func (m *Model) recompute() {
	keep := ""
	if s := m.current(); s != nil {
		keep = s.Key()
	}
	m.recomputeKeep(keep)
}

// recomputeKeep rebuilds the filtered and sorted list and puts the cursor on
// the session with id keep when it is still listed.
func (m *Model) recomputeKeep(keep string) {
	tokens := strings.Fields(strings.ToLower(m.query))
	m.view = m.view[:0]
	for i, s := range m.all {
		if m.projectOnly && !m.inProjectScope(s) {
			continue
		}
		if m.searchHits != nil && !m.searchHits[s.Key()] {
			continue
		}
		if m.sec.only && s.Secrets == 0 {
			continue
		}
		if m.applied.Enabled() && (s.Live || !m.applied.Matches(s, m.now())) {
			continue
		}
		if len(tokens) > 0 {
			hay := strings.ToLower(strings.Join([]string{s.Title, s.Cwd, s.FirstPrompt, s.LastPrompt, s.GitBranch, s.ID}, "\n"))
			ok := true
			for _, t := range tokens {
				if !strings.Contains(hay, t) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		m.view = append(m.view, i)
	}
	sort.SliceStable(m.view, func(a, b int) bool {
		x, y := m.all[m.view[a]], m.all[m.view[b]]
		switch m.sort {
		case sortSize:
			if x.Bytes != y.Bytes {
				return (x.Bytes > y.Bytes) != m.sortRev
			}
		case sortProject:
			if x.Cwd != y.Cwd {
				return (x.Cwd < y.Cwd) != m.sortRev
			}
		default:
			if !x.LastActive.Equal(y.LastActive) {
				return x.LastActive.After(y.LastActive) != m.sortRev
			}
			return store.TieBefore(x, y)
		}
		if !x.LastActive.Equal(y.LastActive) {
			return x.LastActive.After(y.LastActive)
		}
		return store.TieBefore(x, y)
	})
	m.cursor = 0
	for i, idx := range m.view {
		if m.all[idx].Key() == keep {
			m.cursor = i
			break
		}
	}
	if cur := m.current(); cur == nil || cur.Key() != keep {
		m.exchanges = initialExchanges
	}
	m.top = 0
	m.clampScroll()
}

// layout returns the outer sizes of the list and preview panes.
func (m *Model) layout() (lw, lh, pw, ph int) {
	h := max(m.height-bodyTop-1, 4)
	if m.width >= sideBySideMin {
		pct := 45
		switch m.tab {
		case tabMemories:
			pct = 60
		case tabOrphans:
			pct = 50
		}
		lw = min(max(m.width*pct/100, 48), m.width-40)
		return lw, h, m.width - lw, h
	}
	lh = max(h*2/5, 5)
	return m.width, lh, m.width, max(h-lh, 4)
}

func (m *Model) listRows() int {
	_, lh, _, _ := m.layout()
	return max(lh-3, 1) // borders and the header row
}

func (m *Model) clampScroll() { m.clamp(len(m.view), m.listRows()) }

func (m *Model) resizeViewport() {
	m.layoutPreview()
	m.sel.clear()
}

func (m *Model) cacheKey(s *store.Session) string {
	if m.sub != nil {
		return fmt.Sprintf("sub|%s|%d|%d|%v|%v|%d", m.sub.agent.Path, m.sub.agent.Size, m.vp.Width(), m.tools, m.cfg.Dark, m.exchanges)
	}
	return fmt.Sprintf("%s|%d|%d|%v|%v|%d", s.Key(), s.Bytes, m.vp.Width(), m.tools, m.cfg.Dark, m.exchanges)
}

// itemKey identifies the loaded items of what the preview shows.
func (m *Model) itemKey(s *store.Session) string {
	if m.sub != nil {
		return fmt.Sprintf("sub|%s|%d", m.sub.agent.Path, m.sub.agent.Size)
	}
	return s.Key() + "|" + fmt.Sprint(s.Bytes)
}

// requestPreview shows the cached render of the current session, or schedules
// a render; list movement is debounced, other changes render at once.
func (m *Model) requestPreview(debounce bool) tea.Cmd {
	s := m.current()
	if s != nil && m.sub != nil && m.sub.sessionKey != s.Key() {
		m.sub = nil
	}
	if s == nil {
		m.sub = nil
		m.layoutPreview()
		m.setContent("")
		m.curKey = ""
		return nil
	}
	key := m.cacheKey(s)
	m.curKey = key
	if res, ok := m.rendered.get(key); ok {
		m.loading = false
		m.apply(s, res)
		return m.hitReload()
	}
	m.loading = true
	m.sec.marks = nil
	m.layoutPreview()
	m.setContent("\n" + m.mutedText("Loading…"))
	m.vp.GotoTop()
	m.token++
	if !debounce {
		return m.renderCmd(*s, key)
	}
	tok, id := m.token, s.Key()
	return tick(debounceDelay, func(time.Time) tea.Msg { return debounceMsg{tok, id} })
}

func (m *Model) renderCmd(s store.Session, key string) tea.Cmd {
	itemKey := m.itemKey(&s)
	cached, _ := m.itemCache.get(itemKey)
	opt := transcript.Options{Width: m.vp.Width(), Dark: m.cfg.Dark, Tools: m.tools, Exchanges: m.exchanges, Scan: m.secretsEnabled(), Profile: m.profile()}
	more := m.loadingMore
	path, agent := s.JSONLPath, false
	if m.sub != nil {
		path, agent = m.sub.agent.Path, true
	}
	return func() tea.Msg {
		items := cached
		if items == nil {
			if agent {
				items, _ = transcript.LoadAgent(path)
			} else {
				items, _ = transcript.Load(path)
			}
		}
		return renderedMsg{key: key, itemKey: itemKey, id: s.Key(), res: transcript.Render(items, opt), items: items, more: more}
	}
}

func (m *Model) apply(s *store.Session, res transcript.Result) {
	m.hidden = res.Hidden
	body, block := res.Text, ""
	if res.Total == 0 && body == "" {
		body = "\n" + m.mutedText("(no conversation messages)")
		if s.Stub && m.sub == nil {
			body = m.stubBody(s, max(m.vp.Width(), 20))
		}
	}
	more := m.loadingMore
	if !more {
		m.sec.pending, m.hit.pending, m.promptJump, m.hit.first = nil, nil, nil, false
	}
	m.hit.want = 0
	m.sec.masked, m.sec.findExch, m.sec.exchTotal = res.Masked, res.FindExch, res.Total
	m.layoutPreview()
	if !s.Stub || m.sub != nil {
		block = m.findingsBlock(s)
	}
	base := strings.Count(block, "\n")
	m.sec.marks, m.sec.markBase, m.sec.mark, m.sec.markAt = res.Marks, base, -1, -1
	key := m.itemKey(s)
	m.hit.query, m.hit.mark, m.hit.markAt = m.activeHitQuery(s.Key()), -1, -1
	body, m.hit.lines = highlightHits(body, m.hit.query, res.Marks)
	m.hit.exch = nil
	if m.hit.query != "" {
		m.hit.exch = m.hitExchangesOf(key, m.hit.query)
	}
	m.setContent(block + body)
	m.pos = promptPos{key: key, base: base, prompts: res.Prompts}
	switch {
	case m.loadingMore:
		m.vp.SetYOffset(max(m.vp.TotalLineCount()-m.prevLines, 0))
	case m.keep != nil && m.keep.key == key && (m.keep.prompt < 0 || m.keep.prompt < len(res.Prompts)):
		y := m.keep.off
		if m.keep.prompt >= 0 {
			y += base + res.Prompts[m.keep.prompt]
		}
		m.vp.SetYOffset(y)
	case m.landOnFirstHit(key, res):
	case len(res.Prompts) > 0:
		m.vp.SetYOffset(base + res.Prompts[len(res.Prompts)-1])
	default:
		m.vp.GotoTop()
	}
	m.keep = nil
	if m.toTop {
		m.vp.GotoTop()
	}
	m.loadingMore, m.toTop = false, false
	if m.restoreY != nil {
		m.vp.SetYOffset(*m.restoreY)
		m.restoreY = nil
	}
	m.finishPendingJump()
	m.finishHitJump(res)
	m.finishPromptJump(res)
}

// updateMsg handles one message.
func (m Model) updateMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.keep = m.anchor()
		m.width, m.height = msg.Width, msg.Height
		m.input.SetWidth(max(m.width-12, 10))
		m.resizeViewport()
		m.clampScroll()
		if ls, n := m.otherList(); ls != nil {
			ls.clamp(n, m.listRows())
		}
		return m.preview(false)

	case debounceMsg:
		if s := m.current(); m.tab == tabSessions && s != nil && msg.token == m.token && s.Key() == msg.id {
			return m, m.renderCmd(*s, m.curKey)
		}
		return m, nil

	case renderedMsg:
		m.rendered.put(msg.key, msg.res)
		if len(msg.items) > 0 {
			m.itemCache.put(msg.itemKey, msg.items)
		}
		if cur := m.current(); m.tab == tabSessions && cur != nil && msg.key == m.curKey && cur.Key() == msg.id {
			m.loading = false
			m.apply(cur, msg.res)
		}
		return m, m.hitReload()

	case planMsg:
		return m.planStep(msg)

	case deletePlannedMsg:
		return m.afterDeletePlanned(msg)

	case redactHintMsg:
		return m.afterRedactHint(msg)

	case searchDoneMsg:
		if msg.query == m.searchQuery {
			m.searching = false
			m.searchHits = msg.hits
			m.recompute()
			if msg.tooLarge > 0 {
				m.info(fmt.Sprintf("%d %s too large were not searched", msg.tooLarge, plural(msg.tooLarge, "line", "lines")))
			}
			return m.preview(false)
		}
		return m, nil

	case statsLoadedMsg:
		m.stats.loaded, m.stats.loading, m.stats.cats = true, false, msg.cats
		m.statsClamp()
		return m, nil

	case secretsMsg:
		return m.secretsResult(msg)

	case spinner.TickMsg:
		return m.spinnerTick(msg)

	case flashMsg:
		return m.flashStep(msg)

	case redactMsg:
		return m.redactStep(msg)

	case deleteDoneMsg:
		return m.afterDelete(msg)

	case redactDoneMsg:
		m.redRun = redactRun{}
		return m.afterRedact(msg)

	case signalMsg:
		return m.afterSignal()

	case exportDoneMsg:
		return m.afterExport(msg)

	case tmuxDoneMsg:
		return m.afterTmux(msg)

	case liveMsg:
		return m.afterLive(msg)

	case livePollMsg:
		return m.afterLivePoll(msg)

	case rescanMsg:
		return m.afterRescan(msg)

	case memLoadedMsg:
		keep := m.mem.keepAfter
		if e := m.memCurrent(); keep == "" && e != nil {
			keep = e.Key()
		}
		m.mem.keepAfter = ""
		m.mem.loaded, m.mem.loading, m.mem.items = true, false, msg.items
		keepSelected(m.mem.list.selected, len(msg.items), func(i int) string { return msg.items[i].Key() })
		m.memRecomputeKeep(keep)
		return m.preview(false)

	case orphLoadedMsg:
		keep := ""
		if o := m.orphCurrent(); o != nil {
			keep = o.Key()
		}
		m.orph.loaded, m.orph.loading, m.orph.items, m.orph.recent = true, false, msg.items, msg.recent
		m.orph.noSessions = msg.noSessions
		m.orph.scanErr = msg.err
		keepSelected(m.orph.list.selected, len(msg.items), func(i int) string { return msg.items[i].Key() })
		m.orphRecomputeKeep(keep)
		return m.preview(false)

	case memDeleteDoneMsg:
		return m.afterMemoryDelete(msg)

	case orphDeleteDoneMsg:
		return m.afterOrphanDelete(msg)

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.PasteMsg:
		return m.paste(msg)

	case tea.ResumeMsg:
		return m, tea.Batch(tea.ClearScreen, tea.RequestWindowSize)

	case tea.MouseClickMsg:
		if m.tooSmall() {
			return m, nil
		}
		return m.mouseClick(tea.Mouse(msg))

	case tea.MouseMotionMsg:
		if m.tooSmall() {
			return m, nil
		}
		return m.mouseMotion(tea.Mouse(msg))

	case tea.MouseReleaseMsg:
		if m.tooSmall() {
			return m, nil
		}
		return m.mouseRelease(tea.Mouse(msg))

	case tea.MouseWheelMsg:
		if m.tooSmall() {
			return m, nil
		}
		return m.mouseWheel(tea.Mouse(msg))

	case selTickMsg:
		return m.selectionTick(msg)

	case clipErrMsg:
		return m.clipFailed(msg)
	}
	return m, nil
}

func (m *Model) sessionByKey(key string) *store.Session {
	for i := range m.all {
		if m.all[i].Key() == key {
			return &m.all[i]
		}
	}
	return nil
}

func (m *Model) sessionByID(id string) *store.Session {
	for i := range m.all {
		if m.all[i].ID == id {
			return &m.all[i]
		}
	}
	return nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m.interrupt()
	}
	if key == "ctrl+z" {
		return m.suspend()
	}
	switch m.mode {
	case modeConfirm:
		return m.confirmKey(key)
	case modeRedact:
		return m.redactKey(key)
	case modeRules:
		return m.rulesKey(key)
	case modePicker:
		return m.pickerKey(msg, key)
	case modeExport:
		return m.exportKey(key)
	case modeHelp:
		return m.helpKey(key)
	case modeSearch, modeRename:
		return m.inputKey(msg, key)
	}
	if !isNavKey(key) {
		m.message = ""
	}

	if key == "esc" && m.sel.visible() {
		m.sel.clear()
		return m, nil
	}

	switch key {
	case "1", "2", "3", "4":
		return m.switchTab(tab(key[0] - '1'))
	case "q":
		return m.quitNow()
	case "ctrl+r":
		return m.startRescan()
	case "tab", "shift+tab":
		if m.tab != tabStats {
			m.previewFocus = !m.previewFocus
		}
		return m, nil
	case "?", "f1":
		m.mode, m.helpTop = modeHelp, 0
		return m, nil
	}
	if m.tab == tabStats {
		return m.statsKey(key)
	}
	if m.tab != tabSessions {
		return m.otherKey(msg, key)
	}

	switch key {
	case "esc":
		if m.planning {
			m.planning = false
			m.info("delete cancelled")
			return m, nil
		}
		if m.sub != nil {
			return m.closeSub()
		}
		return m.clearScope()
	case "c", "d", "x", "R", "e", "o", "A", "L", "enter":
		return m.sessionKey(key)
	case "t":
		m.keep = m.anchor()
		m.tools = !m.tools
		return m.preview(false)
	case "S":
		if !m.secretsEnabled() {
			return m, nil
		}
		m.sec.only = !m.sec.only
		m.recompute()
		return m.preview(true)
	case "n", "N":
		dir := 1
		if key == "N" {
			dir = -1
		}
		return m.jumpFinding(dir)
	case "]":
		return m.jumpPrompt(1)
	case "[":
		return m.jumpPrompt(-1)
	case "ctrl+n":
		return m.jumpHit(1)
	case "ctrl+p":
		return m.jumpHit(-1)
	case "/":
		return m.openSearch()
	case "s":
		m.sort = (m.sort + 1) % 3
		m.sortRev = false
		m.recompute()
		return m.preview(true)
	case "p":
		m.projectOnly = !m.projectOnly
		m.projFilter = ""
		m.recompute()
		return m.preview(true)
	case "space":
		return m.toggleSelect()
	case "a":
		return m.selectShown()
	case "u":
		m.clearSelection()
		return m, nil
	case "r":
		return m.openRules(), nil
	}

	if m.previewFocus {
		return m.previewKey(msg, key)
	}
	return m.listKey(key)
}

// isNavKey reports whether key only moves the cursor, the focus or the preview
// scroll; such keys leave the message of the context bar in place.
func isNavKey(key string) bool {
	switch key {
	case "up", "down", "j", "k", "pgup", "pgdown", "ctrl+u", "ctrl+d", "home", "end", "g", "G", "tab", "shift+tab":
		return true
	}
	return false
}

// toggleSelect selects or deselects the row under the cursor and moves down.
func (m Model) toggleSelect() (tea.Model, tea.Cmd) {
	prev := m.cursor
	if s := m.current(); s != nil {
		if m.selected[s.Key()] {
			delete(m.selected, s.Key())
		} else {
			m.selected[s.Key()] = true
		}
		m.cursor++
	}
	return m.afterMove(prev)
}

// selectShown selects every row of the list, or deselects them when all are
// already selected.
func (m Model) selectShown() (tea.Model, tea.Cmd) {
	all := true
	for _, idx := range m.view {
		all = all && m.selected[m.all[idx].Key()]
	}
	for _, idx := range m.view {
		if all {
			delete(m.selected, m.all[idx].Key())
		} else {
			m.selected[m.all[idx].Key()] = true
		}
	}
	return m, nil
}

// clearSelection empties the selection of the active tab and says so.
func (m *Model) clearSelection() {
	n := 0
	switch m.tab {
	case tabMemories:
		n, m.mem.list.selected = len(m.mem.list.selected), map[string]bool{}
	case tabOrphans:
		n, m.orph.list.selected = len(m.orph.list.selected), map[string]bool{}
	default:
		n, m.selected = len(m.selected), map[string]bool{}
	}
	if n == 0 {
		m.info("nothing selected")
		return
	}
	m.info(fmt.Sprintf("selection cleared (%d)", n))
}

// afterMove scrolls the list to the cursor and refreshes the preview when the
// cursor left row prev.
func (m Model) afterMove(prev int) (tea.Model, tea.Cmd) {
	m.clampScroll()
	if m.cursor != prev {
		m.exchanges = initialExchanges
		return m.preview(true)
	}
	return m, nil
}

func (m Model) listKey(key string) (tea.Model, tea.Cmd) {
	prev := m.cursor
	m.navigate(key, len(m.view), m.listRows())
	return m.afterMove(prev)
}

func (m Model) previewKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "g", "home":
		return m.previewTop()
	case "G", "end":
		m.vp.GotoBottom()
		return m, nil
	}
	if key == "up" || key == "k" || key == "pgup" || key == "ctrl+u" {
		if next, cmd, ok := m.loadMore(); ok {
			return next, cmd
		}
	}
	var cmd tea.Cmd
	m.vp, cmd = m.vp.Update(msg)
	return m, cmd
}

// previewTop scrolls the preview to the start of the conversation, first
// rendering every exchange when older ones are still hidden.
func (m Model) previewTop() (tea.Model, tea.Cmd) {
	if m.hidden == 0 || m.loading || m.current() == nil {
		m.vp.GotoTop()
		return m, nil
	}
	m.prevLines = m.vp.TotalLineCount()
	m.loadingMore, m.toTop = true, true
	m.exchanges = max(m.sec.exchTotal, m.exchanges+1)
	return m.preview(false)
}

// loadMore starts rendering older exchanges when the preview is at its top and
// some are still hidden.
func (m Model) loadMore() (tea.Model, tea.Cmd, bool) {
	if !m.vp.AtTop() || m.hidden == 0 || m.loading || m.current() == nil {
		return m, nil, false
	}
	m.prevLines = m.vp.TotalLineCount()
	m.loadingMore = true
	m.exchanges += moreExchanges
	next, cmd := m.preview(false)
	return next, cmd, true
}

func (m Model) inputKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	if m.mode == modeRename {
		return m.renameKeyPress(msg, key)
	}
	if m.tab != tabSessions {
		return m.otherInputKey(msg, key)
	}
	switch key {
	case "esc":
		m.searchBack()
		m.mode = modeNormal
		m.input.Blur()
		m.recompute()
		return m.preview(false)
	case "enter":
		m.mode = modeNormal
		m.input.Blur()
		q := strings.TrimSpace(m.input.Value())
		if m.textDepth {
			cmd := m.startSearch(q)
			return m, cmd
		}
		m.query = q
		m.recompute()
		return m.preview(false)
	case "tab":
		m.textDepth = !m.textDepth
		m.query = ""
		if !m.textDepth {
			m.query = m.input.Value()
			m.searchQuery, m.searchHits, m.searching = "", nil, false
		}
		m.recompute()
		return m.preview(true)
	}
	return m.searchEdit(msg)
}

// searchEdit feeds an edit of the search prompt to the input; on the titles
// depth the list is filtered as the text changes.
func (m Model) searchEdit(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if !m.textDepth {
		m.query = m.input.Value()
		m.recompute()
		pc := m.requestPreview(true)
		return m, tea.Batch(cmd, pc)
	}
	return m, cmd
}

// openSearch opens the search prompt on the depth of the active search; esc
// restores the search active now.
func (m Model) openSearch() (tea.Model, tea.Cmd) {
	m.prevSearch = searchSnap{m.query, m.searchQuery, m.searchHits, m.searching}
	m.textDepth = m.searchQuery != ""
	m.mode = modeSearch
	if m.textDepth {
		m.input.SetValue(m.searchQuery)
	} else {
		m.input.SetValue(m.query)
	}
	return m, m.input.Focus()
}

// searchBack restores the search saved when the prompt opened.
func (m *Model) searchBack() {
	s := m.prevSearch
	m.query, m.searchQuery, m.searchHits, m.searching = s.query, s.text, s.hits, s.searching
}

// startSearch runs the full-text search of q in the background; an empty q
// clears the search.
func (m *Model) startSearch(q string) tea.Cmd {
	m.query = ""
	if m.searchStop != nil {
		m.searchStop()
		m.searchStop = nil
	}
	if q == "" {
		m.searchQuery, m.searchHits, m.searching = "", nil, false
		m.recompute()
		return m.requestPreview(false)
	}
	m.searchQuery, m.searchHits, m.searching = q, nil, true
	m.recompute()
	sessions := slices.Clone(m.all)
	parent := m.cfg.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := context.WithCancel(parent)
	m.searchStop = stop
	return func() tea.Msg {
		hits, big := store.SearchContentCounted(ctx, sessions, q)
		stop()
		return searchDoneMsg{query: q, hits: hits, tooLarge: big}
	}
}

func (m Model) startResume() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() {
		return m, nil
	}
	s := m.current()
	if s == nil {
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
	bin, err := m.claudeBin()
	if err != nil {
		m.fail(store.ShortErr(err))
		return m, nil
	}
	m.Resume = &ResumeTarget{ID: s.ID, Cwd: s.Cwd, Bin: bin}
	m.quit = true
	return m, tea.Quit
}

// startDelete plans the delete of the selection, or of the row under the
// cursor when nothing is selected, and opens the confirmation.
func (m Model) startDelete() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() || m.refuseWhileRescanning() {
		return m, nil
	}
	if m.lockBusy() {
		return m, nil
	}
	var picked []store.Session
	for _, s := range m.all {
		if m.selected[s.Key()] {
			picked = append(picked, s)
		}
	}
	m.delSelection = len(picked) > 0
	if !m.delSelection {
		if s := m.current(); s != nil {
			picked = append(picked, *s)
		}
	}
	shown := make(map[string]bool, len(m.view))
	for _, i := range m.view {
		shown[m.all[i].Key()] = true
	}
	m.plans, m.skipped, m.delHidden, m.delFuture = nil, nil, 0, 0
	m.delRecent = map[string]time.Duration{}
	// Planning walks every picked session's files, so it runs off the update
	// loop; the dialog opens when the plans arrive, unless esc or another
	// delete request superseded them (planGen).
	m.planGen++
	m.planning, m.planDone, m.planTotal = true, 0, 0
	return m, m.startPlan(picked, shown)
}

// deletePlannedMsg carries the plans of a delete batch; shown holds the keys
// the list showed when d was pressed.
type deletePlannedMsg struct {
	gen   int
	res   store.BatchResult
	err   error
	shown map[string]bool
}

// afterDeletePlanned opens the confirmation with the plans of the current
// request; the result of a superseded one is dropped.
func (m Model) afterDeletePlanned(msg deletePlannedMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.planGen || !m.planning {
		return m, nil
	}
	m.planning = false
	// The confirmation opens only where d was pressed and while nothing else
	// took over the screen or started writing meanwhile.
	if m.mode != modeNormal || m.tab != tabSessions || m.job != nil {
		return m, nil
	}
	if msg.err != nil {
		m.fail(store.ShortErr(msg.err))
		return m, nil
	}
	m.skipped = msg.res.Skipped
	for _, e := range msg.res.Entries {
		s := e.Plan.Session
		m.plans = append(m.plans, e.Plan)
		m.delFuture += e.Future
		if e.Recent {
			m.delRecent[s.Key()] = e.Age
		}
		if !msg.shown[s.Key()] {
			m.delHidden++
		}
	}
	if len(m.plans) == 0 {
		if len(m.skipped) == 1 && m.skipped[0].LiveFile != "" {
			m.fail(liveRefusal(m.skipped[0], "delete"))
		} else {
			m.fail("nothing to delete: live sessions cannot be removed")
		}
		return m, nil
	}
	m.mode = modeConfirm
	return m, nil
}

// confirmKey handles the delete confirmation: y confirms, n and esc cancel and
// every other key is ignored.
func (m Model) confirmKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "y", "n", "esc":
	default:
		return m, nil
	}
	switch m.tab {
	case tabMemories:
		return m.memConfirmKey(key)
	case tabOrphans:
		return m.orphConfirmKey(key)
	}
	m.mode = modeNormal
	if key != "y" {
		m.info("delete cancelled")
		return m, nil
	}
	if !m.beginWrite(!m.cfg.DryRun) {
		return m, nil
	}
	plans, dry, dir, ctx := m.plans, m.cfg.DryRun, m.cfg.ClaudeDir, m.jobCtx()
	return m, m.job.run(func() tea.Msg {
		done := deleteDoneMsg{removed: map[string]bool{}, planned: len(plans), dry: dry}
		if dry {
			return done
		}
		for i, p := range plans {
			if ctx.Err() != nil {
				done.notRun = len(plans) - i
				break
			}
			res, err := store.DeleteChecked(dir, p)
			if res.SharedKept {
				done.sharedKept++
			}
			done.freed += res.Freed
			if res.Gone {
				done.gone++
			}
			if err != nil {
				done.errs = append(done.errs, store.ShortErr(err))
			}
			// A session whose transcript is gone leaves the list even when part of
			// its data could not be removed.
			if _, serr := os.Lstat(p.Session.JSONLPath); errors.Is(serr, fs.ErrNotExist) {
				done.removed[p.Session.Key()] = true
				done.removedIDs = append(done.removedIDs, p.Session.ID)
			}
		}
		return done
	})
}

// afterDelete drops the removed sessions, puts the cursor on the nearest
// surviving row and reports the outcome.
func (m Model) afterDelete(msg deleteDoneMsg) (tea.Model, tea.Cmd) {
	m.endWrite()
	if msg.dry {
		m.info(fmt.Sprintf("dry run: %d session(s) would be deleted, nothing removed", msg.planned))
		return m, nil
	}
	if len(msg.removed) > 0 {
		m.dropSessions(msg.removed, msg.removedIDs)
		clear(m.selected)
	}
	deleted := len(msg.removed) - msg.gone
	switch {
	case msg.notRun > 0:
		m.fail(fmt.Sprintf("aborted: deleted %d of %d sessions, freed %s; %d not processed, %d failed",
			deleted, msg.planned, HumanSize(msg.freed), msg.notRun, len(msg.errs)))
	case len(msg.errs) == 0:
		m.ok(fmt.Sprintf("deleted %d %s, freed %s", deleted, plural(deleted, "session", "sessions"), HumanSize(msg.freed)))
	default:
		m.fail(fmt.Sprintf("deleted %d of %d sessions, freed %s; %d failed: %s",
			deleted, msg.planned, HumanSize(msg.freed), len(msg.errs), strings.Join(msg.errs, "; ")))
	}
	if msg.sharedKept > 0 {
		m.message += "; shared data kept: another session uses it"
	}
	m.message += goneNote(msg.gone)
	return m.preview(false)
}

// nearestKept returns the key at or after position pos that survives, else the
// closest one before it, or "" when none does.
func nearestKept(keys []string, pos int, gone map[string]bool) string {
	for i := max(pos, 0); i < len(keys); i++ {
		if !gone[keys[i]] {
			return keys[i]
		}
	}
	for i := min(pos, len(keys)) - 1; i >= 0; i-- {
		if !gone[keys[i]] {
			return keys[i]
		}
	}
	return ""
}

// preview requests the preview of the current session; it exists so the
// mutated model and the returned command are sequenced explicitly.
func (m Model) preview(debounce bool) (tea.Model, tea.Cmd) {
	switch m.tab {
	case tabMemories:
		return m.showMemory()
	case tabOrphans:
		return m.showOrphan()
	case tabStats:
		m.setContent("")
		m.statsClamp()
		return m, nil
	}
	cmd := m.requestPreview(debounce)
	return m, cmd
}

// unavailable reports whether a session cannot be redacted or renamed
// now: it is live, or its files changed within store.RecentWindow.
func (m Model) unavailable(s store.Session) bool {
	return s.Live || store.RecentlyModified(m.cfg.ClaudeDir, s)
}

// skipReason names why unavailable holds for s.
func (m Model) skipReason(s store.Session) string {
	if s.Live && s.LiveFile != "" {
		return "treated as live, " + s.LiveFile + " not checkable"
	}
	if s.Live {
		return "live"
	}
	return "recently modified"
}
