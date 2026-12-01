// Command cc-resume browses, resumes, redacts and permanently deletes Claude Code sessions.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"cc-resume/internal/store"
	"cc-resume/internal/textsafe"
	"cc-resume/internal/ui"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// stdout is where the CLI modes print; tests replace it.
var stdout io.Writer = os.Stdout

// version is set at link time with -ldflags "-X main.version=...".
var version = "dev"

// lockPath overrides the write lock file that --delete and --redact hold while
// they write; empty means store.LockPath of the Claude directory. Tests set it.
var lockPath string

// lockFile is the lock file for claudeDir.
func lockFile(claudeDir string) string {
	if lockPath != "" {
		return lockPath
	}
	return store.LockPath(claudeDir)
}

// errStopSignal is the cause of a CLI write stopped by a signal.
var errStopSignal = errors.New("stop signal received")

// stopCause is errStopSignal carrying the signal that stopped the write.
type stopCause struct{ sig os.Signal }

func (stopCause) Error() string          { return errStopSignal.Error() }
func (c stopCause) Is(target error) bool { return target == errStopSignal }

// exitError is an error that ends the process with a specific exit code.
type exitError struct {
	err  error
	code int
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// exitCode is the process exit code for err: the code of an exitError, else 1.
func exitCode(err error) int {
	var ee *exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	return 1
}

// stopExit marks err, the failure of a write that ctx may have stopped, with
// the conventional 128+signal exit code when a signal caused it.
func stopExit(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	cause := context.Cause(ctx)
	if cause == nil || !errors.Is(cause, errStopSignal) {
		return err
	}
	code := 130
	var c stopCause
	if errors.As(cause, &c) {
		code = signalExitCode(c.sig)
	}
	return &exitError{err: err, code: code}
}

// trapStop returns a context that is cancelled by the first signal of
// stopSignals; while it is installed the signals no longer end the process,
// so --delete and --redact finish the current file and then return. release
// removes the trap.
func trapStop() (ctx context.Context, release func()) {
	ctx, cancel := context.WithCancelCause(context.Background())
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, stopSignals...)
	go func() {
		for sig := range ch {
			cancel(stopCause{sig})
		}
	}()
	return ctx, func() {
		signal.Stop(ch)
		close(ch)
		cancel(nil)
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cc-resume:", textsafe.OneLine(store.ShortErr(err)))
		os.Exit(exitCode(err))
	}
}

// usage prints the description, examples and flags of fs to its output.
func usage(fs *flag.FlagSet) {
	fmt.Fprint(fs.Output(), `cc-resume browses, resumes, redacts and permanently deletes Claude Code sessions.

Usage: cc-resume [flags] [session-id...]

Examples:
  cc-resume                                       open the session browser
  cc-resume --list                                print the session table and exit
  cc-resume --delete --dry-run <id>               show what deleting a session would remove
  cc-resume --delete --yes --project <dir> <id>   delete a session of one project
  cc-resume --redact --dry-run <id>               show what redaction would change
  cc-resume --claude-dir <dir>                    use another Claude data directory

Without a terminal on stdout, cc-resume prints the table like --list.
Exit codes: 0 success, 1 error, 2 bad flags, 130 stopped by interrupt.

Flags:
`)
	fs.PrintDefaults()
}

// startMode is what cc-resume does when neither --delete nor --redact is given.
type startMode int

const (
	modeTUI startMode = iota
	modeList
)

// startupMode picks the table over the interface when --list is given or
// stdout is not a terminal. Bubble Tea reads keys from /dev/tty when stdin is
// not a terminal, so only stdout decides.
func startupMode(list, stdoutTTY bool) startMode {
	if list || !stdoutTTY {
		return modeList
	}
	return modeTUI
}

