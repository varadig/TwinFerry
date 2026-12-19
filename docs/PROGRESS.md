# Progress

## M0 – skeleton, CI, config, logging

**Done**
- Module `twinferry`, package layout from SPEC §4.
- `internal/appdirs`: installed vs portable mode (`portable` marker or `--portable`), all file paths.
- `internal/config`: `sites.json`, `settings.json` (atomic writes, defaults), secrets (keychain; none in portable mode).
- `internal/logging`: JSON `slog`, rotation (5 files × 5 MiB), redaction of secret-named attributes.
- `cmd/twinferry-sh`: placeholder (exit code 2).
- `cmd/twinferry`: `--debug`, `--config-dir`, `--portable`; loads config, logs start, exits (no GUI yet).
- CI (`.github/workflows/ci.yml`): build, vet, test (Linux, Windows), race (Linux), golangci-lint,
  `CGO_ENABLED=0` cross-compile of `twinferry-sh` for all 7 targets.

**Not done**
- CI has never run (no git repository / remote yet).
- `go test -race` not run locally (needs CGO + gcc).

- Portable secret vault with master password (M6).
- Portable mode on a read-only exe dir only fails with an error; the offer to run without saving is pending (M6).

**Known issues**
- Windows: the 0600 mode is ignored; files rely on the inherited `%APPDATA%` ACL, so a custom
  `--config-dir` is only as private as its parent. An explicit ACL needs a direct `golang.org/x/sys` import.
- Log rotation is skipped while a second instance holds the log file open (Windows).

**Defaults chosen (change if wrong)**
- Module path `twinferry`; `go` directive 1.27.5.
- Own log rotation instead of a new dependency.
- Logs live in `logs/twinferry.log` (SPEC §8).
- `--config-dir` overrides the data directory but not the mode, even if it points outside the exe dir.
- Settings values out of range fall back to defaults; corrupt JSON is an error and is not overwritten.

**Next milestone (M1) prerequisites**
- `golang.org/x/crypto`, `github.com/pkg/sftp` (in SPEC §3).
- Go is at `%USERPROFILE%\sdk\go\bin` but not on PATH.
- gcc (MSYS2 mingw-w64) is missing; needed for M3 (Fyne) and local `-race`.
- Docker Desktop is installed but not running; needed for integration tests (M5).

## M1 – VFS, connections, `twinferry-sh ls` / `cp`

**Done**
- `internal/vfs`: `FS` interface, local and SFTP backends (cancellable, `posix-rename` when offered).
- `internal/conn`: auth chain (agent, key file, password, keyboard-interactive), stored secrets,
  own and `~/.ssh/known_hosts`, keepalive, redial on next use. Changed keys are never accepted.
- `internal/transfer`: stream copy (recursive, symlinks, mtime and permissions, `.twinferry.part` then rename,
  partial file removed on error or cancel, no local spooling between servers).
- `twinferry-sh`: `ls`, `cp [-r]`, `--accept-new-hostkey`, exit codes 0-5, `sftp://` and `site:` locations.
- `internal/testutil`: in-process SSH/SFTP server.

**Not done**
- `--on-conflict`, resume and the transfer queue (M2); `--mode` (M4).
- Other subcommands, `--json`, `-q`, `--version` (M7/M8). Sites can only be added by editing `sites.json`,
  and nothing stores passwords in the keychain yet.
- `--debug` adds debug records, not SSH/SFTP packet traces (SPEC §10).
- `~/.ssh/config` sites (optional in SPEC).

**Known issues**
- Not yet verified against a real OpenSSH server (only the in-process server); `-race` not run locally.
- Pageant support (0.77+ named pipe) and the Windows OpenSSH agent are untested.
- A server limiting auth attempts may reject a login when an agent holds many keys.
- `cp` refuses existing destination files until conflict policies exist.
- From Windows, permissions are not preserved (files get 0644, directories 0755).
- Git Bash (mintty) is not seen as a terminal, so no prompts appear there, and it rewrites `site:/path`
  arguments; use Windows Terminal, PowerShell or cmd.

**Defaults chosen (change if wrong)**
- Relative remote paths start in the site's initial directory, or home when unset.
- `golang.org/x/term` added to SPEC §3 (approved).

**Next milestone (M2) prerequisites**
- None.

## M2 – transfer queue, local/relay strategies, conflicts, resume

**Done**
- `internal/transfer`: in-memory queue with lazy directory scanning, parallelism 3, 2 per host,
  relay memory cap, pause/resume/cancel/retry-failed, events (progress at most 10 times a second).
- Conflict policies: ask (with apply to all), overwrite, skip, newer, size differs, resume, rename.
- Resume of partial files; retry with 1/2/4 s backoff and reconnect for transient errors.
- Move: rename on the same server, otherwise copy, size check, then delete the source.
- `twinferry-sh cp --on-conflict`, and a question on a terminal when it is omitted.
- No-local-disk test (`TMP`/`TEMP`/`TMPDIR` redirected) passes for server-to-server copies.

