# UX flows

This document specifies how cc-resume behaves: the mental model, the screen, every flow from trigger to exit, and the key map of each tab. `internal/ui/help.go` is the authoritative key list; this document must agree with it. The safety mechanisms behind the flows (liveness, ownership, containment, atomic writes, locking) are explained in [internals.md](internals.md).

## 1. Mental model

Every interaction fits three independent concepts.

| Concept | What it is | How it is set | Where it is shown |
| --- | --- | --- | --- |
| **Scope** | Which rows the list shows: the tab plus any active criteria | `/` search, `p` project, `S` secrets, `r` Filter dialog, a project opened from Stats | Chips in the context bar (row under the tabs) |
| **Cursor** | The one row you look at and act on | Arrows, `j`/`k`, mouse click | Highlighted row, preview |
| **Selection** | A set of rows marked for a bulk action | `space`, `a` | `✓` on rows; count and size in the context bar |

- Narrowing never selects, and selecting never narrows.
- Single-row actions (`Enter`, `o`, `R`, `A`, `L`) use the cursor.
- Bulk actions (`d`, `e`, `x`) use the selection when there is one, otherwise the cursor row, and their dialog says which ("Delete 6 selected sessions" / "Delete this session").
- `Esc` steps back one layer at a time: dialog, then input, then text selection (3.16), then subagent view, then scope. It never touches the row selection and never quits.
- While a write job runs, `q`, `Ctrl+C`, `Enter` and `o` never end or replace the process (see 3.15).
- `q` quits everywhere except where text is typed (search and rename prompts, the project picker filter), where it closes the help overlay, and where it is ignored (the delete and redact dialogs).

## 2. Screen anatomy

```
 1 Sessions  2 Memories  3 Orphans  4 Stats                        DRY RUN
 search "waf" · project ~/repo/le/aws   6 of 81 · 2.1 MiB   ✓ 4 selected (1.3 MiB), 1 hidden
╭─ Sessions · sort: date ──────────── ▲ 3 ╮╭─ <title> · tools on ─────────── ▲ 40 · +12 older ╮
│ …                                       ││ …                                               │
╰──────────────────────────────────── ▼ 9 ╯╰─────────────────────────────── ▼ 120 · 45% ─────╯
 ⏎ resume · o tmux · space select · d delete · / search · r filter · ? help · q quit
```