func run() error {
	claudeDirArg := flag.String("claude-dir", "", "Claude Code data directory (default: $CLAUDE_CONFIG_DIR, then ~/.claude)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	list := flag.Bool("list", false, "print the session table to stdout and exit")
	del := flag.Bool("delete", false, "delete the sessions given as arguments (ids or unique id prefixes); needs --dry-run or --yes")
	redact := flag.Bool("redact", false, "redact secrets in the sessions given as arguments (ids or unique id prefixes); needs --dry-run or --yes")
	yes := flag.Bool("yes", false, "confirm a non-interactive --delete or --redact")
	dry := flag.Bool("dry-run", false, "never change anything; print what a delete or redaction would do")
	theme := flag.String("theme", "auto", "color theme: auto, dark or light")
	noCache := flag.Bool("no-cache", false, "ignore and do not write the index cache")
	noSecrets := flag.Bool("no-secrets", false, "skip the secret scan")
	project := flag.String("project", "", "with --delete or --redact: only match sessions of this project, given as a project directory name or the session working directory")
	exportDir := flag.String("export-dir", "", "directory for exported sessions (default: the launch directory)")
	claudeBin := flag.String("claude-bin", "", "claude executable used to resume sessions (default: $CLAUDE_BIN, then claude in PATH)")
	noAnim := flag.Bool("no-anim", false, "no spinner animation or success flash (also off when not on a terminal); progress bars stay")
	noColorFlag := flag.Bool("no-color", false, "no colors, only text attributes (bold, reverse, faint); also on when NO_COLOR is set to any non-empty value or CLICOLOR is 0")
	noMouse := flag.Bool("no-mouse", false, "no mouse capture, so the terminal's own text selection works")
	flag.Usage = func() { usage(flag.CommandLine) }
	flag.Parse()
	if *showVersion {
		fmt.Fprintln(stdout, "cc-resume", version)
		return nil
	}

	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == "claude-dir" })
	dir, err := claudeDirFlag(*claudeDirArg, given)
	if err != nil {
		return err
	}
	claudeDir := &dir
	if err := checkExportDir(dir, *exportDir); err != nil {
		return err
	}
	opt := store.Options{ClaudeDir: *claudeDir, CacheFile: store.DefaultCacheFile()}
	if *noCache {
		opt.CacheFile = ""
	}
	scanned, err := store.ScanDetailed(opt)
	if err != nil {
		return err
	}
	sessions := scanned.Sessions

	table := !*del && !*redact && startupMode(*list, term.IsTerminal(os.Stdout.Fd())) == modeList
	if table && !*noSecrets {
		store.ScanSecrets(context.Background(), sessions, store.SecretOptions{CacheFile: secretsCache(*noCache)}, func(e store.SecretEvent) {
			for i := range sessions {
				if sessions[i].Key() == e.Key {
					sessions[i].Secrets = len(e.Report.Findings)
				}
			}
		})
	}
	switch {
	case table:
		printList(sessions)
		return nil
	case *del && *redact:
		return fmt.Errorf("--delete and --redact cannot be combined")
	case *del:
		ctx, release := trapStop()
		defer release()
		return stopExit(ctx, deleteCLI(ctx, *claudeDir, sessions, flag.Args(), *project, *dry, *yes))
	case *redact:
		ctx, release := trapStop()
		defer release()
		return stopExit(ctx, redactCLI(ctx, *claudeDir, sessions, flag.Args(), *project, *dry, *yes, opt.CacheFile, secretsCache(*noCache)))
	}

	dark := true
	switch *theme {
	case "dark":
	case "light":
		dark = false
	case "auto":
		if d, ok := darkFromColorFGBG(os.Getenv("COLORFGBG")); ok {
			dark = d
		} else {
			dark = lipgloss.HasDarkBackground(os.Stdin, os.Stdout)
		}
	default:
		return fmt.Errorf("unknown theme %q", *theme)
	}
	noColor := noColorRequested(*noColorFlag, os.Getenv)
	cwd, _ := os.Getwd()
	// bg ends the background scans once the interface has quit, so their
	// caches are saved merged instead of being cut off by the exit.
	bg, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()
	model := ui.New(ui.Config{Context: bg, ClaudeDir: *claudeDir, CacheFile: opt.CacheFile, Secrets: !*noSecrets, SecretsCache: secretsCache(*noCache), Dark: dark, Paint: *theme != "auto", NoColor: noColor, NoMouse: *noMouse, Profile: colorProfile(noColor, os.Stdout, os.Environ()), DryRun: *dry, Cwd: cwd, ExportDir: *exportDir, ClaudeBin: *claudeBin,
		LockFile: lockPath, Unreadable: scanned.Unreadable, NoAnim: *noAnim || !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd())}, sessions)
	// Stop signals go through the model, which finishes a running write before
	// it quits; the program's own handler would end the process at once.
	prog := tea.NewProgram(model, tea.WithoutSignalHandler())
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, stopSignals...)
	defer signal.Stop(sigs)
	go func() {
		for range sigs {
			prog.Send(ui.StopMsg())
		}
	}()
	final, err := prog.Run()
	stopBackground()
	if fm, ok := final.(ui.Model); ok {
		if msg := fm.FinishWrite(); msg != "" {
			fmt.Fprintln(os.Stderr, "cc-resume:", msg)
		}
	}
	if err != nil {
		return err
	}
	if fm, ok := final.(ui.Model); ok && fm.Resume != nil {
		return resume(fm.Resume)
	}
	return nil
}

