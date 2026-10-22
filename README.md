# cc-resume

cc-resume is a terminal interface for the conversations Claude Code keeps in `~/.claude`. It lets you browse every session you have ever had, read any of them without starting Claude, resume the one you want in the right directory, export it, rename it, and, when the pile has grown too large, delete sessions for good. It is written in Go on top of Bubble Tea v2 and ships as a single static binary.

**Deletion is permanent.** There is no trash and no undo. Every destructive action asks for confirmation first, refuses sessions that are still running, and can be rehearsed with `--dry-run`, but once you confirm, the files are gone.

## Why it exists

`claude --resume` offers a picker, but it is a poor tool once you have more than a handful of sessions. Titles are truncated, nothing tells you how large a conversation is or how many real messages it holds, you cannot read what is inside before committing to it, and there is no way to get rid of the dozens of abandoned, empty or superseded sessions that pile up. Meanwhile the data behind them keeps growing: transcripts, subagent logs, tool outputs and file-edit snapshots add up to gigabytes without ever announcing themselves.

cc-resume answers those problems in one place. Sessions are shown as a sortable table with date, project, title, message count and on-disk size. A preview pane renders the transcript next to the list as you move. Sessions that are live, empty, or continued elsewhere carry a marker. Selection, rules and a permanent delete remove everything a session owns, and nothing else. A secret scanner flags sessions in which a credential was pasted or printed, so you can find them before you share or keep a transcript.

## What Claude Code stores, and how cc-resume reads it

Everything lives under `~/.claude` (`%USERPROFILE%\.claude` on Windows; `$CLAUDE_CONFIG_DIR` when set, or override it with `--claude-dir`). cc-resume reads these parts:

- `projects/<encoded-cwd>/<session-id>.jsonl` is the transcript: one JSON record per line. The directory name is the working directory with its path separators replaced, which is lossy, so cc-resume takes the real working directory from the `cwd` fields of the records: the first one whose encoding matches the directory name, since a session can `cd` elsewhere along the way and Claude Code finds it again only from the original directory. The name is decoded only when the transcript records no `cwd` at all, and the last recorded directory is kept in the index. Title, first and last prompt, timestamps, message counts, git branch, version, cost and compaction count are all derived from these records. A title is the custom title if there is one, else the AI-generated title, else the first prompt.
- `projects/<encoded-cwd>/<session-id>/` is the session directory. It holds `subagents/agent-*.jsonl` (transcripts of subagents the session launched), `tool-results/` (large tool outputs spilled to files) and sometimes a `custom-title.json`.
- `file-history/<session-id>/` holds snapshots of files Claude edited, and `session-env/<session-id>/` holds per-session environment data.
- `tasks/session-<first 8 id characters>/` and `teams/session-<first 8 id characters>/` hold task lists and agent teams. They are named after a short id prefix, which is why cc-resume only attributes them to a session when the prefix is unambiguous and, for teams, the team's `config.json` names that session as its lead.
- `projects/<encoded-cwd>/memory/` holds the memory files Claude writes for a project, with a `MEMORY.md` index.
- `sessions/<pid>.json` records running Claude processes. A session counts as live when such a file names it and the process still exists. While the interface runs it re-reads this small directory every 3 seconds (also under `--no-anim`), so the live marks, the header of the session under the cursor and the resume, delete and redact refusals follow Claude processes that start or stop; nothing else is rescanned and the preview is not re-rendered. Between polls the program is idle.

Records the parser does not recognise are ignored, so newer Claude Code versions do not break the listing. A transcript with no user, assistant, system or attachment record at all is treated as a stub.

Scanning a large history would be slow if every transcript were parsed on each start, so cc-resume keeps an index cache. An entry is reused as long as the file's size and modification time are unchanged. The cache lives in the per-user cache directory under `cc-resume/` (`~/.cache` honouring `XDG_CACHE_HOME` on Linux, `~/Library/Caches` on macOS, `%LocalAppData%` on Windows): `index.json` for parsed session metadata and `secrets.json` for secret-scan results. The cache directory is created with mode `0700` and every file in it with `0600` (an existing directory or file is tightened on the next write), because the index holds text taken from transcripts. That text is masked before it is cached: titles, first and last prompts go through the secret detectors at parse time, so the cache, the list, the dialogs, `--list`, tmux window names and export file names only ever contain the masked form. The secrets cache holds only masked forms and keyed hashes, never a cleartext value: the hash is an HMAC-SHA256 under a random per-install 32-byte key kept in `secrets.key` next to the caches (mode `0600`, created atomically on first use; if it is deleted, readable by others or owned by someone else, a new one is generated and the secrets cache is rebuilt; a running scan keeps the key it started with and saves nothing if the key file changed meanwhile). Both caches also record a hash of the detector rule set, so changing the rules rebuilds them. `--no-cache` ignores and does not write either file, and deleting them is always safe.

Besides deletion, cc-resume modifies `~/.claude` in only three ways: renaming a session appends a record to its transcript, deleting memories rewrites the project's `MEMORY.md`, and the caches above are written to `~/.cache`. Destructive actions also create the empty lock file `~/.claude/.cc-resume.lock` (see below). Export writes into a directory of your choice.

## How the screen is organised

A tab bar runs along the top: **1 Sessions**, **2 Memories**, **3 Orphans** and **4 Stats**. Switch with the number keys or by clicking. Below it the context bar says what the list shows: the scope chips (or the input prompt while you type), then `N of M` rows with their size, then the selection (`✓ 4 selected (1.3 MiB), 1 hidden`). While a background job runs (the secret scan, a full-text search, loading the Memories, Orphans or Stats data, a redaction) a spinner and the job label appear there, with a small progress bar where the total is known (`⠋ scanning secrets 23/81`, `⠋ redacting 7/20 files`). Messages follow, green for success, red for errors and yellow for information; a success message flashes briefly in reverse video and eases back to plain green within about a second; a message stays until your next action, and mouse clicks clear it too. The help line at the bottom lists the keys that matter in the current state, including the input prompts and dialogs. `?` (or `F1`) opens a full overlay listing every key of the active tab; `Esc`, `?`, `q` or `F1` close it. With `--dry-run` a `DRY RUN` badge sits at the right end of the tab bar.

