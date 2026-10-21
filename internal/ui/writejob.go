package ui

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// writeBusy is the answer to every key that would start a second write, or end
// the program, while a write job runs.
const writeBusy = "a write is in progress; wait for it to finish (ctrl+c again within 2 s to abort after the current file)"

// abortWindow is how long after the first ctrl+c a second one aborts the job.
const abortWindow = 2 * time.Second

// writeJob is the single destructive action that may run at a time: a
// redaction, a deletion, a rename or an export. ctx is checked by the job
// between files and cancelled by stop; lock is the cross-process write lock
// it holds.
type writeJob struct {
	ctx   context.Context
	stop  context.CancelCauseFunc
	lock  *store.Lock
	armed time.Time // when the first ctrl+c of an abort was pressed
	done  chan struct{}
	once  sync.Once
}

// errAborted is the cause of a job cancelled by ctrl+c, a stop signal or the
// program's end.
var errAborted = errors.New("aborted by the user")

// abort cancels the job; it may be called more than once.
func (j *writeJob) abort() { j.stop(errAborted) }

// finish marks the job's work as ended; FinishWrite waits for it.
func (j *writeJob) finish() { j.once.Do(func() { close(j.done); j.stop(nil) }) }

// run wraps the command of the job so finish is called when it returns.
func (j *writeJob) run(f func() tea.Msg) tea.Cmd {
	return func() tea.Msg {
		defer j.finish()
		return f()
	}
}

// finishWait bounds how long FinishWrite waits for a job that does not stop.
var finishWait = 30 * time.Second

// FinishWrite asks the write job that is still running, if any, to stop after
// its current file and waits until it has returned, for at most finishWait;
// main calls it on the final model so the process rarely ends in the middle of
// a file. It returns a message when the job did not stop in time, which main
// prints.
func (m Model) FinishWrite() string {
	if m.job == nil {
		return ""
	}
	m.job.abort()
	select {
	case <-m.job.done:
		return ""
	case <-time.After(finishWait):
		return "a write job did not stop within " + finishWait.String() + "; exiting anyway, the file it was working on may be incomplete"
	}
}

// signalMsg reports that the process was asked to stop (SIGTERM, SIGHUP or an
// interrupt that did not arrive as a key).
type signalMsg struct{}

// beginWrite claims the write job slot. With locked it also takes the
// cross-process lock and refuses when another cc-resume holds it. On refusal
// it sets the message and returns false.
func (m *Model) beginWrite(locked bool) bool {
	if m.refuseWhileWriting() {
		return false
	}
	var lk *store.Lock
	if locked {
		var err error
		path := m.cfg.LockFile
		if path == "" {
			path = store.LockPath(m.cfg.ClaudeDir)
		}
		if lk, err = store.TryLock(path); err != nil {
			m.fail(err.Error())
			return false
		}
	}
	ctx, stop := context.WithCancelCause(context.Background())
	m.job = &writeJob{ctx: ctx, stop: stop, lock: lk, done: make(chan struct{})}
	return true
}

// endWrite frees the write job slot and drops its lock.
func (m *Model) endWrite() {
	if m.job != nil {
		m.swept = m.job.lock.Swept()
		m.job.lock.Release()
		m.job.finish()
		m.job = nil
		m.writeGen++
	}
}

// refuseWhileWriting says so and returns true while a write job runs; every
// destructive action, resume and quit checks it first, because they would race
// the job's writes or end the process in the middle of one.
func (m *Model) refuseWhileWriting() bool {
	if m.job == nil {
		return false
	}
	m.info(writeBusy)
	return true
}

// quitNow ends the program unless a write job runs.
func (m Model) quitNow() (tea.Model, tea.Cmd) {
	if m.refuseWhileWriting() {
		return m, nil
	}
	m.quit = true
	return m, tea.Quit
}

// interrupt handles ctrl+c: it quits when no write runs; during a write the
// first press explains, and a second one within abortWindow cancels the job
// after its current file and quits once it returns.
func (m Model) interrupt() (tea.Model, tea.Cmd) {
	if m.job == nil {
		m.quit = true
		return m, tea.Quit
	}
	now := m.now()
	if !m.job.armed.IsZero() && now.Sub(m.job.armed) <= abortWindow {
		m.job.abort()
		m.quitAfter = true
		m.info("aborting after the current file; quitting when the write has finished")
		return m, nil
	}
	m.job.armed = now
	m.info(writeBusy)
	return m, nil
}

// afterSignal handles a stop request from the operating system: it quits at
// once when no write runs, else cancels the job after its current file and
// quits when it returns.
func (m Model) afterSignal() (tea.Model, tea.Cmd) {
	if m.job == nil {
		m.quit = true
		return m, tea.Quit
	}
	m.job.abort()
	m.quitAfter = true
	m.info("stop requested; quitting when the write has finished")
	return m, nil
}

// jobCtx is the context handed to a job goroutine: the running job's, or a
// context that never ends when there is none (a dry run).
func (m *Model) jobCtx() context.Context {
	if m.job == nil {
		return context.Background()
	}
	return m.job.ctx
}

// StopMsg is the message main sends when the process receives a stop signal.
func StopMsg() tea.Msg { return signalMsg{} }

// rescanBusy is the answer to a write that would race a running rescan.
const rescanBusy = "a rescan is running; try again when it is done"

// refuseWhileRescanning says so and returns true while a rescan runs: its
// result would bring back what the write removes or renames.
func (m *Model) refuseWhileRescanning() bool {
	if !m.rescanning {
		return false
	}
	m.info(rescanBusy)
	return true
}

// goneNote is the part of a result message that counts the items another
// process had already removed, or "" when there were none.
func goneNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("; %d %s already gone", n, plural(n, "was", "were"))
}

// sweepNote is the part of a result message that reports the leftover
// redaction temporary files the write lock removed, or "" when it removed
// none. info, ok and fail append it to the first message after the job ended.
func (m *Model) sweepNote() string {
	n := m.swept
	m.swept = 0
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("; removed %d leftover temp %s", n, plural(n, "file", "files"))
}

// lockBusy refuses to open a dialog for a destructive action while another
// cc-resume holds the write lock; the lock itself is taken when the action is
// confirmed. A dry run takes no lock, and a lock that cannot be created is
// reported when the action starts.
func (m *Model) lockBusy() bool {
	if m.cfg.DryRun {
		return false
	}
	path := m.cfg.LockFile
	if path == "" {
		path = store.LockPath(m.cfg.ClaudeDir)
	}
	if err := store.ProbeLock(path); errors.Is(err, store.ErrLocked) {
		m.info(err.Error())
		return true
	}
	return false
}