- **Tab bar** (row 0): the four tabs, switched with `1`-`4` or a click. A `DRY RUN` badge sits at the right end under `--dry-run`.
- **Context bar** (row 1), left to right: the scope chips (or the input prompt while typing), `N of M` rows with their size (live while typing), the selection with how many selected rows the scope hides (`✓ 6 selected (3.0 MiB), 2 hidden`), then the background jobs, a hint for the row under the cursor (empty, stub or continued), then the message. The jobs part is one shared spinner (a braille dot that turns only while a job runs; a static glyph under `--no-anim`) followed by the labels of the running jobs, `scanning secrets done/total`, `searching…`, `planning delete…` (then `planning done/total` with a progress bar once the first sessions are planned), `loading memories`, `loading orphans`, `loading stats` and `redacting done/total files` and `rescanning`, and a 10-cell progress bar (half-cell resolution) for the secret scan, the redaction and the delete plan, whose totals are known. When the bar is too narrow the hint, then the progress bar, then the job label are dropped first, then the message is shortened or dropped. Stats shows only the totals plus the job part.
- **Panes**: Sessions, Memories and Orphans show a list and a preview, side by side from 100 columns and stacked below. The pane with the focus has a heavy border (`┏━┓┃┗┛`, accent colour), the other a rounded one (`╭─╮│╰╯`, muted), so focus shows by shape and survives `--no-color`; Stats is always focused. Titles carry the pane name, the sort and view toggles (`tools on`). Scroll indicators sit on the borders: `▲ n` / `▼ n` for rows or lines, `+n older` for exchanges not yet loaded, a percentage in the preview; in the Sessions preview they count the scrolling transcript only, not the pinned header. The Sessions preview is a pinned header (up to three lines plus a `━` rule: `cwd · branch · session id`, `$ API est. · compactions · PR`, `agents (A) · links (L) · ⚠ secrets (n/N)`; empty lines omitted, only the first in a pane under 12 rows and for stubs, none under 8 rows) above the scrolling transcript, whose first block, when the scan found something, lists the findings (rule, masked value, count, where, `(listed only)`). Stats is one full-width pane.
- **Help line** (last row): one variant per state, including input prompts and dialogs; keys that act on a scope or selection appear only while there is one. It never exceeds 120 cells nor the screen width: on a narrow screen the less essential keys are dropped one by one (`R rename`, `e export`, `c copy cmd`, `o tmux`, `r filter`, `S secrets`, `/ search`, `space select` on Sessions), so `? help` and `q quit` always stay visible; `n/N finding` appears only while the secret scan is enabled. With the preview focused the line also lists `[/] prompt` and, while a full-text search result is open, `^n/^p match` (dropped after `drag copy`, `g/Home`, `G/End`, `c cmd`, `t tools` on a narrow screen). A click on a part of the line that names one key (`⏎ resume`, `o tmux`, `space select`, `d delete`, `esc show all`, `? help`, `q quit`, ...) presses that key; parts naming several keys (`↑↓/jk`, `n/N`, `1-4`) and the lines of dialogs and prompts are not clickable, so a destructive confirmation is never sent by the mouse (`d`, `x` and `R` only open their dialogs). Click columns are computed from the cell widths of the line as drawn, after any part was dropped. `?` or `F1` opens the full overlay of the active tab (Sessions adds the status-mark legend).
- **Wheel**: one notch moves the cursor one row in a list (Sessions, Memories, Orphans) and scrolls three lines in a preview or on the Stats page. The wheel never moves the focus.
- **Dialogs**: in the pickers (`A`, `L`, the Stats project picker) the wheel moves the cursor one row per notch with the same scrolling and ▲/▼ indicators as the keys, a click on an entry moves the cursor to it, a second click on the same entry within 400 ms opens it like `⏎`, and a click on the filter line does nothing. In the help overlay the wheel scrolls three lines per notch when it overflows and a click inside does nothing. A click outside the rendered dialog (any row or column it does not cover) closes a picker, the help overlay, the Filter dialog and the Export dialog like `Esc`. The delete and redact confirmations and the rename prompt ignore the mouse completely, so a destructive action is never confirmed or cancelled by it.
- **Messages**: green for success, red for errors, yellow for information. A message stays through cursor, scroll and focus keys and is cleared by any other key or by a click. After a successful delete, redaction, rename or export the green message starts in reverse video and eases back to plain green over six frames of about 170 ms; errors and information do not flash, and `--no-anim` shows the plain message at once.
- **Colors**: `--theme auto` reads `COLORFGBG` (its last field: 0-6 and 8 dark, 7 and 9-15 light) before it queries the terminal background. `--no-color`, `NO_COLOR` set to any non-empty value or `CLICOLOR=0` removes every foreground and background color (palette, Markdown, syntax highlighting, diff gutters) and keeps the text attributes: the cursor row and the active tab are bold and reversed, muted text is faint, and the status glyphs (`✓ ● ◐ ○ ⚠`) carry the states. The theme is not painted in this mode. Syntax highlighting uses the formatter of the detected color profile (16m, 256 or 16 colors) and is off without color.
- **Mouse and pipes**: `--no-mouse` leaves mouse capture off, so clicks and the wheel do nothing in the program and the terminal selects text itself. When stdout is not a terminal and no mode flag is given, the program prints the `--list` table (with the secret scan unless `--no-secrets`) instead of starting; with a terminal stdout but a piped stdin it starts and reads keys from `/dev/tty`.
- **Empty states**: `no sessions match · esc shows all` while a scope is active, `no sessions` otherwise; the same on every tab.
- **Masking**: titles and prompts are masked at parse time and cached masked, so the list, the dialogs, the tmux window name, `--list` and export file names show only masked text; the cache directory is `0700` and its files `0600`.
- **Status marks** (second list column): green `●` live, yellow `◐` treated as live, grey `○` empty or stub, blue `●` continued elsewhere; a red `⚠ N` column shows secret findings when the scan is on. `◐` marks a session whose pid file under `sessions/` names a claude process on another host or in a container (its `pidDomain` is not this machine's), which cannot be checked from here: every write refuses it like a live session, but the context bar says `◐ treated as live: sessions/<pid>.json is from another host, not checkable` and every refusal names that file, so a stale file left by another machine can be told apart from a real live session and removed by hand. A domain is this machine's once a running claude process proves it (its start time matches the record); proven domains are remembered in the cache directory.
 Ties are broken by project directory and then id.
## 3. Flows

### 3.1 Browse and preview

Sessions starts with the list focused. Moving the cursor updates the preview after a short debounce; a session opens with the start of its last prompt at the top of the viewport (clamped so the viewport never scrolls past the end, so a content shorter than the viewport starts at the top). `Tab` or a click moves focus between list and preview; `Tab` does nothing on Stats. With the preview focused the arrows scroll it, `g`/`Home` loads every exchange and goes to the top, `G`/`End` goes to the bottom, and scrolling past the top loads 40 older exchanges. All list keys (`s`, `p`, `/`, `d`, `r`, `space`, `a`, `u`, ...) keep working with the preview focused; only the scroll keys change meaning. `t` toggles tool details and shows `tools on` in the preview title, keeping the position relative to the exchange at the top (a resize does the same); it is the same for the subagent view. `]` and `[` (either focus) jump to the next and previous user prompt, placing its `▌ You` label on the first row; at the top of the window `[` loads 40 older exchanges and lands on the prompt just before the ones shown before, and with nothing earlier or later it says `no earlier prompt` / `no later prompt`. The subagent view has the same keys. Clicking `DATE`, `PROJECT` or `SIZE` sorts by it and a second click reverses; `s` cycles date, size, project.

The transcript marks what the plain conversation would hide. A tool call whose result was an error carries a red `✗ error: <first line of the error>` line under it (control characters stripped, secrets masked, cut to the pane width), shown with tool details on or off; a call without it succeeded or has no recorded result. A thinking block shows as a dim `∴ thinking (N chars)` and an image as `[image]`; the thinking text itself is never shown. With tool details on, `Edit` and `MultiEdit` show a line diff: removed lines in red and added lines in green, each with a subtle tinted background in both themes, up to 2 unchanged lines around each change and `…` between distant changes. A diff shows at most 60 lines, then `… N more lines (export shows the whole edit)`; an edit too large to diff line by line (over about a million line pairs) shows all removed lines then all added ones. A tool line or detail line wider than the pane wraps onto up to 3 lines with a hanging indent and ends in `…` when it still does not fit. Exports carry the same markers (`✗ error` with its first line, `thinking (N chars)`, `[image]`) and the whole diff with context.

### 3.2 Search

`/` opens the search prompt in the context bar, with the fields it matches (title, project, prompts, branch, id). The list narrows on every keystroke, matching whitespace-separated words that must all appear, case-insensitively. `Enter` keeps the query; `Esc` restores the search that was active before `/` was pressed. Memories and Orphans have the same prompt over their own fields.

`Tab` in the Sessions prompt switches the depth between `titles & metadata` (live) and `full text`. Full text runs on `Enter` in the background, shows `searching…` in the context bar and keeps the sessions whose transcripts contain the words. The chip reads `search "waf"` or `text "waf"`; at most one of them is active.

When a full-text search is active, opening one of its sessions places the preview at the first matching exchange (loading older exchanges when that match is above the rendered window) and marks every match in reverse video, case-insensitively and with the same normalization as the search (trimmed, lowercased). `Ctrl+N` / `Ctrl+P` move to the next / previous match (`no later match`, `no earlier match`; `Ctrl+P` at the top of the window loads older exchanges like `[`), whatever pane has the focus. They were chosen over `}` / `{` because those need AltGr on several keyboard layouts, and `n`/`N` already belong to the secrets. Marks follow the rendered text only: the conversation text is matched line by line, so a match that wraps across two lines is not marked, the `▌ You` / `▌ Claude` labels and the banner of older exchanges never are, and a line that holds a masked secret is never marked, so a mark cannot land in or beside masked text. The subagent view is not searched and shows no marks.

### 3.3 Scope

Every way of narrowing the Sessions list is a criterion, shown as a chip and combined with AND:

| Criterion | Trigger | Chip |
| --- | --- | --- |
| Search | `/` | `search "waf"` / `text "waf"` |
| Project | `p` (launch directory and everything below it) | `project ~/repo/le/aws/…` |
| Project | a project opened from Stats (exactly that project, as Stats groups it) | `project ~/repo/le/aws` |
| Secrets | `S` (scan enabled) | `secrets` |
| Filter | `r` dialog | `empty, >30d, <3 msgs` |

`Esc` in the list clears the whole scope and says what it cleared. `p` toggles the project criterion on the launch directory and its subdirectories (chip with a trailing `/…`); when a project opened from Stats is active, it switches that criterion off. A project chip without `/…` is exact: it lists the sessions of that project only, so its count equals the Stats row. Jumping to a linked session (3.9) clears only the criteria that hide the target.

### 3.4 Filter dialog

`r` opens a dialog of combinable criteria: empty (no real user prompt, stubs included), older than N days, fewer than N messages, project (of the row under the cursor), larger than N MiB, continued elsewhere, has secrets. A session must satisfy every enabled criterion. The dialog shows live `matches N sessions, X MiB` and how many live sessions are excluded.

- `↑↓` move, `space` toggles, digits edit the number under the cursor (the first digit replaces it), `Backspace` deletes one.
- `Enter` applies: the dialog closes, the chip appears, the list shows only the matches and the cursor is on the first one. Nothing is selected. With no criterion enabled or no match the dialog stays open and says so.
- `Esc` closes without changes. Reopening shows the criteria currently applied.
- Live sessions never appear in a filtered list.
- To act on the result, press `a` and then `d` or `e`.

### 3.5 Selection

`space` toggles the cursor row and moves down. `a` selects every row shown, or deselects them when all are already selected (on Orphans, the whole kind group of the cursor row). `u` clears the selection and says how many rows it cleared. The selection survives scope changes, sorting and tab switches; each tab has its own. Selected rows the scope hides are counted in the context bar and listed in the delete and export dialogs. The Memories index rows are not selectable.

### 3.6 Delete

`d` on Sessions, Memories or Orphans opens a dialog that lists the targets (sessions with their paths and sizes, memories with the index diff, orphans by kind), the total freed, the live sessions skipped and, under `--dry-run`, a notice. On Sessions the plan is computed in the background (`planning delete…` in the jobs part, the sessions planned in parallel): the dialog opens when it is ready, `esc` meanwhile cancels it (`delete cancelled`), and a plan that arrives after the screen moved on (another tab, another dialog, a write started) is dropped. The redaction dialog opens at once and fills in the hint about files shared with unselected sessions when its plan arrives. The title names the target: "Delete 6 selected sessions (2 not shown in the list)" or "Delete this session". Paths are shown relative to the Claude directory and, when too long, shortened from the left (`…/-tmp-demo/dddddddd-…-000000000004.jsonl`), so the end that tells the transcript from the session directory always shows.

Keys that open a dialog or act on a session (`d`, `x`, `R`, `e`, `c`, `Enter`, `o`, `A`, `L`) first re-check the transcript they target (the selection for `d`, `x`, `e`, else the cursor row). A transcript that another process deleted gives the yellow message `session no longer exists`, the row (and its selection) leaves the list and nothing opens; with a selection the vanished ones are dropped, `N no longer existed` is shown and the rest goes on. The dialogs of delete, redact, rename and the memory and orphan deletes probe the write lock before they open and answer `another cc-resume is writing; try again when it is done` while another instance holds it; the lock is taken for real on confirm. Delete results count items whose targets were all gone at deletion time apart (`deleted 2 sessions, freed 1.2 MiB; 1 was already gone`; the same for memories and orphans), freeing nothing and never failing; the freed size is what this process removed. Error texts use the file base name and a short reason (`file no longer exists`, `permission denied`, `not a regular file`), no full paths. All sorts end with a tiebreak on project directory and id, and the Memories and Orphans sorts end with project directory and file, or with the path.

- `y` confirms; `n` or `Esc` cancels; every other key is ignored.
- Live sessions are skipped and checked again at removal; a session treated as live (`◐`) is skipped with the reason `treated as live, sessions/<pid>.json not checkable`. A session whose files change after the dialog opened is not deleted (`modified after the delete was planned; nothing removed, try again`), and when the live state cannot be read (`sessions/` unreadable, or a pid file of a running process that cannot be parsed) every write is refused and the message names the file. Sessions whose transcript or owned files changed less than a minute ago are still deleted, but the dialog marks them (`· modified 12 s ago`) and shows a yellow warning (`N sessions were modified less than a minute ago; make sure no claude process is still using them`); `--delete` prints the same warning and proceeds. Shared data (`file-history`, `session-env`, `tasks`, `teams`) is re-attributed from a fresh listing right before removal ; the `tasks` and `teams` entries stay when another transcript references them or a running claude process may use them (after `/clear` a process keeps the entries of its former id): the dialog says `shared data kept: tasks or teams in use by another session` and the result `shared data kept: another session uses it`. Every path is checked against the Claude directory when the plan is made and again at removal. A copy of an id that exists in several projects is selected, planned and deleted per copy (project directory and id).
- A file dated more than 5 minutes in the future is clock skew: it does not make the session recent, and the dialog adds `N files have a timestamp in the future (clock skew): not treated as recent`. When a project directory cannot be read, shared data is kept and the entry says `shared data kept: N project directories could not be read` (the context bar shows `N project dirs unreadable`).
- When another project directory holds a transcript with the same session id, the session's entry in the dialog ends with `shared data kept: another copy of this session exists`: `file-history`, `session-env`, `tasks` and `teams` stay (the same line is printed by `--delete`). `--delete` and `--redact` name one copy as `<projectdir>/<id>` or with `--project <dir>` (a project directory name or the working directory); project directory names start with `-`, so `--` goes before such an argument.
- Afterwards the cursor moves to the nearest surviving row and a green message reports the count and the space freed; partial failures report both counts in red. Under `--dry-run` nothing is removed and the message says what would have been. The freed size is what was actually removed, not the plan total; a session whose transcript is gone is dropped from the list even when part of its data could not be removed, and a rescan cannot bring it back (writes are refused while a rescan runs, and a rescan that started before a write ended is read again).

### 3.7 Resume

`Enter` quits and runs `claude --resume <id>` in the session's working directory. `o` opens it in a new tmux window and keeps cc-resume open; the row turns green once Claude registers the process. Both refuse a live session (for a `◐` session the message names the pid file to check) and a working directory that no longer exists; `o` also needs `$TMUX`. On Windows `Enter` runs claude as a child process on the same console (in the session's directory, standard streams inherited) and cc-resume exits with its exit code, since a process image cannot be replaced there; `o` shows the yellow info `tmux is not available on Windows; press ⏎ to resume here` and does nothing else. On macOS `o` works when tmux is installed.