// noColorRequested reports whether colors are off: --no-color, NO_COLOR set to
// any non-empty value (https://no-color.org) or CLICOLOR set to 0
// (https://bixense.com/clicolors).
func noColorRequested(flagSet bool, getenv func(string) string) bool {
	return flagSet || getenv("NO_COLOR") != "" || getenv("CLICOLOR") == "0"
}

// colorProfile is the terminal color profile of out: Ascii when colors are
// off, else detected from the environment.
func colorProfile(noColor bool, out io.Writer, environ []string) colorprofile.Profile {
	if noColor {
		return colorprofile.ASCII
	}
	return colorprofile.Detect(out, environ)
}

// darkFromColorFGBG reads the background of a COLORFGBG value ("fg;bg" or
// "fg;default;bg"): palette entries 0-6 and 8 are dark, 7 and 9-15 light. ok
// is false when the value is absent or not understood.
func darkFromColorFGBG(v string) (dark, ok bool) {
	parts := strings.Split(v, ";")
	if len(parts) < 2 {
		return false, false
	}
	n, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil || n < 0 || n > 15 {
		return false, false
	}
	return n <= 6 || n == 8, true
}

// resume starts `claude --resume <id>` in the session's working directory:
// it replaces the process where the OS allows it, else runs a child (see the
// execClaude files).
func resume(t *ui.ResumeTarget) error {
	return execClaude(t.Bin, t.Cwd, t.ID)
}

func printList(sessions []store.Session) {
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATUS\tLAST ACTIVE\tMSGS\tSIZE\tSECRETS\tPROJECT\tTITLE")
	for _, s := range sessions {
		status := "-"
		if st := s.Status(); st != store.StatusNormal {
			status = st.String()
		}
		title := listTitle(s.Title)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\t%s\t%s\n", textsafe.OneLine(s.ID), status, ui.FormatTime(s.LastActive),
			s.Messages, ui.HumanSize(s.Bytes), secretCell(s.Secrets), textsafe.OneLine(ui.TildePath(s.Cwd)), title)
	}
	_ = tw.Flush() // stdout errors surface when the process exits
}

// listTitleWidth is the width in terminal cells of the title column of --list.
const listTitleWidth = 80

// listTitle is title on one line, cut to listTitleWidth cells with an ellipsis.
func listTitle(title string) string {
	return ansi.Truncate(textsafe.OneLine(title), listTitleWidth, "…")
}