The Sessions tab is a list with a preview. On terminals at least 100 columns wide they sit side by side; on narrower ones they are stacked. `Tab` moves keyboard focus between them: with the list focused the arrows move the cursor, with the preview focused they scroll the transcript. Each pane shows `▲` and `▼` indicators on its border when there is more above or below, with a count, a percentage, or, in a transcript, how many older exchanges have not been loaded yet.

Each row of the list begins with a selection check mark, then a status marker:

- a green `●` means the session is live: a Claude process is running it right now;
- a grey `○` means it is empty (no real user prompt) or a stub (metadata records only);
- a blue `●` means it was continued: a later session that exists supersedes it;
- a red `⚠ N` shows that the secret scan found N distinct secret values in it.

The column headers `DATE`, `PROJECT` and `SIZE` are underlined and clickable. A click sorts by that column and a second click reverses the order; `s` cycles through date, size and project from the keyboard. Ties are broken by project directory and then id, so every instance lists equal rows in the same order.

Dates are written day first. The list uses `DD/MM HH:MM` for the current year and `DD/MM/YYYY` for older sessions; the preview and status texts use `DD/MM/YYYY HH:MM`, all in local time.

## Scope, cursor and selection

Three independent ideas drive the interface. The **scope** is which rows the list shows: the tab plus any narrowing criteria, each shown as a chip in the context bar and combined with AND. The **cursor** is the one row you look at and act on. The **selection** is a set of rows marked for a bulk action. Narrowing never selects and selecting never narrows. Single-row actions (`Enter`, `o`, `R`, `A`, `L`) use the cursor; `d`, `e` and `x` use the selection when there is one and the cursor row otherwise, and their dialogs say which ("Delete 6 selected sessions (2 not shown in the list)" or "Delete this session").

The criteria are `/` search (`search "waf"` or `text "waf"`), `p` project (chip `project ~/x/…`: the launch directory and everything below it), a project opened from Stats (chip `project ~/x`: exactly that project, the same grouping and row counts as Stats), `S` secrets and the `r` Filter dialog (`empty, >30d, <3 msgs`). `Esc` in the list clears every criterion at once and says which ones it cleared; it never touches the selection and never quits. `Esc` steps back one layer at a time: dialog, then input, then text selection, then subagent view, then scope.

## Finding and resuming a session

Suppose you remember working on a deployment script a few weeks ago but not where. Press `/` and type a word of the title or the project path; the prompt shows what is matched (title, project, prompts, branch, id), the list narrows as you type and the `N of M` count follows. `Enter` keeps the search, `Esc` goes back to the search that was active before you pressed `/`. If the word was only said inside the conversation, press `Tab` in the prompt to switch from `titles & metadata` to `full text`: `Enter` then searches the text of prompts and replies in every session in the background (the spinner and `searching…` in the context bar), and the list keeps only the sessions that contain it. Matching is by whitespace-separated words, all of which must appear, case-insensitive. To focus on where you are now, `p` limits the list to sessions of the directory you launched cc-resume from, and in the Stats tab `p` or `Enter` picks a project (or click it) to open it in Sessions with the project chip.

Move down the list and the preview follows. When you find the session, press `Enter`. cc-resume quits, changes to the session's working directory and replaces itself with `claude --resume <id>`, so Claude takes over your terminal as if you had run it yourself (Windows cannot replace a process, so there cc-resume runs claude as a child on the same console, waits for it and exits with its exit code). If you live in tmux, press `o` instead: the session opens in a new tmux window in its directory and cc-resume stays open, ready for the next one, and the row turns green once Claude has registered the process. Both are refused for a live session, and for one whose working directory no longer exists. The claude executable is the one named by `--claude-bin`, else `$CLAUDE_BIN`, else `claude` in PATH; nothing else is searched, and a configured path must be an existing executable file (on Windows: a file whose extension is listed in `%PATHEXT%`, which is appended when the path has none, so `claude` finds `claude.exe` or `claude.cmd`).

## Reading a long transcript

The preview has a compact header pinned above the scrolling transcript, followed by a `━` rule. At most three lines, each omitted when it has nothing to say: the working directory, git branch and full session id, where the directory gives way first (its beginning goes), then the branch, and the id is cut only when it does not fit alone; the API cost estimate, compaction count and pull request; and the number of subagents (`A`), chain links (`L`) and secret findings with their rules (`n/N`). A line that does not fit loses its rule list first, then its key hints, then is cut with `…`. In a pane under 12 rows only the first line is shown, and a stub session shows that line alone. The title is in the pane border, and the live, empty or continued status in the list marker and the status bar.

Below the header the preview renders the conversation as Markdown with syntax-highlighted code. It opens with the start of the last prompt at the top, so the newest exchange is what you read first (a conversation that ends sooner than a screenful stays aligned to the bottom, a short one starts at the top). To keep browsing fast it loads only the most recent exchanges; the indicator on the top border says how many older ones are waiting. Scroll up for more, or press `g` while the preview has focus to load everything and jump to the beginning, where the list of secret findings (rule, masked value, count, where) precedes the first exchange. `G` jumps to the end. Toggling the tool details or resizing the window keeps your place in the conversation.

Tool calls are collapsed to a short summary by default. `t` toggles the details: commands, arguments and results. Sessions that spawned subagents show how many in the header. `A` opens a picker of their transcripts; choose one to read it in place (its header shows the type, task, agent id and size, and it also opens at its last prompt), switch to another with `A` again, and press `Esc` to return to the parent session. Sessions are also chained: a session can be continued in another, or forked from one. `L` lists those relatives, both directions, and jumps to the one you pick. This is how you find out where a blue-marked session went on.

## Selecting and copying text

Drag with the left button inside a preview (Sessions, the subagent view, Memories or Orphans) to select text like in a terminal: the selection runs from where you pressed to where you are, across lines, and is drawn in reverse video over the existing colors. Releasing the button copies it as plain text: no colors, trailing spaces trimmed on every line, lines joined with newlines. The context bar says `copied 3 lines`, or `copied 12 characters` for a selection inside one line. Secrets stay masked, because the preview only ever contains the masked form. Dragging above or below the preview scrolls it while the pointer stays there; the wheel scrolls it too and the selection stays on its text. A double click selects and copies the word under the pointer, a triple click the whole line. A plain click copies nothing and clears the selection, and so does `Esc` (before it does anything else), changing the tab or the session, resizing the window, and anything that re-renders the preview with different content (`t`, loading older exchanges). A drag that starts outside a preview does nothing special.

