# AGENTS.md

cc-resume: Go + Bubble Tea v2 TUI to browse, resume, export, redact and permanently delete Claude Code sessions in `~/.claude`, plus memory/orphan cleanup, stats and secret scanning. User-facing behaviour: `README.md`; screens, flows and every message: `docs/ux-flows.md`; storage layout and safety mechanisms: `docs/internals.md`.

Deletion and redaction are permanent and run on the user's real data. Every rule below exists because breaking it can delete, corrupt or leak something; keep each check when refactoring.

## Layout
- `main.go`: flags (`--project` narrows `--delete`/`--redact` to one project), `--list`, `--delete`, `--redact`, `--version`, TUI start, `claude --resume` via `exec_unix.go` / `exec_windows.go` (`child.go` runs the Windows child), stop signals (`signals_*.go`, `trapStop`).
- `internal/store`: scan + index cache (`cache.go`), session status/rules/chain, delete plans and path checks, rename, memories, orphans, stats, liveness (`live.go`, `domains.go`, `proc*_*.go`), team/task references (`teamrefs.go`), secret-scan driver and cache, redaction driver (`redact.go`), write lock (`lock.go`), redaction temp sweep (`sweep.go`, `ProbeLock`, `removeCounting`), `errtext.go` (`ShortErr`), `parallel.go` (`forEach`).
- `internal/ui`: Bubble Tea model, tabs, views, dialogs, mouse, context bar (`context.go`), help overlay and one-line help (`help.go` is the authoritative key list), write job (`writejob.go`).
- `internal/transcript`: jsonl to renderable items (Markdown, highlighting, tool summaries); `styles.go` owns chroma style lookups.
- `internal/export`: Markdown/HTML writers; secrets always masked.
- `internal/secrets`: detector rules, keyword engine (`engine.go`), masking, hashing, scanning, redaction by atomic replacement (`redact.go`).
- `internal/safeio`: opening regular files without following symlinks (`O_NOFOLLOW`, Lstat check), bounded whole-file reads (`ReadRegularLimited`) and a file's device, inode and link count.
- `internal/datefmt`: the only place dates are formatted.
- `internal/textsafe`: strips terminal control characters from transcript-derived text.
- `install.sh`, `install.ps1`, `scripts/release.sh`, `scripts/packages.sh`, `.github/workflows/`: installer, release build, Homebrew/Scoop packaging, CI.

## Build, test and release
- Podman via the Makefile only, no host Go: `make build`, `make test`, `make vet`, `make lint`, `make fmt`, `make crossvet`, `make race`, `make release`, `make tidy`. The Go version is pinned (`toolchain` in `go.mod`, `IMAGE` in the Makefile); change both together.
- One package: `make test PKG=./internal/ui`. Rewrite goldens: `make test PKG=./internal/ui TESTARGS=-update` (same for `./internal/export`); review the golden diff before keeping it.
- `make lint` runs golangci-lint (`.golangci.yml`) for linux, darwin and windows. Every `//nolint` names its linter and says why.
- `make race` runs the tests under the race detector (`CGO_ENABLED=1`). Run it before finishing when touching goroutines, background jobs, caches or file writes.
- `make release` builds the binaries and `SHA256SUMS` into `dist/` with `scripts/release.sh`, the same script the release workflow runs: static (`CGO_ENABLED=0`), `-trimpath`, empty build id, reproducible byte for byte.
- Releases: pushing a tag `vX.Y.Z` runs `.github/workflows/release.yml`: the full CI on the tagged commit, the build, a build-provenance attestation and a GitHub release with generated notes (a tag with `-` is a pre-release). Run by hand it is a dry run that only uploads the files as an artifact.
- A stable tag then commits the Homebrew formula (`Formula/cc-resume.rb`) and the Scoop manifest (`bucket/cc-resume.json`) written by `scripts/packages.sh` to main (this repository is its own tap and bucket) and installs the release with `install.sh` (Linux, macOS), `install.ps1`, Homebrew and Scoop. Never edit those two files by hand.
- `install.sh` (the `curl | sh` Linux and macOS installer) and `install.ps1` (the Windows `irm | iex` installer) are served from the `main` branch, not from the release, so a fix needs no new tag; they download the binaries and `SHA256SUMS` from the release and must keep working with the asset names of every published release, and the `installer` CI jobs test them on each OS (`install.sh` also with shellcheck). Keep `install.sh` POSIX `sh` with the whole body inside `main`, called on the last line, and `install.ps1` compatible with Windows PowerShell 5.1 with its body in one function.

