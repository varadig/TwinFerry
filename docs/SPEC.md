# TwinFerry – Specification

Dual-pane file manager (Total Commander / WinSCP style) written in Go. Each pane can be
the local file system or an SFTP connection. The key feature: **copying between two
remote SFTP servers without the data ever touching the client machine's disk**, and,
whenever the network allows, **without the data passing through the client at all**
(the two servers talk to each other directly).

---

## 1. Terminology

| Term | Meaning |
|---|---|
| **C** (client) | The machine running TwinFerry. |
| **A** (source) | Remote SSH/SFTP host in the source pane. |
| **B** (destination) | Remote SSH/SFTP host in the destination pane. |
| **Direct mode** | TwinFerry starts a copy process *on A* (or B) that transfers data straight A↔B. C only orchestrates. |
| **Relay mode** | TwinFerry streams bytes A → C (RAM only) → B. Never written to C's disk. |
| **Site** | Saved connection profile (host, port, user, auth method, initial dir). |

## 2. Goals / non-goals

**Goals (v1)**
- Two independent panes; each pane: `Local` or any saved/ad-hoc SFTP site.
- Browse, select, copy, move, rename, mkdir, delete, chmod, refresh – in both panes.
- Copy/move in any direction: Local↔SFTP, SFTP↔SFTP (same host), SFTP(A)↔SFTP(B).
- A→B transfer: Direct mode preferred, Relay mode as automatic fallback; never a temp file on C.
- Background transfer queue with progress, speed, ETA, pause/cancel/retry.
- Host key verification, OS-keychain password storage, SSH key + agent auth.
- Two front ends over the same core:
  - **TwinFerry** – GUI: native window (Fyne host) showing the same DOS Navigator-style
    character-grid UI as the shell version, plus native clipboard, drag & drop, font scaling.
  - **twinferry-sh** – shell/console version: full-screen dual-pane TUI (Midnight Commander style)
    with no arguments, scriptable CLI with subcommands (`ls`, `cp`, `mv`, `rm`, `mkdir`, `sites`).
- Release targets (§13): Windows x86 / x64 / ARM64, macOS Intel / Apple Silicon; the shell
  version additionally Linux x64 / ARM64. Every target ships as **portable** and **installer** build.

**Non-goals (v1)**: FTP/FTPS/WebDAV/S3, built-in editor (F4 opens external editor in v2),
directory synchronization, scripting, WinSCP/Total Commander config import (v2).

## 3. Tech stack

| Concern | Choice |
|---|---|
| Language | Go, latest stable (≥ 1.24), modules |
| SSH | `golang.org/x/crypto/ssh`, `.../ssh/agent`, `.../ssh/knownhosts` |
| Terminal input | `golang.org/x/term` (TTY detection, no-echo password prompts) |
| SFTP | `github.com/pkg/sftp` (concurrent reads/writes enabled) |
| GUI host | `fyne.io/fyne/v2` – window, raster, input only (needs CGO + gcc on Windows, e.g. MSYS2/mingw-w64) |
| Glyph rendering (GUI) | `golang.org/x/image/font/opentype`, bundled fonts per STYLE §9 |
| Secrets | `github.com/zalando/go-keyring` |
| SSH config (optional) | `github.com/kevinburke/ssh_config` |
| Logging | `log/slog` (file + in-app log view) |
| TUI (shell version) | `github.com/rivo/tview` + `github.com/gdamore/tcell/v2` (pure Go) |
| Portable secret vault | `golang.org/x/crypto/argon2` + `chacha20poly1305` |
| Windows exe resources (twinferry-sh) | `github.com/tc-hib/go-winres` (icon, version info) |
| Windows installer | Inno Setup 6 (x86, x64, ARM64) |
| macOS packaging | `fyne package` → `.app`; `hdiutil` → `.dmg`; `pkgbuild`/`productbuild` → `.pkg` |
| CI / release | GitHub Actions matrix (§13.4) |

The core (`internal/vfs`, `internal/conn`, `internal/transfer`, `internal/config`, …) imports
neither Fyne nor tview. `twinferry-sh` must build with `CGO_ENABLED=0` (static, cross-compilable).

## 4. Architecture