The text goes to the terminal as an OSC 52 sequence, which carries no acknowledgement and is ignored by terminals that do not support it, and to the system clipboard through the first tool found for your platform: `wl-copy` (when `$WAYLAND_DISPLAY` is set), `xclip` or `xsel` (when `$DISPLAY` is set; they also fill the PRIMARY selection, so middle-click pastes on X11), `pbcopy` on macOS, and `powershell` (`Set-Clipboard`, read as UTF-8) or `clip` on Windows; `clip.exe` expects the console code page, so non-ASCII text may be garbled with it. When no tool is available the message is yellow, `copied via terminal (OSC 52); paste to check`, because OSC 52 is always sent but cannot be confirmed; a tool that fails reports `copy failed: <error>` in red. Konsole: hold `Shift` while dragging to get its native selection instead of cc-resume's.

`c` copies without selecting: on Sessions the command that resumes the session in its directory (`cd <cwd> && claude --resume <id>` with POSIX quoting; on Windows PowerShell syntax, as in Windows Terminal: `Set-Location -LiteralPath '<cwd>'; claude --resume <id>`, a single quote in the path doubled). When `--claude-bin` or `$CLAUDE_BIN` is set, its path replaces `claude` in the copied command, quoted for the shell (`& '<path>' --resume <id>` on Windows), on Memories the path of the memory file and on Orphans the path of the entry.

## Cleaning up

Disk use grows with every session, and most old ones have no value. cc-resume gives you three ways to pick what goes.

By hand, `Space` toggles the row under the cursor and moves on, `a` selects or deselects everything currently shown, so combined with a search you can take all sessions of one project in two keystrokes, and `u` clears the selection. The selection survives scope changes, sorting and tab switches (each tab has its own); when some selected rows are hidden by the scope the context bar says so (`✓ 6 selected (3.0 MiB), 2 hidden`), and the delete and export dialogs list them.

By filter, `r` opens the Filter dialog of combinable criteria: no real user prompt (including stubs), last activity older than N days, fewer than N messages, belonging to a given project, larger than N MiB, continued elsewhere, and containing secrets. A session must satisfy every enabled criterion. The dialog shows live how many sessions and how many MiB match. `Enter` applies the criteria as a scope chip: the list shows only the matches and the cursor goes to the first one, but nothing is selected. With no match the dialog stays open and says so; `Esc` closes it unchanged, and reopening it shows the criteria currently applied. Live sessions are counted but never listed by a filter. To act on the result, press `a` and then `d` or `e`.

Then press `d`. A confirmation lists what will be removed and how much space it frees; `y` confirms, `n` or `Esc` cancels and every other key is ignored. Afterwards the cursor moves to the nearest surviving row, and a partial failure reports how many sessions were deleted and how many failed. For each session the plan consists of:

- the transcript `<id>.jsonl` and the session directory `<id>/` (subagents and tool results);
- `file-history/<id>` and `session-env/<id>`;
- `tasks/session-<prefix>`, only when no other known session shares the prefix;
- `teams/session-<prefix>`, only under that same condition and when its `config.json` names this session as lead.

Nothing outside the session's own entries is touched. The safety checks are layered. Live sessions are skipped, shown in the dialog as skipped, and checked again immediately before removal. `sessions/<pid>.json` is the only liveness signal Claude Code leaves, so a session whose transcript or any file it owns was modified less than a minute ago may still be in use: redacting and renaming refuse it (`modified less than a minute ago; try again shortly`), while deleting includes it, marks it in the dialog (`· modified 12 s ago`) and warns (`N sessions were modified less than a minute ago; make sure no claude process is still using them`; `--delete` prints the same warning and proceeds); viewing, searching and exporting are never refused. Before the shared data (`file-history`, `session-env`, `tasks`, `teams`) is removed, ownership is recomputed from a fresh listing of the transcripts: if another session with the same id or the same 8-character prefix appeared after the plan was made, that data is kept and the result says `shared data kept: another session uses it`. The `tasks` and `teams` entries are also kept when another transcript references them (`team_name`, `<name>@session-<8hex>`) or a running claude process may use them, because after `/clear` a process keeps the entries of its former id (`shared data kept: tasks or teams in use by another session`). A session whose pid file names a process on another host or in a container, which cannot be checked from here, is treated as live: the list marks it with a yellow `◐`, and every refusal names the pid file so a stale one can be removed. A session id with an unusual shape is refused. A file whose modification time lies more than 5 minutes in the future is taken for clock skew: it does not make its session recent, and the dialog and `--delete` say `N files have a timestamp in the future (clock skew): not treated as recent`; the liveness check still applies. The dialog and `--delete` print what was actually removed (`deleted <id>, freed 1.2 MiB`), which is less than the plan when shared data was kept or a removal failed; a session whose transcript is gone leaves the list even when part of its data could not be removed. `--delete` and the interface keep symlinked top-level directories (`projects`, `file-history`, `session-env`, `tasks`, `teams` placed directly in the Claude directory) working: their resolved targets count as part of the Claude directory, a symlink anywhere deeper never does. Every path must lie strictly inside the Claude directory and carry the session id in its final component (or the `session-<prefix>` name), and this is verified once when the plan is made and again at removal time. Any failure is reported and the other sessions still proceed.

Data shared between copies is never taken along with one of them. When the same session id has a transcript in two project directories, `file-history/<id>`, `session-env/<id>` and the `tasks`/`teams` entries belong to both copies, so deleting one copy keeps them (the dialog and `--delete` say `shared data kept: another copy of this session exists`) and the size shown excludes them. The check, like the 8-character prefix check for `tasks`/`teams`, reads the names of every `*.jsonl` under `projects/`, so a transcript that failed to parse still counts as a claimant. When a project directory cannot be read at all, another copy may hide in it: the shared data is kept for every session, the dialog says `shared data kept: N project directories could not be read` and the context bar shows `N project dirs unreadable`.