## Dependencies
- Runtime dependencies are the Charm stack (`bubbletea`, `bubbles`, `lipgloss`, `glamour`, `x/ansi`, `x/term`), `chroma`, `goldmark` and `golang.org/x/sys`. Prefer the standard library; a new dependency needs a reason that the standard library and these cannot cover.
- No cgo in release builds; only `make race` enables it.
- `govulncheck` runs in CI; Dependabot updates modules weekly and actions monthly.
- `retry-infra.yml` re-runs the failed jobs of a `ci` or `release` run once when a runner failed (a failed or cancelled job with no step, or a runner error annotation) and no job failed on its own; it never checks out code.
- `dependabot-merge.yml` squash-merges a Dependabot pull request and deletes its branch after `ci` passes on its head commit, unless its commit metadata lists a major update or someone else pushed to it; it never checks out pull request code, because it holds a write token.

## Hard rules

### Test isolation
- Tests and manual runs never touch the real `~/.claude`: copy fixtures to a temp dir and pass `--claude-dir` or `Config.ClaudeDir`.
- Test fixtures containing secrets are generated at runtime, never committed.
- Test packages that write fresh fixture files set `store.RecentWindow = 0` in `TestMain`; the tests of the recency guard enable it themselves. Store tests also keep proven pid domains in memory (`domainsFile`).
- Tests call `t.Parallel()` unless they change package state (the test hooks `afterLockOpen`, `beforeAppend`, `afterLinkReplaced`, ..., `RecentWindow`, `now`, `domainsFile`, `livePollInterval`, `SetHashKey`, process limits) or measure time. `internal/store` stays serial because most of its tests do. A new hook means its tests must not be parallel.
- Timing tests compare growth on a larger input (`growth`, `maxLinearGrowth` in `secrets/hardening_test.go`), never an absolute duration, and skip their timing part under the race detector.
- UI tests set `Config.StaticCursor` so no blink timers appear in output.

### Secrets and privacy
- Never store, log or print cleartext. Keep only the masked form and the keyed hash (HMAC-SHA256 under the per-install `secrets.key`, `store/hashkey.go`; masks follow `secrets.Mask`). Cleartext stays inside `internal/secrets`; results and errors carry counts and rule names only.
- A running secret scan pins the hash key (`pinHashKey`): a scan for another cache directory waits for it to end, and scans without a cache pin too.
- Cache privacy: the cache directory is `0700` and every cache file `0600` (`ensurePrivateDir`, `writeCacheFile`).
- Every transcript-derived metadata field that is cached or shown goes through `cleanText` or `cleanLine` at parse time (`store/scan.go`): first and last prompt, titles including `custom-title.json`, branch, version, PR, cwd (`cleanPath`, which keeps runs of spaces), stub record types, memory name, description, type and body, subagent type, name and description. Strip with `textsafe` first, then `maskText`, never the reverse: a control character inside a key hides it from the detector. The exporter's `clean` does the same, so nothing downstream (list, dialogs, `--list`, tmux window name, export file name) can show an unmasked value. A new such field must be masked there too.
- Linked session ids (`ContinuedIn`, `ForkOf`) are kept only when `ValidSessionID` holds.
- Bump `cacheVersion` (`store/cache.go`) when parsed or cached fields change; likewise `secretsCacheVersion` for the secrets cache. Both caches also store `secrets.RuleSetID()` (a hash of the rule patterns, keywords, windows and masks), so a rule change rebuilds them; a change to a `Validate` or `Extend` function alone needs a version bump.

### Secret detection
- Scanner and redactor read every string of a line, keys and duplicate keys included, through `secrets.lineMatches`; only encoded data (`signature`, base64 `data`) is skipped, never a field because of its name.
- The detector engine (`secrets/engine.go`) must return exactly what each rule's reference matcher (`Rule.find`, the regexp over the text or its keyword windows) returns, and `lineMayMatch` exactly what `lineMayMatchRef` does; `TestEngineMatchesReference` and `FuzzEngineMatchesReference` enforce it. A rule the engine cannot prove safe stays on the plain regexp (`TestEngineModes` lists the mode of each rule); a rule whose keyword lies inside the match needs `back` and `starts`.