func deleteCLI(ctx context.Context, claudeDir string, sessions []store.Session, args []string, project string, dry, yes bool) error {
	if len(args) == 0 {
		return fmt.Errorf("--delete needs at least one session id")
	}
	if !dry && !yes {
		return fmt.Errorf("--delete needs --dry-run or --yes")
	}
	if !dry {
		lock, err := store.TryLock(lockFile(claudeDir))
		if err != nil {
			return err
		}
		defer lock.Release()
		if n := lock.Swept(); n > 0 {
			fmt.Fprintf(stdout, "removed %d leftover temp %s\n", n, plural(n, "file", "files"))
		}
	}
	var picked []store.Session
	for _, a := range args {
		s, err := matchSession(sessions, a, project)
		if err != nil {
			return err
		}
		if err := refuseLive(s); err != nil {
			return err
		}
		picked = append(picked, s)
	}
	batch, err := store.PlanDeleteBatch(claudeDir, picked, sessions)
	if err != nil {
		return err
	}
	if len(batch.Skipped) > 0 {
		return refuseLive(batch.Skipped[0])
	}
	var plans []store.Plan
	recent := 0
	for _, e := range batch.Entries {
		p := e.Plan
		plans = append(plans, p)
		fmt.Fprintf(stdout, "%s  %s\n", textsafe.OneLine(p.Session.ID), textsafe.OneLine(p.Session.Title))
		for _, t := range p.Targets {
			fmt.Fprintf(stdout, "  %9s  %s\n", ui.HumanSize(t.Size), textsafe.OneLine(t.Path))
		}
		fmt.Fprintf(stdout, "  %9s  total\n", ui.HumanSize(p.Total()))
		switch {
		case p.Unreadable > 0:
			fmt.Fprintf(stdout, "  shared data kept: %d project %s could not be read\n", p.Unreadable, plural(p.Unreadable, "directory", "directories"))
		case p.OtherCopy:
			fmt.Fprintln(stdout, "  shared data kept: another copy of this session exists")
		case p.SharedKept:
			fmt.Fprintln(stdout, "  shared data kept: tasks or teams in use by another session")
		}
		if e.Recent {
			fmt.Fprintf(stdout, "  modified %s ago\n", ui.Age(e.Age))
			recent++
		}
		if n := e.Future; n > 0 {
			fmt.Fprintf(stdout, "  %d %s a timestamp in the future (clock skew): not treated as recent\n", n, plural(n, "file has", "files have"))
		}
	}
	if recent > 0 {
		fmt.Fprintln(stdout, ui.RecentWarning(recent))
	}
	if dry {
		fmt.Fprintln(stdout, "dry run: nothing removed")
		return nil
	}
	var freed int64
	failed := 0
	for i, p := range plans {
		if ctx.Err() != nil {
			fmt.Fprintf(stdout, "freed %s in total\n", ui.HumanSize(freed))
			return fmt.Errorf("interrupted: %d of %d sessions not processed", len(plans)-i, len(plans))
		}
		res, err := store.DeleteChecked(claudeDir, p)
		freed += res.Freed
		if err != nil {
			fmt.Fprintf(stdout, "failed %s, freed %s: %s\n", textsafe.OneLine(p.Session.ID), ui.HumanSize(res.Freed), textsafe.OneLine(store.ShortErr(err)))
			failed++
			continue
		}
		if res.Gone {
			fmt.Fprintf(stdout, "%s was already gone\n", textsafe.OneLine(p.Session.ID))
			continue
		}
		fmt.Fprintf(stdout, "deleted %s, freed %s\n", textsafe.OneLine(p.Session.ID), ui.HumanSize(res.Freed))
		if res.SharedKept {
			fmt.Fprintln(stdout, "  shared data kept: another session uses it")
		}
	}
	if len(plans) > 1 || failed > 0 {
		fmt.Fprintf(stdout, "freed %s in total\n", ui.HumanSize(freed))
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d sessions could not be deleted completely", failed, len(plans))
	}
	return nil
}