To try it without risk, start with `--dry-run`: the `DRY RUN` badge stays in the tab bar, the dialogs work as usual, but nothing is removed, renamed or redacted and the result says what would have been. A dry run never modifies Claude data and takes no lock; exports are still written, because they only create files in the export directory.

Several cc-resume instances may run on the same Claude directory. Before `d`, `x`, `R`, `e`, `c`, `Enter`, `o`, `A` or `L` acts on a session, its transcript is checked again: when another process deleted it the message is `session no longer exists` and the row leaves the list (with a selection the vanished sessions are dropped, the message says `N no longer existed` and the rest goes on). Delete, redact, rename and the memory and orphan deletes also probe the write lock when they open their dialog and answer `another cc-resume is writing; try again when it is done` instead of opening it; the lock itself is taken when you confirm. Results count what another process had already removed apart, for sessions, memories and orphans: `deleted 2 sessions, freed 1.2 MiB; 1 was already gone`; the freed bytes are only what this process removed, and a memory file or index row that is already gone is not a failure. Messages name a file by its base name with a short reason (`file no longer exists`, `permission denied`, `not a regular file`), never by its full path. Every list sorts with a final tiebreak on project directory and then id, so two instances show the same order.

## Memories and orphans

The Memories and Orphans tabs follow the same model as Sessions: `/` search (`Enter` keeps, `Esc` reverts), `Space`/`a`/`u` selection, `d` with the confirmation above and `Esc` to clear the search. Keys that only make sense on Sessions answer "not available on Memories" instead of doing nothing.

The **Memories** tab lists the memory files Claude keeps per project, one row per file plus each project's `MEMORY.md` index. The preview shows the file's name, description and type, its body, which other memories it links to with `[[slug]]` (marked resolved or not) and which link back, and whether the index references it. The context bar counts files missing from the index and index rows that point to files that no longer exist; those broken rows appear as entries of their own so you can remove them. Selecting memories and pressing `d` first shows a plan: for each project, the files that will be deleted and the index lines that will be removed, printed as a diff. An index line that mentions a removed file next to other files is left untouched and listed as such. After `y`, the index is rewritten atomically and the files are removed; the rewrite is abandoned (and the files kept) when `MEMORY.md` is a symlink or when its size or modification time changed after it was read. The index file itself cannot be deleted.

The **Orphans** tab lists directories whose session no longer exists: task lists, teams, file-history, session-env and session data directories without a transcript. They are grouped by kind. `a` selects the whole group of the row under the cursor ("select group"). Entries belonging to a live or existing session never appear, and the check is repeated right before deletion; a `teams` entry whose `config.json` names an existing session as lead is not an orphan either. An entry changed in the last 10 minutes (the directory or any file in it) is not listed, because it may belong to a session being created; the context bar counts them as `N recent, skipped`. Confirmation shows entries and bytes per kind. Whether an entry has a session is decided from the transcripts listed under `projects/`; when `projects/` or one of its directories cannot be read, nothing is listed and the tab says `cannot read projects/: orphans not computed`, and the delete refuses for the same reason. A readable `projects/` without any transcript is a valid state: every candidate is then an orphan, and the delete dialog adds the line `no sessions exist; every entry is shown as orphan`. The kind `temp` lists the temporary files of an interrupted redaction one by one (see Redaction below), with a red `may contain cleartext secrets` note; they are deleted like the other orphans, with the same path check and lock.

## Stats

The **Stats** tab is a read-only page that answers where the space and the money went. It breaks the disk use of `~/.claude` into categories (transcripts, subagent transcripts, tool results, file-history, session-env, tasks and teams, memories, other, with orphans shown as a subset), ranks projects, and shows the last twelve months. `s` cycles the project ranking by size, cost or session count. Each section has its own hue (amber categories, blue projects, green months); every bar is one solid color and the shade steps from intense on the first row to soft on the last, following the displayed order and the active sort, with ramps for both dark and light themes. The page has no row cursor on purpose; `p` or `Enter` opens a picker of the projects in the current ranking order, with their sessions, size and cost. Typing filters it by a case-insensitive part of the project path, `Enter` opens the project in Sessions as the chip `project ~/x`, which matches exactly that project and not its subdirectories, and `Esc` closes the picker. Clicking an underlined project does the same without the picker. `Tab` does nothing here, and keys that belong to other tabs answer `not available on Stats`. The cost column is Claude Code's own estimate at API prices, taken from the cost records in the transcripts; it is not a bill, and sessions without such a record show `-`.

## Secret scanning

Transcripts are a good place for credentials to leak: an environment dump, a pasted config, a command output. At startup a background scan reads each session's transcript, its subagent transcripts, its tool-result files and the text files in its `file-history/<id>/` (binary and oversized files are skipped; findings there are labelled `file-history/<path>` and are listed, not jumpable), and reports progress in the context bar (`scanning secrets done/total`). Every string of a transcript line is scanned, including object keys, keys repeated within one object and fields such as `cwd`, `id`, `version` or `model`, with JSON escapes decoded and with the strings of a line joined by its structure, so `"AWS_SECRET_ACCESS_KEY":"…"` is seen as an assignment; very long strings are read in overlapping 1 MiB windows. Only encoded data is left out: a base64 run of 8192 characters or more under `signature` or `data`; any other string under those keys is scanned. A line longer than 32 MiB is skipped, counted and shown as `N lines too large to scan, skipped` (redaction refuses a file that has one). Only regular files are read: a FIFO, a device or a symlink, whatever its name, is ignored. Text files in UTF-16 (byte order mark, or NUL bytes at every second position) are decoded; other files with NUL bytes are binary and skipped. Only files that resolve, symbolic links followed, inside the session's own directories are read for it, so a symlinked subdirectory never attributes another session's files to it. It looks for AWS access key ids, secret keys and session tokens, PEM private keys, GitHub and GitLab tokens, Slack tokens, Anthropic and OpenAI keys, JWTs, credentials embedded in URLs, and generic `password`/`token`/`secret`/`api_key` assignments. Detectors check keywords, entropy and shape to discard placeholders, examples, UUIDs, hashes and identifiers, but heuristics can still produce false positives and false negatives.