### Terminal and export output
- Text derived from transcripts, memory files or directory names is passed through `internal/textsafe` (`Strip`, `Line`, `OneLine`) before it is stored in a model field or printed; the interface passes its final view through `textsafe.KeepSGR`. Sanitize the input of glamour and chroma, not their styled output.
- Every chroma style lookup goes through `transcript.ChromaStyle`, which first lets glamour register its style: chroma's registry is an unlocked map.
- HTML export: a link or autolink keeps its `href` only without a scheme or with `http`, `https` or `mailto` (`export.linkAllowed`, `safeLinks`), and every page carries a Content-Security-Policy that forbids scripts and network loads.
- An export directory inside the Claude directory is refused (`store.PathInside`).
- A session id reaches a command line (copied resume command, `exec`, tmux) only after `store.ValidSessionID`, and the copied command quotes it, the directory and the claude path with `shellQuote` or `psQuote` (which doubles every PowerShell quote character, U+2018 to U+201B included); `execClaude` and tmux get separate arguments, never a shell string.

### File reads
- Anything that reads a transcript opens it through `safeio.OpenRegular`, so a FIFO, device or symlink named `*.jsonl` is never read.
- Any other file under the Claude directory is read whole only through `safeio.ReadRegularLimited` (1 MiB for small JSON files, 4 MiB for memory files). The only `os.ReadFile` left is `/proc/<pid>/stat`, and `installCopy` opens a temporary file the redactor created itself.
- Lines over `store.MaxLine` (32 MiB) are skipped and counted in the preview, search and export.
- Directory listings use `os.ReadDir` (`store/fsutil.go`: `childPaths`, `matchingPaths`, `projectDirs`, `transcriptPaths`), never `filepath.Glob` over a path that contains the Claude directory, because its name may hold glob metacharacters.

### Paths and containment
- The Claude directory is always absolute (`NormalizeClaudeDir`, `DefaultClaudeDir`: an empty value or a failed home lookup is an error).
- Paths use `filepath`, never a literal `/`; containment checks go through `store/pathutil.go` (symlink-resolved through the longest existing prefix, case-insensitive on macOS and Windows).
- Containment treats the resolved targets of `projects`, `file-history`, `session-env`, `tasks` and `teams` as part of the Claude directory only when the symlink is directly inside it (`containmentRoots`); a link anywhere deeper never counts.
- Any write to a file (redaction, rename, index rewrite) first requires a regular, non-symlink file whose `EvalSymlinks` path lies inside the symlink-resolved path of a directory the session itself owns (`regularFileInside`, `resolvedRoots` in `store/safefile.go`); a lexical `within` check is never enough.
- The redaction temp sweep and memory paths are confined to `containmentRoots(claudeDir)`; directory removal goes through `os.RemoveAll` only, which never follows a symlink.

### Writes and identity
- Write-time identity: the plan records each file's device and inode; a write opens the file with `internal/safeio` (Lstat regular, `O_NOFOLLOW`, fstat compared with the Lstat), compares identity and link count with the plan, and skips the file (`changed since planning`) on any mismatch. `Run` also re-checks that the owning sessions are still not live before each file.
- Memory file removal and the `custom-title.json` rewrite follow the same rule: memory plans record device and inode in `Target`, and the title file is opened with `safeio.OpenRegular` and compared before the rename. The `MEMORY.md` rewrite compares identity (`os.SameFile`), size and mtime before its rename.
- Rename checks both targets before writing: the transcript is opened for appending and the title file is prepared; the title file is replaced first and restored when the append fails.
- Every temporary file is created with `os.CreateTemp` in the target directory, never under a fixed name.

