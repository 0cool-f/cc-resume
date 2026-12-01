# cc-resume

Fast TUI to browse, resume, export and clean up Claude Code sessions, with in-place secret scanning and redaction.

```
 1 Sessions   2 Memories   3 Orphans   4 Stats
6 of 6 · 3.7 KiB
╭─ Sessions · sort: date ────────────────────────────────╮╭─ Terraform state migration to S3 ────────────────────────────────────╮
│         DATE ▼      TITLE                   MSGS   SIZE││/home/me/src/infra · b2c3d4e5-0000-4000-8000-000000000002             │
│         20/10 10:12 Fix flaky invoice expo…    4   1.2K││⚠ 1 secret: aws-access-key-id×1 (n/N)                                │
│    ⚠ 1 19/10 09:12 Terraform state migrat…    2   674B││━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━│
│         17/10 09:12 Add retry with backoff…    2   629B││⚠ Secrets in this session: 1                                         │
│         14/10 09:12 Dark mode for the docs…    2   614B││n/N jump: 1 · listed only: 0 (thinking, tool results, subagents)      │
│         09/10 09:12 Rotate the CI deploy k…    2   583B││  aws-access-key-id  AKIA…F9  ×1  main                                │
│  ○      03/10 18:00 (untitled)                 0    72B││                                                                      │
│                                                        ││▌ You                                                                 │
│                                                        ││  Move the terraform state to S3 with locking.                        │
│                                                        ││▌ Claude                                                              │
│                                                        ││  Done. The backend now uses the bucket  tf-state-prod  with          │
│                                                        ││  DynamoDB locking; the key used for the test was AKIA…F9.            │
╰────────────────────────────────────────────────────────╯╰──────────────────────────────────────────────────────────────────────╯
⏎ resume · o tmux · c copy cmd · space select · d delete · / search · r filter · S secrets · x redact · ? help · q quit
```

`claude --resume` offers a picker, but once you have more than a handful of sessions you cannot tell them apart, read them before resuming, or get rid of the dozens of empty and abandoned ones. Meanwhile transcripts, subagent logs, tool outputs and file snapshots grow to gigabytes. cc-resume puts every session of `~/.claude` in one sortable table with a live preview, and lets you resume, export, redact or delete them. It is a single static binary for Linux, macOS and Windows.

> **Deletion is permanent.** There is no trash and no undo. Every destructive action shows exactly what it will remove and asks for confirmation, refuses sessions that are still running, and can be rehearsed with `--dry-run`.

## Features

- **Browse and resume**: date, project, title, message count and on-disk size per session; sort, search titles or full text, scope to a project. `Enter` resumes the session in its own directory, `o` in a new tmux window.
- **Read before you resume**: a preview renders the transcript with Markdown and syntax highlighting, loads older exchanges as you scroll, and opens subagent transcripts and linked (continued or forked) sessions.
- **Find leaked secrets**: a background scan flags AWS keys, private keys, GitHub, GitLab, Slack, Anthropic and OpenAI tokens, JWTs, credentials in URLs and password assignments. Values are only ever shown masked (`AKIA…F9`).
- **Redact them in place**: replace the secrets with `[REDACTED:<rule>]` in transcripts, subagents, tool outputs and file snapshots, without touching anything else.
- **Clean up**: select by hand or with a filter (empty, older than, fewer messages, larger than, continued elsewhere, with secrets) and delete everything a session owns, and nothing that another session still uses.
- **Memories and orphans**: review and delete Claude's per-project memory files (the `MEMORY.md` index is updated), and leftover data whose session is gone.
- **Stats and export**: disk use by category, project and month; export a session to Markdown or HTML, secrets masked.

## Download

**Linux and macOS**, into `~/.local/bin` (no root; run it again to update):

```sh
curl -fsSL https://raw.githubusercontent.com/0cool-f/cc-resume/main/install.sh | sh
```

**Windows**, in PowerShell, into `%LOCALAPPDATA%\Microsoft\WindowsApps` (no administrator rights; run it again to update):

```powershell
irm https://raw.githubusercontent.com/0cool-f/cc-resume/main/install.ps1 | iex
```

Both check the download against the release checksums and refuse one that does not match; `CC_RESUME_VERSION=v0.1.0` installs a given release and `CC_RESUME_INSTALL_DIR=...` another directory. `install.sh` needs `curl` or `wget` and any POSIX `sh`; `install.ps1` runs in Windows PowerShell 5.1 and PowerShell 7. On macOS `~/.local/bin` is not in `PATH` by default: the installer prints the line to add to `~/.zshrc`. The scripts come from the `main` branch ([`install.sh`](install.sh), [`install.ps1`](install.ps1)); to read one first, download it and run `sh install.sh` or `.\install.ps1`.