Cleartext never leaves the scanner. A finding keeps the rule name, a masked form (the first and last four characters of a value of 32 or more characters, the first four and the last two of one with 20 to 31, and just the rule name for shorter values and private keys), a keyed hash (HMAC-SHA256) of the value, an occurrence count and the position. The preview and exports show only the masked form. The sessions with findings carry `⚠ N` (distinct values). In the preview `n` and `N` jump to the next and previous masked secret, `S` limits the list to sessions with secrets, and the Filter dialog can narrow to them. `--no-secrets` disables the scan; the interface then hides these features.

### Redacting secrets

`x` rewrites the files of the session under the cursor, or of the selection, so the values no longer appear in them. The dialog has one checkbox per rule that has findings, with the number of findings and sessions affected; every rule is on except `generic-assignment`, which has the highest false-positive rate. Below it, each session lists the files that would change, with the number of values. `Space` toggles the rule under the cursor, `↑↓` move, `y` applies, `n` or `Esc` cancels and every other key is ignored. Live and recently modified sessions are skipped and listed. Under `--dry-run` the same checks run and nothing is written.

**Redaction does not revoke credentials: they were already sent to the API. Rotate them.**

Each value is replaced by `[REDACTED:<rule>]` in the transcript, subagent transcripts, tool-result files and file-history snapshots of the session. Transcript lines are edited on their raw bytes, in the form Claude Code wrote them (JSON escapes of quotes, backslashes and newlines included), so every other line stays byte-identical. A line must still be valid JSON and must no longer contain the value after the edit; if any line of a file fails that check the whole file is left untouched and reported as failed, other files go on. Files are written to a temporary file next to the original and renamed over it, keeping permissions and modification time, and are rescanned afterwards. Nothing is ever rewritten in place: a file with several hard links is built once as a redacted temporary file, and then every link name is replaced by its own fresh copy through an atomic rename, so every intermediate state is a complete valid file and **the links stop sharing an inode afterwards** (the sessions that shared a snapshot now hold separate files). Right before replacing, the original file is checked, through its open handle, to have exactly the planned number of links, and every link name must still be the same regular file; a link that was created or replaced since planning makes the file be skipped (`changed since planning`), and a link outside the selection that appears next to the batch during the replacement is reported (`a link outside the selection appeared; it still holds the original content`). When the original's link count does not drop to zero but no other name of it is found next to the batch, which can happen on network and FUSE file systems, the files count as redacted (every link name was replaced and rescanned) and the result carries the warning `could not confirm that the original file was released`. If a replacement fails halfway, the links already replaced hold the redacted content, the others the intact original, and running the redaction again finishes the job. Every file is opened without following symlinks and must be the file (device and inode) that was planned, and its sessions must still not be live, or it is skipped. A value is replaced in one pass over the line however many distinct values it holds, and cancelling takes effect between lines. The redaction runs in the background: the dialog closes on `y`, the context bar shows `checking done/total files` with a progress bar and navigation keeps working. While any write runs (a redaction, a deletion, a memory or orphan delete, a rename or an export) `d`, `x`, `R`, `e`, `Ctrl+R`, `Enter`, `o` and `q` answer `a write is in progress; wait for it to finish (ctrl+c again within 2 s to abort after the current file)`, so the process is never ended or replaced in the middle of a file. A second `Ctrl+C` within 2 seconds cancels the job between files (the files not reached stay untouched, counted as `not processed (cancelled)`) and the program quits when it returns; `SIGTERM` and `SIGHUP` (on Windows the interrupt) do the same, and so do they for `--redact` and `--delete`, which finish the current file, print what was done and exit with an error. Every destructive action (delete, memory and orphan delete, redact, rename; not `--dry-run`) also holds an advisory lock on `.cc-resume.lock` inside the Claude directory (empty, mode `0600`, created on first use), in the interface and on the command line, so it covers every process that uses that directory whatever its cache directory or user; a second cc-resume that tries to write meanwhile says `another cc-resume is writing; try again when it is done`, and an action whose lock file cannot be created or kept in place is refused (`cannot create the write lock`). The file must be the regular file at that path after locking; a lock file that was replaced meanwhile is retried up to three times. Read-only scans and dry runs do not lock and create nothing in the Claude directory. Deleting, renaming, redacting and the memory and orphan deletes refuse to start while a rescan runs, and a rescan that started before a write finished is read again, so a deleted row never comes back. A value is replaced wherever it occurs in a line (object keys and repeated keys included) and in any JSON spelling, such as the escape `A` for `A`. UTF-16 text files are decoded, redacted and written back in the same encoding (byte order mark kept); one that does not round-trip is reported as failed. Only regular files that resolve, symbolic links followed, inside a directory the session itself owns are rewritten. Left out and reported as skipped, with a count and a reason but no path: a file reached through a symlink or a symlinked directory (`resolves outside the session's own files`, `not a regular file (symlink)`) and a hard-linked file with a link that is not a scanned file of a non-live session redacted in the same run (`hard-linked`, with how many links lie outside the selection), because rewriting it would leave that other name with the old content or touch a session that was not chosen. Claude Code hard-links file-history snapshots across sessions: select all the sessions that share such a file (or pass all their ids to `--redact`) and it is redacted once, every link included; otherwise the dialog, the result message and `--redact` say `N files are shared with sessions not selected; select them too to redact these files` and list those sessions' 8-character ids. The new file takes the owner (where the process may set it), permissions and modification time of the old one; extended attributes and ACLs are not preserved. The result reads `redacted N values in M files (K sessions; C files checked)`, where C counts every file examined and is the unit of the progress `checking done/total files`, then `; skipped: …` when files were left out; failures are counted next to it. The list then shows the new `⚠` counts. The temporary files are named `.cc-resume-redact-<random>` (mode `0600`) and sit next to the file being rewritten: in the project directory, in `<session>/subagents/`, in `<session>/tool-results/` and in `file-history/<id>/` (the last two at any depth). A process killed during a redaction (SIGKILL, a crash, power loss) can leave one behind, holding a partly redacted copy with cleartext secrets. Whenever a cc-resume takes the write lock, in the interface and on the command line, it first removes every such regular file from those places (symbolic links are never touched), because nobody else can be redacting; the result message then adds `removed N leftover temp files` (`--delete` and `--redact` print the same line). The Orphans tab also lists the ones still on disk (older than 10 minutes) as kind `temp`, with a red `may contain cleartext secrets` note.

`cc-resume --redact <id>... --dry-run` reports what would change and `--yes` does it, with the default rules and the same checks.

## Renaming and exporting

`R` renames a session (`Enter` saves, `Esc` or an empty title cancels). Claude Code stores a custom title as a record in the transcript, so cc-resume appends one, and updates `custom-title.json` too if the session directory has it (read without following links and replaced only while the name still holds the file that was read). The prompt remembers the session it was opened for: `Enter` renames that session even if the list changed meanwhile, and says `session no longer exists` when it is gone. The prompt starts from the masked title. Live and recently modified sessions are refused. Both targets are checked before anything is written: the title file is replaced first and the record appended second, and the title file is put back when the append fails, so an error never leaves the two out of step; the row is reloaded either way. Under `--dry-run` the prompt only says `dry run: would rename to …`.

`e` exports the session under the cursor, or all selected ones, as Markdown or as a self-contained HTML page with highlighted code. The dialog offers to include tool details and subagent transcripts. Secrets are masked in both formats, after terminal control characters (also in tool names) are stripped, so a value split by a control character is still masked. Lines over 32 MiB are skipped and the export says how many (`N lines were too large to read and are missing from this export`), like the preview (`N lines too large to show were skipped`) and the full-text search (`N lines too large were not searched`). Files are named `<date>-<slug of the masked title>-<id8>.<ext>`, go to the launch directory unless `--export-dir` says otherwise, and never overwrite an existing file (a numeric suffix is added). A directory inside the Claude directory (resolved, case-insensitive where the file system is) is refused with `export directory is inside the Claude directory`, at start for `--export-dir` and when exporting for the launch directory.

## Installing

Every release ships static binaries for Linux (amd64, arm64), macOS (Intel, Apple Silicon) and Windows (amd64); the package managers below install them and update with the usual commands. Each method checks the download against the release's checksums.

**Linux**, into `~/.local/bin` (no root; run it again to update):

```sh
curl -fsSL https://github.com/0cool-f/cc-resume/releases/latest/download/install.sh | sh
```

The script needs `curl` or `wget` and `sha256sum`, works with any POSIX `sh` (dash, bash, busybox) and refuses a download whose checksum does not match. `CC_RESUME_VERSION=v0.1.0` installs a given release, `CC_RESUME_INSTALL_DIR=...` another directory. It tells you when the directory is not in `PATH`. To read it first: `curl -fsSLO https://github.com/0cool-f/cc-resume/releases/latest/download/install.sh && less install.sh && sh install.sh`.