The claude executable is `--claude-bin`, else `$CLAUDE_BIN`, else `claude` in PATH; no other location is searched. A configured path must name an existing executable file. Refusals read `cannot resume: claude not found in PATH (set --claude-bin or CLAUDE_BIN)` and `cannot resume: --claude-bin does not point to an executable` (or `CLAUDE_BIN`).

### 3.8 Reading long transcripts and secrets

The preview loads only the most recent exchanges; the top border counts the older ones. With the scan on, `n`/`N` jump between masked secrets in the preview, loading older exchanges when needed; findings in thinking blocks, tool results (other than the first line of a failed call's error), subagents and file-history snapshots are listed in the findings block at the top of the transcript (reached with `g`/`Home`) but cannot be jumped to; the header only carries the count and the rules. The scan reads the transcript, subagent transcripts, tool-result files and the text files of `file-history/<id>/`. `S` scopes the list to sessions with secrets; while the scan runs the context bar shows `scanning secrets done/total`. The findings block also says, in yellow, how many lines were too large to scan and `N files could not be scanned` (a file that could not be read, or a text file over 128 MiB; binary files are skipped silently); unreadable files are retried by the next scan. Cleartext is never shown.

### 3.9 Subagents and linked sessions

`A` opens the subagent picker; `Enter` shows the transcript in the preview with `session › agent` in the title, a header of `type · task · agent id8 · size` plus the agent's secrets count, the view opened at its last prompt, `A` again switches agent, and `Esc` returns to the parent at the position it was left. `L` opens the linked-session picker (continued and forked sessions, both directions); `Enter` moves the cursor to the target. Both pickers take `↑↓`, `PgUp`/`PgDn`, `g`/`G`, `Enter`, and close with `Esc`; `q` quits.

### 3.10 Rename and export

`R` edits the cursor session's title in the context bar; `Enter` saves, `Esc`, an empty or an unchanged title cancels. The prompt starts from the masked title and renames the session it was opened for (`session no longer exists` when it is gone). Live and recently modified sessions are refused, and so is a rescan in progress. Both targets are checked first, the title file is replaced before the record is appended and restored when the append fails, and the row is reloaded after any outcome. Under `--dry-run` the message is `dry run: would rename to …` and nothing is written.

`e` opens the export dialog for the selection or the cursor row: format Markdown or HTML, tool details, subagent transcripts. `↑↓` move, `space` or `←→` change, `Enter` exports, `Esc` cancels. Files go to the launch directory or `--export-dir`, secrets are masked (the file name slug comes from the masked title), existing files are never overwritten. A directory inside the Claude directory is refused with `export directory is inside the Claude directory`.

### 3.11 Memories and Orphans

They follow the same model: `/` search, `space`/`a`/`u` selection, `d` delete with a dialog, `Esc` clears the search, `g`/`G` and the arrows move or scroll. `s` cycles the order (Memories: project, name, size, date; Orphans: size, name, date within each kind, which stay grouped; the pane title shows it). Keys that only make sense on Sessions answer `not available on Memories` (or `Orphans`). Memories lists each project's memory files plus its `MEMORY.md` index and counts files missing from the index and broken index rows; Orphans groups directories whose session no longer exists by kind, leaves out entries changed in the last 10 minutes (the context bar says `N recent, skipped`) and teams whose `config.json` names an existing lead session. When `projects/` cannot be read, or holds no transcript while candidates exist, Orphans lists nothing and shows `cannot read projects/: orphans not computed`. A Memories delete removes a file only while it is still the planned one (regular, same device and inode). A Memories delete whose `MEMORY.md` is a symlink, or changed while the rewrite was prepared, reports an error and keeps both the index and the files. Orphans also lists kind `temp`: the `.cc-resume-redact-*` temporary files an interrupted redaction left in project, `subagents/`, `tool-results/` and `file-history/` directories, one row per file with a red `may contain cleartext secrets` note, deleted like the other orphans.

### 3.12 Stats

A read-only page that scrolls as a whole (arrows, `PgUp`/`PgDn`, `g`/`G`, wheel; it never scrolls when it fits). `Tab` does nothing, and keys that belong to other tabs (`d`, `u`, `space`, `a`, `/`, `x`, ...) answer `not available on Stats`. It shows disk use by category, projects ranked by size, cost or session count (`s` cycles), and the last twelve months. Each section has its own hue (amber for categories, blue for projects, green for months). A bar is one solid color; the shade steps from intense on the first row of the section to soft on the last, in displayed order (`s` recomputes it, scrolling does not change it), defined for both themes, with half-cell bar resolution.

Opening a project: `p` or `Enter` opens the project picker; a click on an underlined project row does the same without the picker.

- The picker lists every project in the current ranking order with its session count, size and cost.
- Typing filters it by a case-insensitive substring of the project path, `Backspace` edits the filter, and the title shows `n of m` while a filter is active. `q`, `j`, `k`, `g` and `G` are typed into the filter here; the arrows, `PgUp`/`PgDn`, `Home` and `End` move.
- `Enter` opens Sessions scoped to exactly that project (the `project` chip without `/…`, every other criterion dropped); with no match it does nothing. `Esc` closes the picker.

### 3.13 Help

`?` or `F1` opens the overlay of the active tab; it scrolls with the navigation keys when taller than the screen. `Esc`, `?`, `q` and `F1` close it.

### 3.14 Redact secrets

`x` on Sessions opens the redaction dialog for the selection, or the cursor row when nothing is selected. It needs the secret scan: while the scan runs, or under `--no-secrets`, it answers with a message instead. The title names the target like the delete dialog: "Redact secrets in this session" or "Redact secrets in 6 selected sessions (2 not shown in the list)". Under `--dry-run` a notice says nothing will be changed.

- A red, bold line warns: "Redaction does not revoke credentials: they were already sent to the API. Rotate them."
- One checkbox per rule that has findings in the target, with the number of findings and sessions affected. All are on except `generic-assignment`.
- Below, per session, the files that would change (`main`, `subagent …`, `tool-result …`, `file-history/…`) with their value counts, following the enabled rules. Live and recently modified sessions are listed as skipped; sessions without findings are counted.
- `↑↓` move, `space` toggles the rule, `y` applies, `n` or `Esc` cancels (`redaction cancelled`); every other key is ignored. With no rule enabled `y` says so and the dialog stays.
- `y` closes the dialog and starts the redaction in the background (see 3.15); applying replaces each value by `[REDACTED:<rule>]` in the files of the session. A file in which any line would not stay valid JSON, or would still contain the value, is left untouched and reported; other files proceed. Files are replaced atomically with permissions and modification time kept, rescanned afterwards, and the session is refreshed so its `⚠` count updates.
- Files that are not rewritten on purpose (reached through a symlink or symlinked directory, or hard-linked to a file that is not a scanned file of a non-live session in the same selection) are counted, not failed: the message adds `; skipped: 1 hard-linked (2 links outside the selection), 2 resolves outside the session's own files`, and `--redact` prints `skipped: …` under the session. No path is named.
- A hard-linked file whose links are all files of the selected sessions is redacted once and listed under the first session that has it; a dry run counts it once. It is not rewritten in place: the redacted content is built in a temporary file and each link name is replaced by its own copy through an atomic rename, so the links stop sharing an inode afterwards. A file whose links, identity or sessions changed since planning is skipped and counted as `changed since planning` or `belongs to a session that became live`. When skipped hard-linked files have links in sessions that are not selected, the dialog shows, and the result message and `--redact` repeat, `N files are shared with sessions not selected; select them too to redact these files (id8, …)`: ids only, no paths.
- The message is green `redacted N values in M files (K sessions; C files checked)`, where C is the number of files examined, the same unit as the progress `checking done/total files`; with failures it is red and adds how many files and sessions failed. Under `--dry-run` it is yellow and starts with `dry run: would have`.
- `cc-resume --redact <id>... --dry-run|--yes` does the same without the interface, with the default rules.

### 3.15 Background jobs and feedback

Seven jobs run off the interface goroutine: the secret scan, the full-text search, the loading of the Memories, Orphans and Stats data, the redaction and the rescan (`rescanning`). While at least one runs, the context bar shows one shared spinner followed by the label of each running job; the secret scan and the redaction also show a 10-cell progress bar. The spinner advances on a timer that exists only while a job runs: when the last job ends the tick chain stops and the program schedules no timer. `--no-anim` (or a stdin or stdout that is not a terminal) shows a static glyph, never schedules the spinner or flash timers, and still redraws the progress bar whenever a progress message arrives.

The redaction (`y` in the dialog) closes the dialog at once and shows `checking done/total files` (`dry run checking …` under `--dry-run`), where the total is the number of files of the target sessions. The redaction is one kind of write job; the others are the session delete, the memory and orphan delete, the rename and the export. At most one write job runs at a time (it holds the cross-process write lock, the file `.cc-resume.lock` in the Claude directory, except under `--dry-run` and for the export, which create nothing there; a lock file that cannot be created ends the action with `cannot create the write lock`; when another cc-resume holds it the dialogs of delete, redact, rename and the memory and orphan deletes do not open and the yellow message `another cc-resume is writing; try again when it is done` appears, and the same message ends an action whose lock was taken meanwhile; the holder of the lock first removes the leftover `.cc-resume-redact-*` temporary files of killed redactions and says `removed N leftover temp files` in the result when it removed any). While one runs, `d`, `x`, `R`, `e`, `Ctrl+R` (and `d` on Memories and Orphans), `Enter`, `o`, `q` and `Ctrl+Z` answer the yellow message `a write is in progress; wait for it to finish (ctrl+c again within 2 s to abort after the current file)`; navigation, preview, search and tab switching keep working. `Ctrl+C` answers the same message the first time; a second `Ctrl+C` within 2 seconds cancels the job between files (files not reached stay untouched) and the program quits as soon as the job has returned. `SIGTERM`, `SIGHUP` and an interrupt signal (on Windows only the interrupt) cancel the job the same way and quit when it returns; without a write job they quit at once. `d`, `R`, `x` and the memory and orphan deletes are also refused with `a rescan is running; try again when it is done` while a rescan runs. Quitting while a job ignores the stop request waits at most 30 seconds, then exits with a message. When the job ends the usual outcome message appears and the sessions it rewrote are refreshed.

A successful delete, redaction, rename or export flashes its green message: reverse video first, then bold text easing from a peak colour back to the plain green over six frames of about 170 ms. A newer message of any kind cancels the flash; errors and information are never flashed.

### 3.16 Select and copy text

Every preview viewport (Sessions, the subagent view, Memories, Orphans) supports a linear, terminal-like text selection with the left button.

- The pinned header is not part of the selectable content: a press on it only focuses the pane, and the wheel over it scrolls the transcript. A press inside the preview content focuses the pane and anchors the selection; motion with the button held extends it to the cell under the pointer, across lines, drawn in reverse video over the existing styles (wide characters are selected whole). A press on the border, in a list, on a tab or on the Stats page never starts one.
- Releasing copies the selection as plain text: styles removed, trailing blanks trimmed per line, lines joined with `\n`. Only the masked forms shown in the preview can be copied. The message is green: `copied N lines`, or `copied N characters` inside one line.
- Dragging above or below the viewport scrolls it one line per 50 ms tick while the pointer stays outside; the ticks stop when the pointer comes back, on release or when the preview cannot scroll further. They are functional and also run under `--no-anim`; no timer exists while nothing is dragged. The wheel scrolls during a selection and the selection stays on its text.
- A double click (same cell, within 400 ms) selects and copies the word under the pointer, a triple click the whole line. A plain click copies nothing and clears the selection.
- The selection is cleared by `Esc` (first rung of the ladder, 1), a plain click, a tab switch, a session change, a resize and any re-render of the preview with different content (`t`, loading older exchanges); it is not remapped to the new content.
- The text is sent as OSC 52 (no acknowledgement; unsupported terminals ignore it) and to the system clipboard through `wl-copy` (when `$WAYLAND_DISPLAY` is set), `xclip` or `xsel` (when `$DISPLAY` is set, clipboard and PRIMARY), `pbcopy` (macOS) or PowerShell `Set-Clipboard` / `clip` (Windows). With no tool the message is yellow: `copied via terminal (OSC 52); paste to check`, since OSC 52 is always sent and cannot be confirmed; a failing tool reports `copy failed: <error>` in red. Terminal support for OSC 52 varies (macOS Terminal.app has none, but `pbcopy` covers it). In Konsole, `Shift`+drag still gives the terminal's own selection.
- `c` copies without a selection: the resume command `cd <cwd> && claude --resume <id>` on Sessions (PowerShell on Windows: `Set-Location -LiteralPath '<cwd>'; claude --resume <id>`, quotes doubled; with `--claude-bin` / `$CLAUDE_BIN` its quoted path replaces `claude`, as `& '<path>' --resume <id>` on Windows), the file path on Memories, the entry path on Orphans; green `copied resume command` / `copied path`.

### 3.17 Live refresh and rescan

A tick chain re-reads `sessions/*.json` every 3 seconds (`store.LiveSessions`, a read of one small directory) for as long as the interface runs, also under `--no-anim` because it is functional, not an animation. A changed live flag updates the status mark, the resume, tmux, delete and redact refusals and, when the session under the cursor changed, its preview (from the cached render, scroll position kept). A poll that changes nothing does no work beyond the read: no rescan, no re-render. The chain ends when the program quits. This tick is the only timer an idle program holds.

`Ctrl+R` (every tab, normal mode) rescans in the background under the job label `rescanning`: the sessions are re-read with the index cache (unchanged files are not parsed again), live and continued marks and sizes are recomputed, the secret scan restarts on the secrets cache (when a scan is still running it runs once more when that ends), and the Memories, Orphans and Stats data are reloaded when they were loaded. The cursor stays on the same session id, the selection keeps the ids that still exist, and the scope chips stay. The green message is `rescanned: N sessions (+A new, −R gone)`. It is refused with a yellow message while a write job runs and ignored while another rescan runs.

### 3.18 Small window, paste and suspend

**Minimum size.** Every tab, the preview and every dialog fit in 60 columns by 12 rows (12 is the body floor: tab bar, context bar, two panes of at least 4 rows and the help line). Below either limit the whole screen is replaced by the notice

```
Window too small: 40x10 (minimum 60x12)
```

centered, wrapped to the width and cut to the height, so it never exceeds the window even at 1x1. Only the drawing changes: keys keep working (`q`, `Ctrl+C`, a running write job ends normally and its message appears when the window is big enough again), and mouse clicks, drags and the wheel are ignored because nothing they would hit is drawn. Dialog lines wider than the window are cut with `…`; the help overlay wraps its descriptions under the key column.

**Paste.** A bracketed paste goes to the text input that has the focus: the search prompt (Sessions, Memories, Orphans) and the rename prompt. It has the effect of typing the text: the list narrows at once on the titles depth and on Memories and Orphans, and the full-text search still waits for `Enter`. Control characters, escape sequences and bidirectional overrides are dropped and line breaks and tabs become spaces, so the value stays one line. Outside an input, in a dialog or a picker a paste is ignored; it never acts as keys.

**Suspend.** `Ctrl+Z` stops the program and returns to the shell (`fg` resumes it); on resume the terminal is restored and the screen is cleared and redrawn at the current window size. Typed text in an open prompt is kept, because the program stays in memory. It is refused with the yellow message `a write is in progress; wait for it to finish (ctrl+c again within 2 s to abort after the current file)` while a write job runs, since a stopped process could not finish it, and on Windows, which has no job control, with `suspend is not available on Windows`.

## 4. Key map

Common to every tab: `1`-`4` switch tab, `?` / `F1` help, `q` / `Ctrl+C` quit, `Ctrl+Z` suspend (section 3.18), `Ctrl+R` full rescan (section 3.17), `Tab` / `Shift+Tab` switch list/preview focus (a no-op on Stats).

### Sessions

| Key | Action |
| --- | --- |
| `↑↓` / `jk`, `PgUp`/`PgDn`, `Ctrl+U`/`Ctrl+D` | Move; scroll when the preview has focus |
| `g` / `Home`, `G` / `End` | First / last row (preview focused: beginning, loading every exchange / end) |
| Click `DATE`, `PROJECT`, `SIZE` | Sort by that column; click again to reverse |
| `space` / `a` / `u` | Select / select all shown / clear the selection |
| `Enter` | Resume here and quit |
| `o` | Resume in a new tmux window |
| `d` | Delete the selection, or the cursor session |
| `R` | Rename |
| `e` | Export the selection, or the cursor session |
| `x` | Redact secrets in the selection, or the cursor session (scan enabled) |
| `A` | Subagent picker |
| `L` | Linked-session picker |
| `/` | Search; `Tab` in the prompt switches to full text |
| `s` | Cycle sort |
| `p` | Toggle the project scope (launch directory) |
| `r` | Filter dialog |
| `t` | Toggle tool details |
| `S` | Scope to sessions with secrets (scan enabled) |
| `n` / `N` | Next / previous masked secret in the preview (scan enabled) |
| `]` / `[` | Next / previous user prompt in the preview (`[` at the top loads older exchanges) |
| `Ctrl+N` / `Ctrl+P` | Next / previous full-text search match in the preview |
| `c` | Copy `cd <cwd> && claude --resume <id>` |
| Drag, double click, triple click (preview) | Select and copy text, a word, a line (3.16) |
| `Esc` | Clear the text selection, then close the subagent view, then clear the whole scope (selected rows stay) |

### Memories

| Key | Action |
| --- | --- |
| `↑↓` / `jk`, `PgUp`/`PgDn`, `Ctrl+U`/`Ctrl+D` | Move |
| `g` / `Home`, `G` / `End` | First / last row (preview focused: top / bottom) |
| `space` / `a` / `u` | Select / select all shown / clear the selection |
| `/` | Search |
| `d` | Delete the selection, or the cursor memory |
| `c` | Copy the path of the memory file |
| `s` | Cycle sort: project, name, size, date |
| Drag, double click, triple click (preview) | Select and copy text, a word, a line (3.16) |
| `Esc` | Clear the text selection, then the search |

### Orphans

| Key | Action |
| --- | --- |
| `↑↓` / `jk`, `PgUp`/`PgDn`, `Ctrl+U`/`Ctrl+D` | Move |
| `g` / `Home`, `G` / `End` | First / last row (preview focused: top / bottom) |
| `space` / `a` / `u` | Select / select the cursor group / clear the selection |
| `/` | Search |
| `d` | Delete the selection, or the cursor orphan |
| `c` | Copy the path of the orphan |
| `s` | Cycle sort within each kind: size, name, date |
| Drag, double click, triple click (preview) | Select and copy text, a word, a line (3.16) |
| `Esc` | Clear the text selection, then the search |

### Stats

| Key | Action |
| --- | --- |
| `↑↓` / `jk`, `PgUp`/`PgDn`, `Ctrl+U`/`Ctrl+D`, `g`/`G`, wheel | Scroll the page |
| `p` / `Enter` | Project picker |
| Click an underlined project | Open it in Sessions |
| `s` | Cycle project sort (size, cost, sessions) |
| any other key (`d`, `u`, `space`, `a`, `/`, `x`, ...) | `not available on Stats` |

### Dialogs

| Dialog | Keys |
| --- | --- |
| Delete confirmation | `y` deletes; `n` or `Esc` cancels; others ignored |
| Redact secrets | `↑↓` move, `space` toggle rule, `y` redacts; `n` or `Esc` cancels; others ignored |
| Search prompt | `Enter` keeps, `Esc` reverts, `Tab` switches depth (Sessions); paste inserts text |
| Rename prompt | `Enter` saves, `Esc` cancels; paste inserts text |
| Filter | `↑↓` move, `space` toggle, digits edit, `Enter` apply, `Esc` cancel |
| Export | `↑↓` move, `space` or `←→` change, `Enter` export, `Esc` cancel |
| Subagent / link picker | `↑↓` move, `Enter` select, `Esc` cancel; `q` quits |
| Project picker | type to filter, `↑↓` move, `Enter` open, `Esc` cancel |
| Help overlay | `↑↓`, `PgUp`/`PgDn`, `g`/`G` scroll; `Esc`, `?`, `F1`, `q` close |