### Redaction
- Redaction never writes a file in place. It only touches regular files from `ownedPaths` inside the Claude directory, refuses live sessions, never writes a file whose lines would not stay valid JSON or would still hold the value (no partial rewrite of a file), and replaces through a temporary file and an atomic rename keeping permissions and mtime.
- On Windows the original is closed after the last identity check and the name compared once more before the rename (`releaseBeforeRename`): Windows cannot rename over an open file.
- Hard links: a hard-linked file is redacted only when all its links (device and inode compared, `fileIdentity` in `store/links.go`) are scanned files of non-live sessions redacted in the same batch (`PlanRedact`). It is built once, and each link name is then replaced by its own fresh copy through a rename (`secrets.RedactTarget`, `replaceLinked`): the original stays open, its link count and each link's identity are checked right before replacing, and afterwards its link count must be 0. The links stop sharing an inode, and every intermediate state is a valid file.
- Temporaries are named `.cc-resume-redact-<random>` (`store.RedactTempPrefix`, mode 0600) and hold partly redacted copies. `store.TryLock` on a `.cc-resume.lock` path sweeps them (`SweepRedactTemps`, `Lock.Swept`) before it returns, because the lock holder is the only possible writer: only regular files (never symlinks) in project directories, `<session>/subagents`, `<session>/tool-results` (recursive) and `file-history/<id>` (recursive) are removed, with `ReadDir` only, and UI and CLI results report `removed N leftover temp files` when N > 0. A new place where redaction creates temporaries must be added to `eachRedactTemp`.
- The Orphans tab lists the temporaries older than `orphanMinAge` as `OrphanTemp` (red `may contain cleartext secrets` note); `checkTempSafe` and the lock guard their deletion.
- The redaction progress and `RedactResult.Checked` count the same files.

### Deletion and ownership
- Anything that deletes goes through the plan, `CheckSafe`-style path checks and the live-session refusal. Deletion is permanent; keep every check.
- A session copy is identified by `Session.Key()` (project directory and id) in selections, plans and CLI arguments (`<projectdir>/<id>`), never by id alone.
- Batch planning goes through `store.PlanDeleteBatch`, which reads the live state and the id index once and plans the sessions in parallel (`forEach`, results in input order); it must stay equal to one `PlanDelete` per session (`TestPlanDeleteBatchMatchesSinglePlans`). In the TUI it runs off the update loop (`deletePlannedMsg`, `planGen`).
- `Delete` recomputes ownership of shared data right before removing it, keeps it when a project directory could not be listed (`ownership.SharedUnknown`), and reports the bytes it actually removed (`DeleteResult.Freed`). `DeleteChecked` refuses a plan whose session files changed after planning (`Plan.Newest`, `ErrChangedSincePlan`).
- `tasks/session-<8hex>` and `teams/session-<8hex>` are also owned by every transcript that references them (`team_name`, `<name>@session-<8hex>`; `teamRefsIn`, `parsed.TeamRefs`) and by any running process when they were modified after its start (`Liveness.InUse`): after `/clear` a process keeps using the entries of its former id. Delete keeps them then (`Plan.SharedKept`).
- Orphan detection treats an unreadable `projects/` as an error, never as "no sessions". A project directory symlink whose target cannot be reached counts as unreadable (`projectDirsCounted`), a dangling `projects/` link is an error, orphans are never deleted while no transcript exists (`ErrNoSessions`), and an orphan modified after its scan is kept.
- Memory deletion skips a project whose index or files changed within `RecentWindow`.
- Results count already-removed items apart (`DeleteResult.Gone`, `MemoryResult.Gone`, `OrphanResult.Gone`), and `Freed` is only what this process removed (`removeCounting`, `removePlannedFile`); an index row or memory file that is already gone is not a failure.

### Liveness and recency
- Liveness fails closed: writes use `store.LiveCheck`, which returns `ErrLivenessUnknown` when `sessions/` cannot be listed or a pid file of a running pid cannot be parsed. `LiveSessions` is for display only. A pid out of range (`pidInRange`) is never alive.
- A record whose `pidDomain` is not proven to be this machine's (a running process whose start matches its record proves it; proven domains are remembered in `pid-domains.json` in the cache directory) counts as live and is reported in `Liveness.Unverified` / `Session.LiveFile`. The UI marks it `◐` (`StatusMaybeLive`) and every refusal names the pid file (`store.LiveReason`, `ui.liveRefusal`), so it is never presented as a real live session.
- Recency guard: redact and rename refuse a session whose transcript or owned files changed within `store.RecentWindow` (`store.RecentlyModified`, `ErrRecent`), because `sessions/<pid>.json` is the only liveness signal. Viewing and export are never refused; delete only warns (`store.RecentAge`, the dialog and `--delete` warning) while still refusing live sessions. The guard looks at the superset of what a delete may remove (tasks and teams included) and ignores files dated more than `store.ClockSkew` in the future.