func secretsCache(noCache bool) string {
	if noCache {
		return ""
	}
	return store.DefaultSecretsCacheFile()
}

func secretCell(n int) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprint(n)
}

// redactCLI redacts the secrets of the default rule set in the named sessions
// with the same checks as the interface; it prints counts per file and never
// a value.
func redactCLI(ctx context.Context, claudeDir string, sessions []store.Session, args []string, project string, dry, yes bool, indexCache, secretsCache string) error {
	if len(args) == 0 {
		return fmt.Errorf("--redact needs at least one session id")
	}
	if !dry && !yes {
		return fmt.Errorf("--redact needs --dry-run or --yes")
	}
	if !dry {
		lock, err := store.TryLock(lockFile(claudeDir))
		if err != nil {
			return err
		}
		defer lock.Release()
		if n := lock.Swept(); n > 0 {
			fmt.Fprintf(stdout, "removed %d leftover temp %s\n", n, plural(n, "file", "files"))
		}
	}
	var targets []store.Session
	for _, a := range args {
		s, err := matchSession(sessions, a, project)
		if err != nil {
			return err
		}
		if err := refuseUnavailable(claudeDir, s); err != nil {
			return err
		}
		if !slices.ContainsFunc(targets, func(t store.Session) bool { return t.Key() == s.Key() }) {
			targets = append(targets, s)
		}
	}
	opt := store.RedactOptions{Rules: store.DefaultRedactRules(), DryRun: dry, IndexCache: indexCache, SecretsCache: secretsCache}
	values, files, changed, failed, notRun, checked := 0, 0, 0, 0, 0, 0
	plan := store.PlanRedact(claudeDir, targets, sessions)
	for i, r := range plan.Run(ctx, opt) {
		s := targets[i]
		fmt.Fprintf(stdout, "%s  %s\n", textsafe.OneLine(s.ID), textsafe.OneLine(s.Title))
		if r.Err != "" {
			fmt.Fprintf(stdout, "  failed: %s\n", textsafe.OneLine(r.Err))
			failed++
			continue
		}
		for _, f := range r.Changed {
			fmt.Fprintf(stdout, "  %6d  %s  %s\n", f.Values, textsafe.OneLine(store.WhereLabel(f.File)), ruleCounts(f.ByRule))
		}
		for _, f := range r.Failed {
			fmt.Fprintf(stdout, "  failed  %s: %s\n", textsafe.OneLine(store.WhereLabel(f.File)), textsafe.OneLine(f.Err))
		}
		for _, w := range r.Warnings {
			fmt.Fprintf(stdout, "  warning: %s\n", textsafe.OneLine(w))
		}
		if note := store.SkipText(r.Skipped, r.OutsideLinks); note != "" {
			fmt.Fprintf(stdout, "  skipped: %s\n", note)
		}
		if len(r.Changed) > 0 {
			changed++
		}
		values += r.Values()
		files += len(r.Changed)
		checked += r.Checked
		failed += len(r.Failed)
		notRun += r.Skipped[store.SkipCancelled]
	}
	verb := "redacted"
	if dry {
		verb = "dry run: would redact"
	}
	fmt.Fprintf(stdout, "%s %d values in %d files (%d sessions; %d files checked)\n", verb, values, files, changed, checked)
	if hint := plan.Hint(); hint != "" {
		fmt.Fprintln(stdout, hint)
	}
	if notRun > 0 {
		return fmt.Errorf("interrupted: %d files not processed; the others are complete, run it again for the rest", notRun)
	}
	if failed > 0 {
		return fmt.Errorf("%d files or sessions failed and were left unchanged", failed)
	}
	return nil
}