**macOS and Linux with Homebrew** (this repository is its own tap):

```sh
brew tap 0cool-f/cc-resume https://github.com/0cool-f/cc-resume
brew install 0cool-f/cc-resume/cc-resume
```

Update with `brew upgrade cc-resume`.

**Windows with Scoop** (this repository is its own bucket):

```powershell
scoop bucket add cc-resume https://github.com/0cool-f/cc-resume
scoop install cc-resume/cc-resume
```

Update with `scoop update cc-resume`.

The formula and the manifest are written by `scripts/packages.sh` and committed by the release workflow for every stable release; after publishing, the workflow installs the release once with each of the three methods.

### Building from source

You need Podman and `make`; no Go toolchain on the host. The Makefile compiles inside the official Go container (`docker.io/library/golang`), with module and build caches in named Podman volumes.

```
make build     # produces bin/cc-resume
make install   # also copies it to ~/.local/bin/cc-resume
```

Other targets: `make test` (optionally `PKG=./internal/ui` and `TESTARGS=...`), `make race` (tests under the race detector, `CGO_ENABLED=1`), `make vet`, `make crossvet` (vets every release target and compiles the tests of the macOS and Windows ones), `make release`, `make fmt`, `make tidy`, `make clean`.

`make release` cross-compiles static binaries (`CGO_ENABLED=0`, `-trimpath -s -w`) into `dist/`: `cc-resume_linux_amd64`, `_linux_arm64`, `_darwin_amd64`, `_darwin_arm64`, `_windows_amd64.exe`, `install.sh` and `SHA256SUMS`. File names carry no version, so download links stay stable; the version comes from `git describe --tags --always --dirty` (`dev` without git history; override with `VERSION=...`), is embedded in the binary and printed by `cc-resume --version`.

### Installing a release binary by hand