### Locking, jobs and cancellation
- Every destructive action (delete, memory and orphan delete, redact, rename) holds the advisory write lock (`store.TryLock` on `store.LockPath(claudeDir)`, the file `.cc-resume.lock` inside the Claude directory so it covers every process using it), in the TUI and in the CLI. An empty path or a lock file that cannot be created is `ErrNoLock` and the action is refused; a lock file replaced between opening and locking is retried three times.
- `store.ProbeLock` checks the lock without sweeping or creating the file; dialogs call it to fail early (`another cc-resume is writing; try again when it is done`), and the real `TryLock` stays at confirm.
- Read-only scans never lock. `--dry-run` never modifies Claude data and takes no lock (nothing is created in the Claude directory); exports are the exception, they only write into the export directory.
- Delete, rename, redact and the memory and orphan deletes are refused while a rescan runs, and `writeGen` makes a rescan that started before a write ended run again.
- In the TUI exactly one write job runs at a time (`writeJob` in `ui/writejob.go`): while it runs the process is never exec'd or exited (quit, resume, tmux, ctrl+z and ctrl+c are refused or turned into a cancel that takes effect between files), and stop signals go through the model, not through the program's own handler.
- Long jobs take a `context.Context` as first parameter (`RedactPlan.Run`, `Redact`, `DeleteOrphansResult`, `ApplyMemoryPlanResult`, `ScanSecrets`, `SearchContentCounted`, `secrets.RedactTarget`) and check it between files or lines, never inside a write; a cancelled redaction returns `secrets.ErrCancelled` wrapping the cause. The TUI's write job owns a cancel-cause context (`writeJob.ctx`, `Model.jobCtx`), the CLI gets one from `trapStop`, and `Config.Context` ends the background scans when the program quits.
- `PlanRedact` does its per-session work in parallel and merges in batch order.

### Interface consistency
- Keys that act on a session first run `Model.sessionKey` (`ui/stale.go`), which re-checks the transcript and drops vanished rows (`session no longer exists`).
- Messages shown to the user pass through `store.ShortErr` (base name plus a short phrase, no full path).
- Every sort ends with `store.TieBefore` (project directory, then id).
- Tab and preview help lines stay at most 120 cells and within the screen width, dropping less essential keys first (`fitHelp`; test-enforced). Keep `help.go` in sync with key handling and `docs/ux-flows.md` in sync with what the screen shows.
- Format dates only via `internal/datefmt`. Measure and pad widths with `glyphSlot` and `ansi` width, never `len`.

### Platforms
- cc-resume ships for Linux, macOS and Windows; CI tests all three natively. OS-specific code lives in files with a `//go:build` tag (`main`: `exec_*.go`, `signals_*.go`; `store`: `proc_*.go`, `procstart_*.go`, `proccreated_*.go`, `lock_*.go`; `safeio`: `safeio_*.go`), and unix-only syscalls (`syscall.Kill`, `syscall.Exec`, ...) never appear outside `//go:build !windows` files.
- Platform-dependent behaviour takes an injected GOOS or path so it is unit-tested on Linux. A test that relies on Unix behaviour (permission bits, removing an open file, `*` in file names, case-sensitive `filepath`) adapts or skips on Windows with a stated reason.

## Conventions
- All repository text in English: code, comments, commit messages, file names.
- Comments describe current behaviour and the one constraint needed to change it safely, in at most two sentences; no history or alternatives.

## Definition of done
1. `make fmt`.
2. `make vet`, `make crossvet` and `make lint` (all three OSes).
3. `make test`; when goldens changed, `TESTARGS=-update` and a reviewed diff.
4. `make race` when goroutines, background jobs, caches, locks or file writes changed.
5. A detector rule changed: `TestEngineMatchesReference` and the fuzz target (`make test PKG=./internal/secrets TESTARGS="-run=NONE -fuzz=FuzzEngineMatchesReference -fuzztime=60s"`).
6. Parsed or cached fields changed: `cacheVersion` / `secretsCacheVersion` bumped.
7. Behaviour or keys changed: `help.go`, `README.md` and `docs/ux-flows.md` updated; a safety mechanism changed: `docs/internals.md` updated.