// ruleCounts formats per-rule counts in detector order.
func ruleCounts(by map[string]int) string {
	var parts []string
	for _, name := range store.SortedRules(allOn(by)) {
		parts = append(parts, fmt.Sprintf("%s×%d", name, by[name]))
	}
	return strings.Join(parts, " ")
}

func allOn(by map[string]int) map[string]bool {
	on := map[string]bool{}
	for k := range by {
		on[k] = true
	}
	return on
}

// claudeDirFlag resolves the Claude directory: the --claude-dir value when the
// flag was given (an empty value is refused, a relative one made absolute),
// else the default.
func claudeDirFlag(value string, given bool) (string, error) {
	if given {
		return store.NormalizeClaudeDir(value, os.UserHomeDir)
	}
	return store.DefaultClaudeDir()
}

// checkExportDir refuses an explicit export directory inside the Claude
// directory; an empty one means the launch directory, which the interface
// checks when it exports.
func checkExportDir(claudeDir, exportDir string) error {
	if exportDir != "" && store.PathInside(claudeDir, exportDir) {
		return errExportInsideClaude
	}
	return nil
}

var errExportInsideClaude = errors.New("export directory is inside the Claude directory")

// matchSession resolves an id or a unique prefix of at least 8 characters, or
// <projectdir>/<id> to pick one copy of an id that exists in several project
// directories. A non-empty project (a project directory name or a session
// working directory, see inProject) restricts the match the same way; the
// project directory is also given in a scoped argument only when it agrees.
func matchSession(sessions []store.Session, a, project string) (store.Session, error) {
	proj, ref, scoped := "", a, false
	if before, after, ok := strings.CutLast(a, "/"); ok {
		proj, ref, scoped = before, after, true
	}
	var match []store.Session
	for _, s := range sessions {
		if scoped && s.ProjectDir != proj {
			continue
		}
		if project != "" && !inProject(s, project) {
			continue
		}
		if s.ID == ref || (len(ref) >= 8 && strings.HasPrefix(s.ID, ref)) {
			match = append(match, s)
		}
	}
	if len(match) == 1 {
		return match[0], nil
	}
	if len(match) > 1 && sameID(match) {
		dirs := make([]string, len(match))
		for i, s := range match {
			dirs[i] = s.ProjectDir
		}
		slices.Sort(dirs)
		return store.Session{}, fmt.Errorf("%q exists in %d project directories (%s); name one as <projectdir>/<id> or pass --project <dir>",
			a, len(match), strings.Join(dirs, ", "))
	}
	if project != "" {
		return store.Session{}, fmt.Errorf("%q matches %d sessions in project %q", a, len(match), textsafe.OneLine(project))
	}
	return store.Session{}, fmt.Errorf("%q matches %d sessions", a, len(match))
}

// inProject reports whether s belongs to project: its project directory name,
// or its working directory, with or without a trailing separator.
func inProject(s store.Session, project string) bool {
	if s.ProjectDir == project {
		return true
	}
	return s.Cwd != "" && filepath.Clean(s.Cwd) == filepath.Clean(project)
}

// sameID reports whether all sessions have one id, kept in different project
// directories.
func sameID(list []store.Session) bool {
	for _, s := range list {
		if s.ID != list[0].ID {
			return false
		}
	}
	return true
}

// refuseLive refuses a live session.
func refuseLive(s store.Session) error {
	if s.Live {
		return fmt.Errorf("session %s %s; refusing", textsafe.OneLine(s.ID), store.LiveReason(s))
	}
	return nil
}

// refuseUnavailable refuses a session that is live or whose files changed
// within store.RecentWindow.
func refuseUnavailable(claudeDir string, s store.Session) error {
	if err := refuseLive(s); err != nil {
		return err
	}
	if store.RecentlyModified(claudeDir, s) {
		return fmt.Errorf("session %s: %w", textsafe.OneLine(s.ID), store.ErrRecent)
	}
	return nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