The release has six binaries, `cc-resume_linux_amd64`, `cc-resume_linux_arm64`, `cc-resume_darwin_amd64`, `cc-resume_darwin_arm64`, `cc-resume_windows_amd64.exe` and `cc-resume_windows_arm64.exe`, with a `SHA256SUMS` file.

**macOS and Linux with Homebrew** (this repository is its own tap):

```sh
brew tap 0cool-f/cc-resume https://github.com/0cool-f/cc-resume
brew install 0cool-f/cc-resume/cc-resume      # update: brew upgrade cc-resume
```

**Windows with Scoop** (this repository is its own bucket):

```powershell
scoop bucket add cc-resume https://github.com/0cool-f/cc-resume
scoop install cc-resume/cc-resume              # update: scoop update cc-resume
```

**By hand**: download a binary and `SHA256SUMS` from the [latest release](https://github.com/0cool-f/cc-resume/releases/latest), check it with `sha256sum -c --ignore-missing SHA256SUMS` (`shasum -a 256 -c --ignore-missing SHA256SUMS` on macOS) and put it in your `PATH`. Binaries are static and built reproducibly; each release carries a signed build-provenance attestation (`gh attestation verify <file> --repo 0cool-f/cc-resume`). On macOS a file downloaded through a browser is quarantined: `xattr -d com.apple.quarantine cc-resume`. On Windows a SmartScreen prompt can be answered with "Run anyway"; run cc-resume from Windows Terminal, PowerShell or cmd, and a `--claude-bin` there needs one of the `PATHEXT` extensions (`.exe`, `.cmd`, ...).

**From source**: you need Podman and `make`, no Go toolchain on the host. `make build` produces `bin/cc-resume`, `make install` copies it to `~/.local/bin`, and `make release` builds every release binary into `dist/` exactly as the release workflow does.

## Usage

Run `cc-resume` in a terminal. The screen has four tabs (`1` Sessions, `2` Memories, `3` Orphans, `4` Stats), a list on the left and a preview on the right (stacked on a narrow screen); `Tab` moves the focus, `?` shows every key.

A typical clean-up: `r` to filter, say, sessions older than 90 days with fewer than 3 messages; `a` to select the matches; `d` to see the plan with every path and the space freed; `y` to delete. To deal with leaked secrets: `S` scopes the list to sessions with findings, `n`/`N` jump between them in the preview, `x` opens the redaction dialog where you choose the rules.

From the command line:

```sh
cc-resume --list                          # print the session table and exit
cc-resume --delete <id>... --dry-run      # show what would be removed
cc-resume --delete <id>... --yes          # remove, without a prompt
cc-resume --redact <id>... --dry-run      # show what redaction would change
cc-resume --redact <id>... --yes          # redact, without a prompt
```

When stdout is not a terminal (`cc-resume | less`) and no mode flag is given, cc-resume prints the same table as `--list` instead of starting the interface; `--delete` and `--redact` never need a terminal. Exit codes: `0` success, `1` error (including a `--delete` or `--redact` stopped part-way), `2` bad flags, `130` stopped by Ctrl+C (`143` for SIGTERM, `129` for SIGHUP).

Sessions are named by full id or a unique prefix of at least 8 characters. An id that exists in two project directories must be narrowed with `--project <dir>` or given as `<projectdir>/<id>` (project directory names start with `-`, so put `--` before such arguments: `cc-resume --delete --dry-run -- -home-me-x/<id>`).

| Flag | Meaning |
| --- | --- |
| `--claude-dir DIR` | Claude Code data directory (default `$CLAUDE_CONFIG_DIR`, then `~/.claude`) |
| `--dry-run` | Never change Claude data; show what a delete, redaction, rename or memory/orphan delete would do (exports are still written) |
| `--yes` | Confirm a non-interactive `--delete` or `--redact` |
| `--project DIR` | With `--delete` or `--redact`: only sessions of that project (directory name or working directory) |
| `--export-dir DIR` | Where exports go (default: the launch directory) |
| `--claude-bin PATH` | claude executable for `Enter` and `o` (default `$CLAUDE_BIN`, then `claude` in PATH) |
| `--theme auto\|dark\|light` | Colour theme; `dark` and `light` also paint the background, `auto` reads `COLORFGBG` before asking the terminal |
| `--no-color` | No colours, only text attributes (bold, reverse, faint); also on when `NO_COLOR` is set to any non-empty value or `CLICOLOR` is `0` |
| `--no-mouse` | No mouse capture, so the terminal's own text selection works |
| `--no-secrets` | Skip the secret scan |
| `--no-cache` | Neither read nor write the index and secrets caches |
| `--no-anim` | No spinner animation or success flash (also the default when not on a terminal) |
| `--version` | Print the version and exit |

## Keys

`?` or `F1` shows the full list inside the program; [docs/ux-flows.md](docs/ux-flows.md) describes every screen and message.

| Key | Sessions |
| --- | --- |
| `↑↓` `jk` `PgUp` `PgDn` `g` `G` | Move (or scroll, when the preview has the focus) |
| `Enter` / `o` | Resume here and quit / resume in a new tmux window |
| `/` | Search titles and metadata; `Tab` in the prompt switches to full text |
| `s`, `p`, `r` | Cycle the sort, scope to the launch directory's project, open the filter dialog |
| `Space`, `a`, `u` | Select the row, select everything shown, clear the selection |
| `d`, `x`, `e`, `R` | Delete, redact secrets, export, rename (the selection, or the row under the cursor) |
| `S`, `n` / `N` | Only sessions with secrets; next / previous masked secret in the preview |
| `]` / `[`, `Ctrl+N` / `Ctrl+P` | Next / previous user prompt; next / previous full-text search match (opened at the first one, matches marked) |
| `A`, `L` | Open a subagent transcript; jump to a linked session |
| `t`, `c` | Toggle tool details; copy the resume command |
| `Esc` | Clear the text selection, close the subagent view, then the scope |

| Key | Everywhere |
| --- | --- |
| `1`-`4`, `Tab` | Switch tab; switch the focus between list and preview |
| `Ctrl+R` | Rescan sessions, live marks, sizes and secrets |
| `q`, `Ctrl+C` | Quit (while a write runs, a second `Ctrl+C` within 2 s aborts it after the current file) |
| `Ctrl+Z` | Suspend to the shell, `fg` resumes (Linux and macOS; refused while a write runs) |
| Mouse | Click a row or a column header to sort, wheel to scroll, drag in the preview to select and copy text; click a single-key hint in the last row to press that key |

Memories and Orphans use the same keys for moving, searching (`/`), selecting and deleting (`d`); `c` copies the path. On Stats, `p` opens a project in Sessions and `s` changes the sort.

Pasting text (bracketed paste) works in the search, filter and rename prompts and is ignored anywhere else; line breaks become spaces and control characters are dropped. The window must be at least 60 columns by 12 rows; below that only `Window too small: WxH (minimum 60x12)` is drawn, the keys keep working and the mouse is ignored. The pane with the focus has a heavy border (`┏━┓`), the other a rounded one (`╭─╮`), so focus shows without colour (`--no-color`).

## Safety

cc-resume works on the real data of running Claude Code processes, so every write is guarded:

- **Running sessions are never touched.** A session is live when a process listed in `~/.claude/sessions/` runs it; the check is repeated before every file, and when it cannot be made (an unreadable pid file, a process on another host or in a container, shown as `◐`) the session is treated as live and the message says why. Sessions modified in the last minute are refused for redaction and rename, and flagged in the delete dialog.
- **Only what a session owns is deleted.** Data shared with another session (another copy of the same id, a team or task list another session still uses) is kept, and ownership is recomputed right before removal. Every path is checked to lie inside the Claude directory, with symlinks resolved.
- **Writes are atomic.** Nothing is rewritten in place: new content goes to a temporary file that is renamed over the original, keeping permissions and modification time, and a file that changed since the plan was made is skipped.
- **Redaction never breaks a transcript.** Each edited line must still be valid JSON and no longer contain the value, or the whole file is left untouched. Hard-linked snapshots are split so each session gets its own redacted copy.
- **One writer at a time.** An advisory lock in the Claude directory stops two cc-resume instances from writing at once.
- **Secrets stay masked.** Values are never stored, logged or shown in clear: the caches and the screen hold only masked forms and keyed hashes, and exports are masked too. Redaction removes secrets from your disk only: anything already sent to the API should be rotated.

[docs/internals.md](docs/internals.md) explains the storage layout and each of these mechanisms in detail.

## Platforms

| | Linux | macOS | Windows |
| --- | --- | --- | --- |
| Resume with `Enter` | replaces the process | replaces the process | runs claude as a child, same exit code |
| `o` tmux window | yes (needs `$TMUX`) | yes, with tmux installed | no |
| Clipboard | `wl-copy`, `xclip`, `xsel`, OSC 52 | `pbcopy`, OSC 52 | `Set-Clipboard`, `clip`, OSC 52 |
| Caches | `~/.cache/cc-resume` | `~/Library/Caches/cc-resume` | `%LocalAppData%\cc-resume` |

Use a terminal with mouse and OSC 52 support (most modern ones; on Windows, Windows Terminal rather than the legacy console).

## Contributing

The code layout, the build (everything runs in Podman through the Makefile) and the rules every change must keep are in [AGENTS.md](AGENTS.md). CI runs the tests natively on Linux, macOS and Windows.

## License

[AGPL-3.0](LICENSE).