The commands below download the binary for your system from the [latest GitHub release](https://github.com/0cool-f/cc-resume/releases/latest) into a per-user directory, verify it against `SHA256SUMS` and make it executable. Run them again to update. The binaries are static (no libc or other runtime needed) and built reproducibly by `scripts/release.sh`: the same commit and Go version give the same bytes, so `make release VERSION=<tag>` reproduces a published file. Each release also carries a signed build-provenance attestation; with the GitHub CLI, `gh attestation verify <file> --repo 0cool-f/cc-resume` checks that a file was built by this repository's release workflow from the tagged commit.

**Linux** (installs to `~/.local/bin/cc-resume`):

```sh
base=https://github.com/0cool-f/cc-resume/releases/latest/download
file=cc-resume_linux_$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
mkdir -p ~/.local/bin && cd "$(mktemp -d)" &&
curl -fsSLO "$base/$file" && curl -fsSLO "$base/SHA256SUMS" &&
grep " $file\$" SHA256SUMS | sha256sum -c - &&
install -m755 "$file" ~/.local/bin/cc-resume && cc-resume --version
```

**macOS** (Intel or Apple Silicon; requires Homebrew, installs to `$(brew --prefix)/bin/cc-resume`, which is already in PATH):

```sh
base=https://github.com/0cool-f/cc-resume/releases/latest/download
file=cc-resume_darwin_$(uname -m | sed 's/x86_64/amd64/')
cd "$(mktemp -d)" &&
curl -fsSLO "$base/$file" && curl -fsSLO "$base/SHA256SUMS" &&
grep " $file\$" SHA256SUMS | shasum -a 256 -c - &&
install -m755 "$file" "$(brew --prefix)/bin/cc-resume" && cc-resume --version
```

Files fetched with `curl` are not quarantined by Gatekeeper. A binary downloaded through a browser or a chat app is: clear it with `xattr -d com.apple.quarantine cc-resume`.

**Windows** (PowerShell, installs to `%USERPROFILE%\bin\cc-resume.exe`):

```powershell
$base = 'https://github.com/0cool-f/cc-resume/releases/latest/download'
$file = 'cc-resume_windows_amd64.exe'
$dir  = Join-Path $env:USERPROFILE 'bin'
New-Item -ItemType Directory -Force $dir | Out-Null
Invoke-WebRequest "$base/$file" -OutFile "$dir\cc-resume.exe"
$sums = (Invoke-WebRequest "$base/SHA256SUMS").Content
$want = ($sums -split "`n" | Where-Object { $_ -match " $file$" }) -replace '\s.*$'
if ((Get-FileHash "$dir\cc-resume.exe" -Algorithm SHA256).Hash -ne $want.ToUpper()) { throw 'checksum mismatch' }
Unblock-File "$dir\cc-resume.exe"
```

Then add `%USERPROFILE%\bin` to the user PATH, once. The command does nothing if the folder is already there, and also updates the current PowerShell window:

```powershell
$dir = Join-Path $env:USERPROFILE 'bin'
$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($userPath -split ';') -notcontains $dir) {
  [Environment]::SetEnvironmentVariable('Path', ($userPath.TrimEnd(';') + ";$dir").TrimStart(';'), 'User')
  $env:Path += ";$dir"
}
cc-resume --version
```

Other terminal windows pick up the new PATH once reopened. Run it from a real terminal (Windows Terminal, PowerShell or cmd), not from the Run dialog; a SmartScreen prompt can be answered with "Run anyway".

## Platform notes

| | Linux | macOS | Windows |
| --- | --- | --- | --- |
| Resume with `Enter` | replaces the process | replaces the process | runs claude as a child, same exit code |
| `o` tmux window | yes (needs `$TMUX`) | yes, when tmux is installed and `$TMUX` is set | no: `tmux is not available on Windows` |
| System clipboard | `wl-copy`, `xclip`, `xsel` | `pbcopy` | `powershell` `Set-Clipboard`, else `clip` |
| Index cache | `~/.cache/cc-resume` | `~/Library/Caches/cc-resume` | `%LocalAppData%\cc-resume` |

- OSC 52 support varies by terminal. macOS Terminal.app lacks it, but `pbcopy` covers the clipboard there; Windows Terminal supports OSC 52, VT sequences and the mouse, while the legacy console host (conhost) is limited, so use Windows Terminal.
- Live detection reads `sessions/<pid>.json`: Linux checks the pid and the recorded `procStart` (to survive pid reuse); macOS and Windows check the pid alone (`OpenProcess` plus the exit code on Windows).
- Path safety checks (delete, redact, orphans, memories) resolve symbolic links and compare case-insensitively on macOS and Windows.
- Renaming appends to the transcript only when it is a regular file with a single hard link that resolves inside the Claude directory; a `custom-title.json` must be a regular file inside the session directory, is read through `internal/safeio` and is replaced through a uniquely named temporary file and a rename that happens only while the name still holds the file that was read. Every other small file under the Claude directory that cc-resume reads (`sessions/*.json`, subagent `.meta.json`, team `config.json`, memory files and `MEMORY.md`) is opened with `safeio.ReadRegularLimited`: a FIFO, a device or a symlink is never read and a file over 1 MiB (4 MiB for memory files) is refused, so nothing hangs or fills memory. Memory files are removed only when the name is still a regular non-symlink file with the device and inode recorded in the plan. Directory listings use `os.ReadDir`, never glob patterns, so a Claude directory whose name contains `[`, `]`, `*` or `?` works. Anything else is refused with a message.
- Text taken from transcripts and file names (titles, paths, prompts, branches, descriptions, memory text) is stripped of terminal control characters (C0, DEL, C1, bidirectional overrides) before it is printed by `--list`, `--delete` and `--redact`, or drawn in the interface, and the interface also filters its final output down to color sequences. A title such as an OSC 52 clipboard write is therefore shown as inert text. Hard links are detected through the link count on Linux and macOS and `GetFileInformationByHandle` on Windows. Files are opened without following symlinks (`O_NOFOLLOW`; on Windows a reparse point is refused through its file mode). Windows cannot rename over an open file, so there the original is closed before the links are replaced and the final check that no link is left is skipped.
- macOS and Windows builds were verified only by cross-compilation, `go vet` per target and unit tests with injected platform values on Linux; they have not been run on those systems.

For editing, `.devcontainer/devcontainer.json` opens the project in the same Go image, with the Go extension for VS Code.

## Usage

```
cc-resume [flags]                      # interactive
cc-resume --list                       # print the session table and exit
cc-resume --delete <id>... --dry-run   # show what would be removed
cc-resume --delete <id>... --yes       # remove, without a prompt
cc-resume --redact <id>... --dry-run   # show what redaction would change
cc-resume --redact <id>... --yes       # redact secrets, without a prompt
```

| Flag | Meaning |
| --- | --- |
| `--claude-dir DIR` | Claude Code data directory (default `$CLAUDE_CONFIG_DIR`, then `~/.claude`); a leading `~` is expanded and a relative path made absolute; an empty value, or no home directory to default to, is an error |
| `--version` | Print the version and exit |
| `--list` | Print ID, status, last active, messages, size, secrets, project and title, then exit |
| `--delete` | Delete the sessions named as arguments (full ids or unique prefixes of at least 8 characters); requires `--dry-run` or `--yes` |
| `--redact` | Redact secrets (default rules) in the sessions named as arguments (full ids or unique prefixes of at least 8 characters); requires `--dry-run` or `--yes`; refuses live and recently modified sessions |
| `--yes` | Confirm a non-interactive `--delete` or `--redact` |
| `--dry-run` | Never change Claude data; print or show what a delete, redaction, rename or memory/orphan delete would do (exports are still written) |
| `--project <dir>` | With `--delete` or `--redact`: only match sessions of that project, given as the project directory name (`-home-me-x`) or the session's working directory |
| `--theme auto\|dark\|light` | Colour theme. `auto` follows the terminal; `dark` and `light` also paint their own background |
| `--no-cache` | Ignore and do not write the index and secrets caches |
| `--no-secrets` | Skip the secret scan |
| `--no-anim` | No spinner animation (a static glyph instead) and no success flash; progress bars still redraw on progress. Also the default when stdin or stdout is not a terminal |
| `--export-dir DIR` | Where exports are written (default: the launch directory) |
| `--claude-bin PATH` | claude executable used by `Enter` and `o` (default: `$CLAUDE_BIN`, then `claude` in PATH) |

The non-interactive delete uses the same plan and checks as the interface, prints every path with its size, and refuses live sessions and ambiguous prefixes, and warns about recently modified ones. An id that exists in several project directories is ambiguous too: the error lists the directories and `--delete` and `--redact` accept `<projectdir>/<id>` or `--project <dir>` to name one copy (project directory names start with `-`, so put `--` before such an argument: `cc-resume --delete --dry-run -- -home-me-x/<id>`; `--project -home-me-x <id>` works without it) (a copy is identified by its project directory and id everywhere, including the selection in the interface).

## Key reference

`?` (or `F1`) shows this list inside the program. Keys listed under Common work in every tab, except while a text prompt is open. Mouse wheel moves a list cursor one row per notch and scrolls a preview or the Stats page three lines per notch; dragging in a preview selects and copies text. In the pickers the wheel moves the cursor, a click selects an entry and a double click opens it; in the help overlay the wheel scrolls; a click outside the pickers, help, Filter or Export dialog closes it. Confirmation dialogs and prompts ignore the mouse.

**Common**

| Key | Action |
| --- | --- |
| `1`-`4` | Switch tab |
| `Tab` | Switch focus between list and preview (no effect on Stats) |
| `?` / `F1` | Help overlay (`Esc`, `?`, `q` or `F1` close it) |
| `q` / `Ctrl+C` | Quit (outside text prompts; the delete and redact dialogs ignore `q`). While a write runs they answer that a write is in progress; a second `Ctrl+C` within 2 s aborts it after the current file and quits |
| `Ctrl+R` | Rescan everything: sessions (index cache respected), live marks, sizes, secrets (cache), and the Memories, Orphans and Stats data when loaded; cursor, selection of surviving rows and scope chips stay. Shows `rescanning`, then `rescanned: N sessions (+A new, −R gone)` |

**Sessions**

| Key | Action |
| --- | --- |
| `↑↓` / `jk`, `PgUp`/`PgDn`, `g`/`G` | Move; scroll when the preview has focus |
| `g` / `Home`, `G` / `End` (preview) | Beginning (loads every exchange) / end |
| Click `DATE`, `PROJECT`, `SIZE` | Sort by that column; click again to reverse |
| `Space` / `a` / `u` | Select / select all shown / clear the selection |
| `Enter` | Resume here and quit |
| `o` | Resume in a new tmux window (needs `$TMUX`; not on Windows) |
| `d` | Delete the selection, or the session under the cursor |
| `R` | Rename |
| `e` | Export |
| `x` | Redact secrets in the selection, or the session under the cursor (scan enabled) |
| `A` | Pick a subagent transcript; `Esc` returns |
| `L` | Pick a linked session (continued or forked) and jump to it |
| `/` | Search titles and metadata; `Tab` in the prompt switches to full text |
| `s` | Cycle sort |
| `p` | Toggle the project scope |
| `r` | Filter dialog |
| `t` | Toggle tool details (`tools on` in the preview title) |
| `S` | Scope to sessions with secrets (scan enabled) |
| `n` / `N` | Next / previous masked secret in the preview (scan enabled) |
| `c` | Copy `cd <cwd> && claude --resume <id>` |
| Drag, double click, triple click (preview) | Select and copy text, a word, a line |
| `Esc` | Clear the text selection, then close the subagent view, then clear the whole scope (selected rows stay) |

**Memories**

| Key | Action |
| --- | --- |
| `↑↓` / `jk`, `PgUp`/`PgDn`, `g`/`G` | Move |
| `g` / `Home`, `G` / `End` (preview) | Top / bottom |
| `Space` / `a` / `u` | Select / select all shown / clear the selection |
| `/` | Search |
| `d` | Delete the selection, or the entry under the cursor |
| `c` | Copy the file path |
| Drag, double click, triple click (preview) | Select and copy text, a word, a line |
| `Esc` | Clear the text selection, then the search |

**Orphans**

| Key | Action |
| --- | --- |
| `↑↓` / `jk`, `PgUp`/`PgDn`, `g`/`G` | Move |
| `g` / `Home`, `G` / `End` (preview) | Top / bottom |
| `Space` / `a` / `u` | Select / select the whole group / clear the selection |
| `/` | Search |
| `d` | Delete the selection, or the entry under the cursor |
| `c` | Copy the path of the entry |
| Drag, double click, triple click (preview) | Select and copy text, a word, a line |
| `Esc` | Clear the text selection, then the search |

**Stats**

| Key | Action |
| --- | --- |
| `↑↓` / `jk`, `PgUp`/`PgDn`, `g`/`G`, wheel | Scroll the page |
| `p` / `Enter` | Project picker (type to filter, `Enter` opens it in Sessions) |
| Click an underlined project | Open it in Sessions |
| `s` | Cycle project sort (size, cost, sessions) |
| `d`, `u`, `Space`, `a`, `/`, `x`, ... | Answer `not available on Stats`; `Tab` does nothing |

**Dialogs**

| Dialog | Keys |
| --- | --- |
| Delete confirmation | `y` deletes permanently; `n` or `Esc` cancels; other keys are ignored |
| Redact secrets | `↑↓` move, `Space` toggle the rule, `y` redacts; `n` or `Esc` cancels; other keys are ignored |
| Search prompt | `Enter` keeps, `Esc` reverts to the earlier search, `Tab` switches between titles and metadata and full text |
| Filter | `↑↓` move, `Space` toggle, digits edit the number, `Enter` apply, `Esc` cancel |
| Export | `↑↓` move, `Space` or `←→` change, `Enter` export, `Esc` cancel |
| Subagent and link pickers | `↑↓` move, `Enter` select, `Esc` cancel (`q` still quits) |
| Project picker | Type to filter, `↑↓` move, `Enter` open in Sessions, `Esc` cancel |
