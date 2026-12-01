# Internals

How cc-resume reads `~/.claude`, and the mechanisms that make deleting and redacting safe on a directory that running Claude Code processes keep writing to. The README describes what the tool does; this document describes how it avoids doing the wrong thing. `AGENTS.md` lists the same mechanisms as rules for changing the code, and `docs/ux-flows.md` every screen and message.

## What Claude Code stores

Everything lives under `~/.claude` (`%USERPROFILE%\.claude` on Windows; `$CLAUDE_CONFIG_DIR` when set, or `--claude-dir`). The directory is always made absolute; an empty value or a failed home lookup is an error.

- `projects/<encoded cwd>/<id>.jsonl`: the transcript, one JSON record per line. The directory name is the working directory with every character outside `[A-Za-z0-9]` replaced by `-`; names starting with `-` decode to Unix paths.
- `projects/<encoded cwd>/<id>/`: `subagents/agent-*.jsonl` (with `.meta.json`), `tool-results/` and sometimes `custom-title.json`.
- `projects/<encoded cwd>/memory/`: memory files and their `MEMORY.md` index.
- `file-history/<id>/`: snapshots of edited files. Claude Code hard-links identical snapshots across sessions.
- `session-env/<id>/`: environment captured for the session.
- `tasks/session-<8 hex>/`, `teams/session-<8 hex>/`: task lists and team configurations, named after the first 8 characters of a session id. A team's `config.json` names its lead session.
- `sessions/<pid>.json`: one file per running Claude process, with `sessionId`, `procStart`, `startedAt` and `pidDomain` (host and pid namespace). It is the only liveness signal.

Titles come from `custom-title` records, then `custom-title.json`, then the AI title, then the first prompt. `continued-in` and `fork-context-ref` records link sessions. A transcript with only metadata records is a stub; one without a real user prompt is empty.

## Reading safely

- Transcripts are opened through `safeio.OpenRegular`: Lstat must show a regular file, the open refuses symlinks (`O_NOFOLLOW` where the OS has it) and the opened file must be the one Lstat saw. A FIFO, a device or a symlink named `*.jsonl` is never read, so nothing can block or redirect a read.
- Other files are read whole only through `safeio.ReadRegularLimited`: 1 MiB for small JSON files (pid files, subagent metadata, team configs, title files), 4 MiB for memory files.
- Lines longer than 32 MiB are skipped and counted; the preview, search, export and scan say how many. A file that cannot be read, or a text file over 128 MiB, counts as unscanned. A transcript with such a line is treated as having unknown tasks/teams references, so their data is kept.
- Directory listings use `os.ReadDir`, never glob patterns, because the Claude directory's own name may contain `[`, `*` or `?`.
- Text taken from transcripts, memory files or directory names is stripped of terminal control characters (C0, DEL, C1, bidi overrides) before it is stored or shown, then masked for secrets. Stripping comes first: a control character inside a key would hide it from the detector. The final screen is filtered again, keeping only colour sequences.

## Index cache

Parsed metadata is cached per transcript (path, size, mtime) in the per-user cache directory (`~/.cache/cc-resume`, `~/Library/Caches/cc-resume`, `%LocalAppData%\cc-resume`). The directory is `0700`, every file `0600`, every write goes through a temporary file and a rename. The cache records a version and the detector rule set, so a format or rule change rebuilds it. It holds only cleaned, masked text. Temporaries of a crashed write older than ten minutes are removed on the next write of that file, and a redaction keeps a concurrently running scan from writing back the entries it dropped.

## Liveness

A session is live when a pid file names it and that process runs:

- The pid must exist and, on Linux, its start time must match `procStart`, so a reused pid does not count. On macOS and Windows the process creation time is compared with `startedAt` instead.
- `pidDomain` names the host and pid namespace. A domain counts as this machine's once a running process of it has been matched; proven domains are remembered in `pid-domains.json` in the cache directory. A record of another domain (another host sharing `~/.claude`, a container) cannot be checked, so it counts as live, shown as `◐`, and every refusal names its pid file.
- The check fails closed: when `sessions/` cannot be listed, or the pid file of a running pid cannot be parsed, every write is refused.
- Liveness is checked when a plan is made and again before each file is removed or rewritten.

Because the pid file is the only signal, a session whose files changed less than a minute ago may still be in use. Redaction and rename refuse it; delete includes it with a warning. Timestamps more than 5 minutes in the future count as clock skew, not as recent activity.

## Ownership of shared data

Deleting a session removes its transcript, its session directory, `file-history/<id>`, `session-env/<id>`, and the `tasks`/`teams` entries of its prefix, but only what nobody else can claim:

- When the same id has transcripts in two project directories, the shared entries belong to both copies and stay.
- `tasks/session-<prefix>` and `teams/session-<prefix>` follow the prefix only when no other session shares it, and a team only when its `config.json` names the session as lead.
- After `/clear` a Claude process gets a new session id but keeps using the tasks and teams of its former id. Those entries therefore also belong to every transcript that references them (`team_name`, `<name>@session-<8 hex>`) and to any running process when they changed after it started.
- When a project directory cannot be read (including a symlink to an unmounted disk), another copy may hide in it, so shared data is kept for every session.
- Ownership is recomputed from a fresh listing right before shared data is removed. A plan whose session files changed after it was made is refused as a whole.
- Results count what was already gone apart, and the freed size is only what this process removed.