```
cmd/twinferry/            GUI main: wiring, flags (--debug, --config-dir, --portable)
cmd/twinferry-sh/         shell version: TUI (no args) + CLI subcommands, CGO_ENABLED=0
internal/
  look/               palette, roles, themes, glyph sets, layout metrics (STYLE.md)
  tui/                ALL screens (tview): panes, menus, dialogs, queue, viewer, log
  cli/                subcommand parsing, plain/JSON output, exit codes
  appdirs/            resolves config/log/data dirs for installed vs portable mode
  config/             sites.json, settings.json, keyring access
  conn/               SSH dial, auth chain, host-key check, keepalive, reconnect, pool
  vfs/                FS interface + backends: local, sftp
  remote/             exec helpers on an SSH host: shell quoting, capability probe
  transfer/           queue, jobs, planner (strategy selection), strategies
    relay.go          stream copy via RAM
    direct.go         server-to-server copy (rsync/scp/sftp run on A or B)
    samehost.go       copy-data@openssh.com / remote cp
    local.go          plain upload/download/local copy
  agentbridge/        in-memory ssh-agent served to A for Direct mode, ephemeral keys
  ui/                 Fyne host: window, cellscreen (tcell.Screen on canvas.Raster), clipboard, OS drag & drop
testdata/, test/integration/ (docker compose with two sshd containers)
```

### 4.1 VFS interface

```go
type FS interface {
    ID() string                       // "local" or "sftp://user@host:port"
    Kind() Kind                       // Local | SFTP
    List(ctx context.Context, dir string) ([]Entry, error)
    Stat(ctx context.Context, p string) (Entry, error)
    Lstat(ctx context.Context, p string) (Entry, error)
    Open(ctx context.Context, p string) (ReadSeekCloser, error)
    Create(ctx context.Context, p string, flags OpenFlags) (WriteSeekCloser, error)
    Mkdir(ctx context.Context, p string, perm fs.FileMode) error
    MkdirAll(ctx context.Context, p string, perm fs.FileMode) error
    Remove(ctx context.Context, p string) error
    RemoveAll(ctx context.Context, p string) error
    Rename(ctx context.Context, from, to string) error   // posix-rename@openssh.com when available
    Chmod(ctx context.Context, p string, m fs.FileMode) error
    Chtimes(ctx context.Context, p string, atime, mtime time.Time) error
    Readlink(ctx context.Context, p string) (string, error)
    Symlink(ctx context.Context, target, link string) error
    Join(elem ...string) string        // path.Join for SFTP, filepath.Join for local
    Home(ctx context.Context) (string, error)
    Close() error
}

type Entry struct {
    Name    string
    Size    int64
    Mode    fs.FileMode
    ModTime time.Time
    IsDir, IsLink bool
    LinkTarget string
}
```

SFTP backends additionally expose `SSH() *ssh.Client` for exec/agent features (via a separate
`RemoteHost` interface, not on `FS`).

### 4.2 Connections (`internal/conn`)
- Auth chain, in order configured per site: ssh-agent (Pageant / Windows OpenSSH agent pipe /
  `SSH_AUTH_SOCK`), private key file (with passphrase prompt), password, keyboard-interactive.
- Host keys: own `known_hosts` file in config dir, plus read-only `~/.ssh/known_hosts`.
  Unknown key → dialog with SHA256 fingerprint (Accept once / Accept & save / Cancel).
  Changed key → hard error dialog, no "accept" shortcut that is the default button.
- Keepalive: `keepalive@openssh.com` every 30 s; 3 misses = dead → auto-reconnect on next op.
- One `ssh.Client` per site per pane; transfers open extra SFTP subsystems on the same client
  (max configurable, default 4) instead of new TCP connections.

## 5. Transfer planner – strategy selection

| Source → Dest | Strategy |
|---|---|
| Local → Local | `local` (os copy) |
| Local → SFTP / SFTP → Local | `local` (upload/download, pkg/sftp concurrent I/O) |
| SFTP(A) → SFTP(A) (same `ID()`) | `samehost`: `copy-data@openssh.com` extension → else remote `cp -p` via exec → else `relay` |
| SFTP(A) → SFTP(B) | `direct` if preflight passes, else `relay` (user may force either in the copy dialog) |
| Move, same host | `Rename` (no data copy) |
| Move, different hosts | copy with chosen strategy → verify → delete source |

**Hard invariant:** for any SFTP→SFTP job, no strategy may create a file on C
(no `os.CreateTemp`, no spool files, no swap-backed buffers beyond normal RAM).
Integration tests assert this (see §11).