**Not done**
- No `mv` subcommand (M7) and no progress output in the CLI; the queue has both ready for the UI.
- Extra SFTP sessions per host (SPEC §4.2): all workers share one session per pane.
- SHA-256 verification (M5); only sizes are compared now.

**Known issues**
- Not verified against a real OpenSSH server; `-race` not run locally.
- Paused items keep their relay memory slot, so very many paused jobs can stall new transfers.
- Overwriting on a server without `posix-rename` removes the old file before renaming (not atomic).
- If the program is killed, a partial file stays; only `--on-conflict resume` reuses it.

**Next milestone (M3) prerequisites**
- `tview` and `tcell` (in SPEC §3).


## Local builds

- `build.ps1` builds `twinferry-sh` for Windows x86/x64/ARM64 and Linux x64/ARM64 into `dist/`.
- Linux was added as a GUI target (SPEC §13.1). Its build, packaging and CI jobs are pending
  (M3b/M8); `build.ps1` gets the GUI once it exists.

## M3 – `internal/look`, `internal/tui` in `twinferry-sh`

**Done**
- `look`: 16-colour palette, roles, four themes (user themes from `<config>/themes/`), Unicode and ASCII glyphs.
- `tui`: two panes (brief/full/detailed, sorting, marking, directory sizes), menus, key bar, queue line
  and window, F2/F5/F6/F7/F8, connect dialog, site manager (with keychain passwords), host key and
  password prompts, conflict dialog, log window, help, themes, mouse, Esc+digit.
- `twinferry-sh` without a command opens the interface.
- Tests on `tcell.SimulationScreen`, including SFTP against the in-process server and an 80x25 snapshot.

**Not done**
- F3 viewer, Alt+Enter properties/chmod, settings dialog (M6); Direct mode in the copy dialog (M4).
- Owner column in the detailed view; adjustable and saved column widths.
- Key bar layers while a modifier is held (terminals do not report it).
- Broken symlinks are not detected, so `panel.link.broken` is unused.

**Known issues**
- Mouse was tested only in the simulation; macOS and Linux terminals not at all.
- Deleting runs beside the transfer queue, not in it.
- The snapshot differs from the STYLE §4 mockup where the text of STYLE wins: centred titles,
  a ` SFTP ` badge without brackets, rows in name order.

**Next milestone (M3b) prerequisites**
- gcc (MSYS2 mingw-w64) on PATH for Fyne; `fyne.io/fyne/v2` and `golang.org/x/image` (in SPEC §3).
- The Px437 IBM VGA 9x16 font (CC BY-SA 4.0) has to be downloaded and credited.

## M3b – window host

**Done**
- `internal/ui/cellscreen`: `tcell.Screen` painted into an image; Px437 IBM VGA font with Go Mono
  fallback; box and block characters drawn procedurally; block cursor; only changed cells repainted.
- `internal/ui`: Fyne window, keyboard and mouse translation, paste and copy, drag and drop upload,
  window title and icon, font size (Ctrl+= / Ctrl+- / Ctrl+0), `fontFile` setting.
- `cmd/twinferry`: the window; `--selftest` and `--screenshot <png>`.
- `build.ps1` also builds `TwinFerry.exe` for Windows x86/x64 (w64devkit under `%USERPROFILE%\sdk`).
- `THIRD_PARTY.md`; CI installs the X11/GL headers on Linux.

**Not done**
- Window builds for Windows ARM64 (needs llvm-mingw) and Linux (needs a Linux toolchain); macOS.
- No icon or version resource in the `.exe` (M8).
- Key bar modifier layers (STYLE §4), "smooth scaling" option, About screen (the help window has the credit).
- A startup error of the window program is only written to the log (there is no console).

**Known issues**
- Typing and clicking are tested through the widget's methods, not with real operating system events;
  drag and drop and HiDPI scales other than 130% are untried.
- Dead keys and AltGr depend on Fyne's character events and are untested on a Hungarian layout.

**Next milestone (M4) prerequisites**
- Docker Desktop running, to check `ssh`, `rsync` and `scp` flags against real OpenSSH.

## Changed host keys

- The dialog has "Replace key": after typing `yes` the offered key becomes the only record of that
  address in TwinFerry's `known_hosts`, and the panel reconnects. `~/.ssh/known_hosts` is never written,
  so the `ssh` command keeps its old record.
- Not in the command line yet: `twinferry-sh hostkey list|remove` comes with M7.

## Rename, quick filter, releases

- Renamed to TwinFerry (module `github.com/varadig/TwinFerry`).
- Quick filter: typing narrows a panel; hidden files are never operated on. `+ - * space` stay
  commands until a filter is active.
- `release.ps1` tags; `.github/workflows/release.yml` publishes Windows x86/x64/ARM64 portable zips
  and Linux x64/ARM64 archives. Installers, signing and macOS are pending (M8).