The Orphans tab applies the same ownership in reverse: an entry is an orphan only when no transcript, reference or running process claims it. An unreadable `projects/` is an error, never "no sessions"; with no transcript at all, orphans are listed but never deleted, and an entry changed after the scan is kept.

## Path containment

Every path that is deleted or written must lie strictly inside the Claude directory and carry the session id (or its `session-<prefix>`) in its final component. Containment is decided on resolved paths: symlinks are resolved through the longest existing prefix, and paths compare case-insensitively on macOS and Windows. A symlink placed directly in the Claude directory for `projects`, `file-history`, `session-env`, `tasks` or `teams` makes its target part of the directory; a symlink anywhere deeper never does. Directories are removed with `os.RemoveAll`, which does not follow links.

A file is written only when it is a regular, non-symlink file whose resolved path lies inside a directory the session itself owns.

## Writing safely

- **Identity**: plans record each file's device and inode. A write opens the file without following links, compares identity and link count with the plan, and skips the file as `changed since planning` on any difference.
- **Atomic replacement**: nothing is rewritten in place. Every new content goes to a temporary file created next to the target (`os.CreateTemp`) and renamed over it, keeping owner (where allowed), permissions and modification time. On Windows, which cannot rename over an open file, the original is closed after the last identity check and its name compared once more before the rename.
- **Rename**: the transcript and `custom-title.json` are both checked before anything is written. The title file is replaced first and restored if appending the record fails, so the two never disagree.
- **Memories**: files are removed only when they are still the planned files; `MEMORY.md` is rewritten only while it is still the file that was read (identity, size and mtime), and a project whose memory changed within the last minute is skipped.

## Redaction

- A transcript line is edited on its raw bytes, in whatever JSON spelling Claude Code wrote (escapes included), so every other line stays byte-identical. After the edit each line must still be valid JSON and must no longer contain the value; if any line fails, the whole file stays untouched and is reported as failed.
- Every string of a line is scanned: object keys, repeated keys, nested JSON in strings. Only base64 data of 8192 characters or more under `signature` or `data` is skipped.
- UTF-16 text files are decoded, redacted and written back in the same encoding; one that does not round-trip fails.
- Hard-linked files (file-history snapshots shared between sessions) are redacted only when every link belongs to a session of the same batch. The redacted file is built once and each link name is then replaced by its own copy: every intermediate state is a complete file, and the links stop sharing an inode. A link created during the replacement is reported. On network and FUSE file systems, where the old file's link count may not reach zero, the result carries a warning.
- Each rewritten file is rescanned. A killed process can leave a temporary `.cc-resume-redact-<random>` (mode 0600) holding a partly redacted copy; whoever takes the write lock next removes them first, and the Orphans tab lists any left as `temp`.

## Locking and concurrency

- Every destructive action holds an advisory lock on `.cc-resume.lock` inside the Claude directory (empty, `0600`), so it covers every cc-resume process using that directory whatever its cache or user. A lock file that cannot be created refuses the action; one replaced between opening and locking is retried three times. Dialogs probe the lock without taking it, so a busy directory is reported before you confirm.
- Read-only scans and `--dry-run` never lock and create nothing in the Claude directory.
- The interface runs one write job at a time. While it runs, quit, resume, tmux and suspend (`Ctrl+Z`) are refused; `Ctrl+C` twice within two seconds, or a stop signal, cancels between files. The command line finishes the current file on a signal and exits with an error.
- Writes are refused while a rescan runs, and a rescan that started before a write ended runs again, so a deleted row never comes back.
- Keys that act on a session re-check its transcript first and drop rows that vanished.

## Secret scanning

The scan reads each session's transcript, subagents, tool results and file-history text files, in parallel by file, with a per-file cache (path, size, mtime) in the cache directory. Rules match AWS keys and tokens, PEM private keys, GitHub, GitLab, Slack, Anthropic and OpenAI tokens, JWTs, credentials in URLs and generic `password`/`token`/`secret`/`api_key` assignments, with checks that drop placeholders, UUIDs and hashes.

A keyword index finds every rule keyword in one pass, and each rule's regexp runs only where a match can start. A differential test and a fuzz target keep this engine equal to the plain per-rule matcher.

Cleartext never leaves `internal/secrets`. A finding keeps the rule, a masked form (first and last characters only), an HMAC-SHA256 of the value under a per-install key (`secrets.key` in the cache directory) and its position. Two scans never hash under different keys at the same time.

## Exports

Markdown and HTML exports mask secrets after stripping control characters. HTML links keep their `href` only for relative targets and `http`, `https` and `mailto`, and each page carries a Content-Security-Policy that forbids scripts and network loads. Export files are created exclusively (never overwriting), and an export directory inside the Claude directory is refused.

## Commands that leave the program

A session id reaches a command line only when it has the shape of an id. `Enter` replaces the process (`exec`) on Unix and runs claude as a child on Windows; tmux gets separate arguments, never a shell string. The copied resume command quotes the directory, the id and the claude path for the shell (POSIX quoting, or PowerShell quoting that doubles every quote character, typographic ones included).
