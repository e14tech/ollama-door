# Changelog

## 2.2.0 (2026-12-18)

- Optional per-caller memory. `recall_command` runs once at login, and a tool command may use door-filled `{usernum}`, `{user}`, and `{node}`. Existing configs with neither keep working unchanged. `gomem` is an example CLI, not a dependency.
- `DOOR32.SYS` line 5 and `DOOR.SYS` line 26 supply the BBS user record number. Missing, blank, zero, or non-numeric values stay unavailable.
- The model cannot declare or send `usernum`, `user`, or `node`. If a tool needs one of those values and the drop file did not provide it, that tool call fails without starting the binary.
- A missing recall binary, timeout, non-zero exit, or bad JSON is logged and the chat session continues. Empty facts leave the system prompt alone. Non-empty facts are appended as `Things you know about this caller:`.
- BBS sessions on the green theme probe the terminal once with an ANSI Cursor Position Report before the chat loop. A reply with at least 20 columns turns on ANSI mode and uses that width. No reply within about 500 ms falls back to plain ASCII and the configured width.
- Width precedence is an explicit `-width` flag, then a detected CPR size in ANSI mode, then the config `"width"` field, then 80.
- The door wraps echoed input itself and ends each full row with CRLF, using the same one-column-short rule as AI replies, so a terminal autowrap plus CRLF cannot insert a blank line.
- ANSI mode backspaces across a wrapped row with cursor-up and a column move. Left and right arrows edit the current line. Up and down arrows stay ignored. Plain ASCII mode never writes an escape byte of its own and keeps `\b \b` backspace.

## 2.0.0 (2026-12-02)

- Tools are defined only in the JSON config. The door runs each command directly, requires JSON on stdout, and sends that JSON back to the model.
- The caller sees a status line (`status`, or `Checking...`) and the answer. Tool arguments, JSON, and tool messages stay off the screen.
- One caller line can run tools at most three times. The next request tells the model tools are unavailable.
- A tool that returns `{"error":...}` or exits non-zero is logged as `ok=false` with a short summary. The model still receives the JSON when it is valid.
- Streamed tool calls are kept by index, so a repeated list does not run twice.
- `-think` defaults to on. If a model rejects the field, the door retries once without it and stops sending it for the rest of the call.
- While think is on, the caller sees a plain-ASCII `Thinking` row that clears when the answer or a tool status line starts. Think off does not show it.

## 1.0.4 (2026-11-29)

- `-think` and the `"think"` config key send Ollama's `think` field. The default is off. A model that rejects the field is retried once without it, and the caller does not see that error. Thinking text is never shown.

## 1.0.3 (2026-11-26)

- `-echo auto` echoes whenever `-dropfile` is set. Synchronet Standard I/O on Linux is untranslated and often a pty, so the old "not a terminal" check left echo off and the caller saw no typing. Without a drop file, auto still echoes only when stdin is not a character device.

## 1.0.2 (2026-11-26)

- Wrapped rows stop one column short of the screen (79 on 80 columns, 39 on 40). A full row makes SyncTERM autowrap, and the door's CRLF was then adding a blank line. Replies, the banner, and status lines all use that limit.

## 1.0.1 (2026-11-26)

- Session logs are quiet by default. Turn lines and other INFO records no longer go to the caller's stderr.
- `-log` writes the log file. `-verbose` copies those lines to stderr for local debugging. `-logchat` applies only when one of those is on.
- During a call, Ollama's raw error stays in that log. The caller still sees only the short friendly line. Startup failures (bad flags, a bad config file, a log file that will not open) still print on stderr before the screen starts.
- The door echoes keystrokes and accepts Enter as CR, CRLF, LFCR, or CR NUL. A BBS does not do that for a Standard I/O door, so without it SyncTERM showed a cursor and ignored typing. `-echo auto` (the default) echoes when stdin is not a terminal. `-echo on` and `-echo off` force it. Backspace, DEL, and Ctrl-U edit the line. Ctrl-C or Ctrl-D on an empty line quits. `-maxinput` caps the line (default 500).

## 1.0.0

First release of ollama-door, a BBS door that chats with a local Ollama server.

- Streams `POST /api/chat` and writes the reply as 7-bit ASCII, word-wrapped, with CRLF line endings.
- `mono` sends no ANSI. `green` is bright green on black using classic 16-color SGR only. SyncTERM's palette chooses the exact shade.
- Reads `DOOR32.SYS` and `DOOR.SYS` for the caller's alias, ANSI flag, minutes left, and node number.
- `-idle` hangs up a quiet prompt. The drop-file minutes are a separate session clock, with warnings at 5 minutes and 1 minute, and `-maxmin` can cap that budget.
- A dropped carrier (EOF, a broken stdout, `SIGHUP`, `SIGINT`, `SIGTERM`) exits quietly and cancels a reply that is still streaming.
- Ollama failures become a short ASCII line and the `>` prompt returns. `-timeout` cancels a reply that stops producing text.
- Optional JSON config in `-config`. Explicit command-line flags win over the file. Built-in defaults fill the rest.
- `-log` writes a `log/slog` text log. `%n` and `{node}` become the node number. Chat text is omitted unless `-logchat` is set.
- `-version` prints the version string baked in at build time.