### 5.1 Direct mode (server-to-server)

C opens an exec session on one remote host and runs a standard tool there that connects
to the other host. Default direction is **push** (run on A, write to B); if A cannot reach B
but B can reach A, use **pull** (run on B, read from A).

**Preflight** (cached per host pair for the session, re-run on failure):
1. `uname -s` on A and B – Direct is only allowed for POSIX shells (Linux, *BSD, macOS).
   Windows OpenSSH servers → Relay.
2. Tool probe: `command -v rsync scp sftp ssh` on both.
3. Reachability + auth: on A run
   `ssh -o BatchMode=yes -o ConnectTimeout=5 -p <portB> <ssh-opts> <userB>@<hostB> true`
   with the in-memory agent forwarded (§5.2). `hostB` is the address *as A should see it*;
   site setting `direct.addressFromPeers` overrides it (e.g. internal IP), default = same as C uses.
4. On failure, try the pull direction symmetrically. Both fail → Relay, reason shown in the
   copy dialog and log.

**Authentication of A→B (no secrets written to A's disk):**
- C runs an **in-memory ssh-agent** (`agent.NewKeyring()`) that contains *only* the key(s)
  for B. It is served to A over agent forwarding on that one SSH session
  (`agent.ForwardToRemote` + `agent.RequestAgentForwarding`). The user's system agent is
  **never** forwarded.
- If B's site uses a private key → that key is added to the keyring
  (`AddedKey{LifetimeSecs: job duration bound, ConfirmBeforeUse: false}`).
- If B's site uses a password → Direct requires an **ephemeral key**, only after explicit
  user consent (checkbox in copy dialog, remembered per site):
  - generate ed25519 keypair in memory;
  - append to B's `~/.ssh/authorized_keys` via B's SFTP connection:
    `restrict,expiry-time="<now+2h UTC YYYYMMDDHHMM>" ssh-ed25519 AAAA... twinferry-ephemeral-<uuid>`
    (`expiry-time` requires OpenSSH ≥ 8.2 on B; probe `ssh -V`, otherwise only `restrict`);
  - add private key to the in-memory keyring;
  - remove the line after the job (deferred, also on cancel/error) and on every app start
    sweep all connected sites for stale `twinferry-ephemeral-*` lines.
  - Edit of `authorized_keys` is atomic: read, modify, write `.twinferry.tmp`, `posix-rename`,
    preserve mode 0600.

**Host key of B on A:** never use `StrictHostKeyChecking=no`. Pass B's key that C already
verified:
- OpenSSH ≥ 8.5 on A: `-o KnownHostsCommand="/bin/printf '%s\n' '<known_hosts line>'"`
  plus `-o UserKnownHostsFile=/dev/null -o StrictHostKeyChecking=yes`.
- Older: write a one-line known_hosts file to `mktemp` on A (mode 0600), pass via
  `-o UserKnownHostsFile=<tmp>`, delete it in the same command (`trap 'rm -f' EXIT`).

**Remote command** (built only through `remote.Quote`, a POSIX single-quote escaper with
unit tests including `'`, newlines, `$`, backticks, leading `-`):
1. `rsync` on both ends →
   `rsync -a --partial-dir=.twinferry-partial --info=progress2 --no-inc-recursive -e "ssh <opts>" -- <src...> <userB>@<hostB>:<dst>/`
   Progress parsed from `--info=progress2` lines.
2. else `scp` → `scp -p -r -o ... <src> <userB>@<hostB>:<dst>` (on OpenSSH ≥ 9 add `-O` only
   if SFTP-mode scp fails). Progress: poll B's SFTP `Stat` of the current target every 500 ms.
3. else `sftp -b -` on A with a generated batch (`put -p`, `mkdir`) fed via stdin.
- Use `--` / `./` prefix so file names starting with `-` are safe.
- Cancel: `session.Signal(ssh.SIGTERM)`, wait 3 s, `Close()`. Partial file cleanup per policy.
- Exit code ≠ 0 → capture last 4 KiB of stderr into the job error; offer "Retry in Relay mode".

### 5.2 Relay mode (stream through C's RAM)
- `src.Open` on A, `dst.Create(path + ".twinferry.part")` on B, copy with pkg/sftp's concurrent
  `WriteTo`/`ReadFrom` (`sftp.UseConcurrentReads(true)`, `UseConcurrentWrites(true)`,
  `MaxConcurrentRequestsPerFile(64)`), 32 KiB packets → bounded memory ≈ 2–4 MiB per file.
- Global memory cap (setting, default 64 MiB) limits parallel relay streams.
- On success: `Chmod`, `Chtimes` (if preserve), then `posix-rename` `.twinferry.part` → final.
- Resume: if `.twinferry.part` exists and policy = resume, continue it. Concurrent SFTP writes can
  leave holes near the end of an interrupted file, so on an SFTP destination rewind 4 MiB first.
  Compare the 64 KiB before the offset with the source; on mismatch, or if the part is longer than
  the source, start over. A finished destination file is skipped. Only this policy keeps partial
  files after a failure or cancel.
- Optional on-the-fly SHA-256 of the source stream (`io.TeeReader`), compared with
  `sha256sum` on B via exec when available.

### 5.3 Same-host copy
1. pkg/sftp extension `copy-data@openssh.com` if the server advertises it (OpenSSH ≥ 9.0);
   implement via raw extended request if pkg/sftp lacks it.
2. else exec `cp -pR -- <src> <dst>` (POSIX only).
3. else Relay (A→C→A).

## 6. Transfer queue (`internal/transfer`)
- **Job** = one user action (e.g. F5 with 30 selected items). **Item** = one file / dir / symlink.
- Planner expands directories lazily (walk streams items into the queue; UI shows "scanning…").
- Workers: global parallelism (default 3), per-host limit (default 2). Direct mode runs one
  remote process per job (the tool handles recursion), not per file.
- States: `Queued → Running → (Paused) → Done | Failed | Cancelled | Skipped`.
- Retry: transient errors (network, EOF, timeout) → exponential backoff 1s/2s/4s, max 3,
  reconnecting the client if needed. Permission / no-space errors → no retry.
- Conflict policy (ask, or preset for the job): Overwrite, Skip, Overwrite if newer,
  Overwrite if size differs, Resume, Rename (`name (1).ext`), Apply to all.
- Symlinks: setting `copy as link` (default) / `follow`.
- Preserve: mtime (default on), permissions (default on), ownership (never).
- Events: `transfer.Event{JobID, ItemID, State, Bytes, Total, Speed, Err, Strategy}` on a
  channel; UI subscribes, throttled to ≤ 10 updates/s.
- Queue is in-memory in v1; persistence is v2.

## 7. UI (shared by GUI and shell version)

Look, layout, colours, glyphs and rendering: **`docs/STYLE.md`** (DOS Navigator-style
character grid). All screens are written once with tview in `internal/tui`; the shell version
shows them in the terminal, the GUI shows them in a Fyne window through
`internal/ui/cellscreen` (a `tcell.Screen` implementation, STYLE §9).

**Keys:** F1 help · F2 rename in place · F3 view · F4 edit (v2: external editor) · F5 copy ·
F6 move/rename · F7 mkdir · F8/Del delete · F9 menu · F10 quit · Alt+Enter properties/chmod ·
Tab switch pane · Enter open dir · Backspace parent · Space/Insert mark (Space on a dir also
computes its size) · `+`/`-` mark/unmark by mask · `*` invert · Ctrl+A all · Ctrl+R refresh ·
Ctrl+1/2/3 view mode · Ctrl+N connect · Ctrl+D disconnect · Alt+F1 / Alt+F2 choose left/right
location · Ctrl+U swap panes · Ctrl+Q queue window · Ctrl+L log · Ctrl+F5 zoom window ·
Esc+digit = F-key (terminals without F-keys). Key bar labels are generated from this table.

**Dialogs**
- *Site manager*: list + edit (name, host, port, user, auth method, key path, initial remote
  dir, address-as-seen-by-peers, allow ephemeral key, group/folder).
- *Copy/Move*: target path (editable), conflict policy, preserve options, strategy
  (Auto / Direct / Relay) with preflight result text, e.g.
  "Direct: rsync on web01 → db01 (agent forwarded, key ~/.ssh/db01)" or
  "Relay via this PC: web01 cannot reach db01 (connection timed out)".
- *Host key*, *password / passphrase prompt*, *keyboard-interactive*, *delete confirm*,
  *properties/chmod* (octal + checkboxes), *error details* (copy-to-clipboard).
- Columns sortable; sort and column widths persisted per pane.
- Long operations never block the UI loop; UI mutations from goroutines go through
  `tview.Application.QueueUpdateDraw`.

## 8. Configuration
GUI and shell version share the same config dir, sites, known_hosts and secrets.

**Installed mode** (default)
- Dir: `os.UserConfigDir()/TwinFerry/` (Windows `%APPDATA%\TwinFerry`, macOS
  `~/Library/Application Support/TwinFerry`, Linux `~/.config/TwinFerry`).
- Passwords / passphrases: OS keychain under service `TwinFerry`, key `site:<id>`;
  storing is opt-in per site ("Remember password").

**Portable mode** – enabled when a file named `portable` exists next to the executable
(macOS: next to the `.app` bundle), or with `--portable`:
- Everything lives in `<exe dir>/TwinFerry-data/`; nothing is written to the registry,
  `%APPDATA%`, the OS keychain or the user profile.
- Secrets go to `TwinFerry-data/secrets.enc`, encrypted with a master password
  (argon2id → XChaCha20-Poly1305). No master password set ⇒ secrets are never stored.
- If the exe dir is read-only, show an error and offer to run without saving settings.

**Files**: `sites.json` (no secrets), `settings.json` (UI + transfer defaults), `known_hosts`,
`logs/`. Optional: read `~/.ssh/config` Host entries as read-only sites (installed mode only).

## 8a. Shell version (`twinferry-sh`)
- **TUI** (no arguments): two panes, same key bindings as §7 (F-keys with Esc+digit
  alternative for terminals that eat F-keys), queue panel, site manager, host-key and
  password prompts, mouse optional. Works in Windows Terminal, conhost (cmd.exe/PowerShell),
  macOS Terminal/iTerm2, Linux terminals, and over SSH. Minimum size 80×24; 16-colour
  fallback; `NO_COLOR` respected.
- **CLI** (subcommands), for scripts:
  ```
  twinferry-sh ls   <loc>
  twinferry-sh cp   [-r] [--mode auto|direct|relay] [--on-conflict skip|overwrite|newer|resume] <src...> <dst>
  twinferry-sh mv   ... | rm [-r] <loc> | mkdir [-p] <loc>
  twinferry-sh sites list|add|remove      twinferry-sh hostkey list|remove
  ```
  `<loc>` = local path or `site:/path` or `sftp://user@host:port/path`.
  `--json` for machine-readable output/progress; `-q` quiet. Exit codes: 0 ok, 1 error,
  2 usage, 3 auth failed, 4 host key unknown/changed (never auto-accepted unless
  `--accept-new-hostkey`), 5 partial failure.
- Non-interactive (no TTY): no prompts; missing secret or unknown host key ⇒ fail with exit code.

## 9. Security requirements
1. Never forward the user's system ssh-agent. Forward only the per-job in-memory keyring.
2. Never disable host key checking, locally or in Direct-mode commands.
3. Never log passwords, passphrases, private keys, keyring contents, or full commands that
   contain them (commands never should).
4. All remote command strings are built with `remote.Quote`; no `fmt.Sprintf` of raw paths
   into shell strings.
5. Ephemeral keys: `restrict`, `expiry-time`, unique comment, guaranteed removal + startup sweep.
6. Secrets in memory: zero byte slices after use where practical.
7. Config files written with 0600 / user-only ACL.

## 10. Error handling & logging
- Wrap errors with context (`fmt.Errorf("list %s on %s: %w", ...)`); typed errors for
  `ErrHostKeyChanged`, `ErrAuthFailed`, `ErrPermission`, `ErrNoSpace`, `ErrNotReachable`.
- `slog` JSON log in config dir (rotating, 5 × 5 MiB); log view in UI (Ctrl+L).
- `--debug` enables SSH/SFTP packet-level traces (still with secrets redacted).

## 11. Testing
- **Unit**: quoting (fuzz test), planner strategy matrix, conflict policy, progress parsers
  (rsync progress2, scp), path joining, size/ETA calc.
- **In-process SFTP**: `x/crypto/ssh` server + `pkg/sftp` server in tests for VFS backend.
- **Integration** (`go test -tags integration ./test/integration/...`): `docker compose` with
  two `linuxserver/openssh-server` containers on a private network (`hostA`, `hostB`;
  A reaches B; C reaches both by mapped ports). Scenarios:
  - Direct push A→B (rsync), (scp-only image variant), pull fallback when A→B blocked.
  - Relay fallback when both directions blocked; Windows-like server simulated by probe stub.
  - Ephemeral key added and removed (also after cancel and after simulated crash + sweep).
  - Resume of interrupted relay copy; checksum equality.
  - **No-local-disk assertion**: point `TMP`/`TEMP`/`TMPDIR` to an empty dir and snapshot the
    config dir; after A→B jobs both are unchanged (except log file).
- GUI host: `cellscreen` golden-image tests (box drawing joins, colours, resize → grid size),
  input-mapping table test (Fyne key/mouse → tcell events).
- Themes: every role resolves; contrast test per STYLE §3; layout snapshot of the 80×25
  main screen compared to the STYLE §4 mockup.
- TUI: `tcell.SimulationScreen` tests for navigation, F-keys and Esc+digit alternatives.
- CLI: golden-file tests for output and `--json`; exit-code table test.
- Portable mode: test that with the `portable` marker no path outside the exe dir is written
  (redirect `HOME`/`APPDATA`/`XDG_CONFIG_HOME` to empty dirs and check them).

## 12. Milestones
| # | Deliverable |
|---|---|
| M0 | Repo skeleton, CI (`go vet`, `golangci-lint`, tests), config, logging |
| M1 | VFS local + SFTP, conn (auth chain, known_hosts, keepalive), first `twinferry-sh` subcommands `ls/cp` (CLI only) |
| M2 | Transfer queue + local/relay strategies, conflict policies, resume |
| M3 | `internal/look` + `internal/tui` per STYLE.md: dual panes, menus, key bar, navigation, marking, F5–F8, queue, site manager – running in the terminal (`twinferry-sh`) |
| M3b | GUI host: `cellscreen` (tcell.Screen on Fyne raster), fonts, procedural box drawing, input mapping, clipboard, drag & drop |
| M4 | Direct mode: preflight, agentbridge, rsync/scp/sftp runners, pull fallback |
| M5 | Ephemeral keys, same-host copy, checksum verify, integration test suite |
| M6 | Polish: properties/chmod, F3 viewer, settings dialog, portable mode + encrypted vault |
| M7 | Shell version `twinferry-sh`: all CLI subcommands (`--json`, exit codes), terminal-specific polish (ASCII fallback, 16-colour/mono, Esc+digit) |
| M8 | Packaging & release pipeline: all targets in §13, portable + installer, CI release on tag |

## 13. Distribution & packaging

### 13.1 Target matrix
| OS / arch | GOOS/GOARCH | GUI `TwinFerry` | Shell `twinferry-sh` |
|---|---|---|---|
| Windows x86 (32-bit) | windows/386 | ✔ | ✔ |
| Windows x64 | windows/amd64 | ✔ | ✔ |
| Windows ARM64 | windows/arm64 | ✔ | ✔ |
| macOS Intel | darwin/amd64 | ✔ | ✔ |
| macOS Apple Silicon (M1+) | darwin/arm64 | ✔ | ✔ |
| Linux x64 / ARM64 | linux/amd64, arm64 | ✔ | ✔ |

MS-DOS itself is not a Go target; the "DOS" variant is `twinferry-sh`, the console version that
runs in cmd.exe / PowerShell / any terminal. macOS minimum: the oldest version the current Go
release supports. Windows minimum: Windows 10.

### 13.2 Artifacts per release (`vX.Y.Z`)
| Target | Portable | Installer |
|---|---|---|
| Windows x86/x64/ARM64 | `TwinFerry-X.Y.Z-windows-<arch>-portable.zip`: `TwinFerry.exe`, `twinferry-sh.exe`, empty `portable` marker file, `README.txt`, `LICENSE` | `TwinFerry-X.Y.Z-windows-<arch>-setup.exe` (Inno Setup) |
| macOS Intel/Apple Silicon | `TwinFerry-X.Y.Z-macos-<arch>-portable.zip`: `TwinFerry.app`, `twinferry-sh`, `portable` marker | `TwinFerry-X.Y.Z-macos-<arch>.dmg` (drag-to-Applications) **and** `.pkg` (also installs `twinferry-sh` to `/usr/local/bin`) |
| Linux x64/ARM64 (shell only) | `twinferry-sh-X.Y.Z-linux-<arch>.tar.gz` | `.deb` + `.rpm` (nfpm) – optional |

Plus `SHA256SUMS.txt` for all artifacts. Optional: macOS universal binary (`lipo`) in addition.

### 13.3 Installer requirements
**Windows (Inno Setup, one script `packaging/windows/twinferry.iss`, arch passed as define)**
- Per-user install by default (`%LOCALAPPDATA%\Programs\TwinFerry`, no admin); optional all-users
  (`Program Files`, admin). ARM64 setup uses `ArchitecturesAllowed=arm64`, x64 uses `x64compatible`,
  x86 runs everywhere.
- Components: GUI (required), shell version (default on) + "Add twinferry-sh to PATH" (default on).
- Start menu shortcut, optional desktop shortcut, uninstaller in Apps & Features;
  uninstall keeps user config unless "Remove settings" is ticked.
- Upgrade in place (fixed `AppId`), version info from the build.
- Exe resources: icon, `FileVersion`, `ProductName` (GUI via `fyne package`, twinferry-sh via go-winres).

**macOS**
- `.app` bundle with icon, `Info.plist` (bundle id `io.github.varadig.TwinFerry`, version), `LSMinimumSystemVersion`.
- `.dmg` with background + Applications symlink; `.pkg` installs app to `/Applications` and
  `twinferry-sh` to `/usr/local/bin`.
- Code signing (Developer ID) + notarization (`notarytool`) + stapling when secrets
  `APPLE_*` are configured in CI; otherwise unsigned build and README explains the
  Gatekeeper "Open anyway" step.

**Signing (Windows)**: Authenticode signing step when `WINDOWS_CERT_*` secrets exist; unsigned otherwise.

### 13.4 Build pipeline
- `Makefile` / `Taskfile.yml` targets: `build`, `build-sh`, `package-portable`,
  `package-installer`, `release` – usable locally and in CI.
- Version injected: `-ldflags "-s -w -X main.version=$VERSION -X main.commit=$SHA"`;
  `--version` on both binaries.
- `twinferry-sh`: pure Go, `CGO_ENABLED=0`, cross-compiled for all targets from one Linux job.
- GUI (CGO, Fyne) – native runners in a GitHub Actions matrix:
  | Job | Runner | Toolchain |
  |---|---|---|
  | windows/amd64, windows/386 | `windows-latest` | MSYS2 mingw-w64 (`ucrt64` / `mingw32` gcc) |
  | windows/arm64 | `windows-11-arm` | MSYS2 `clangarm64` (llvm-mingw) |
  | darwin/arm64, darwin/amd64 | `macos-latest` (Apple Silicon) | clang; amd64 via `GOARCH=amd64 CC="clang -arch x86_64"` |
  Fallback for local cross builds: `fyne-cross` (Docker).
- Packaging jobs: Inno Setup (`iscc`) on Windows runners; `hdiutil`/`pkgbuild` on macOS.
- Release job on tag `v*`: collect artifacts, `SHA256SUMS.txt`, create GitHub Release (draft).
- Smoke test per artifact in CI: run `--version`; `twinferry-sh ls <local dir>`; GUI starts with
  `--selftest` (opens window, exits 0 after first frame) where a display is available.

## 14. Acceptance criteria (v1)
1. Left pane connected to A, right pane to B; selecting a 2 GB file and pressing F5 copies it to B.
   If A can reach B, network monitoring on C shows < 1 % of the file size transferred through C.
2. If A cannot reach B, the copy still succeeds via Relay, and no file is created on C's disk.
3. Copying a directory tree preserves structure, mtimes and permissions.
4. Cancelling a running job leaves no `.twinferry.part` file (unless policy = keep for resume)
   and no `twinferry-ephemeral` line in B's `authorized_keys`.
5. Unknown/changed host keys are always surfaced to the user; nothing connects silently.
6. UI stays responsive (no frame > 100 ms blocked) while 3 jobs run.
7. `twinferry-sh` TUI performs criteria 1–5 with keyboard only; `twinferry-sh cp hostA:/x hostB:/y`
   does the same from a script with correct exit codes.
8. Every artifact in §13.2 is produced by CI for every target in §13.1, installs/uninstalls
   cleanly, and portable builds leave no trace outside their folder (verified on a clean VM:
   no registry keys, nothing in `%APPDATA%`/`~/Library`, no keychain entries).
