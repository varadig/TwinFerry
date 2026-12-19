# TwinFerry – Style guide

Visual language for both front ends. The starting point is the look and feel of
**DOS Navigator** (and the text-mode commander family around it): a full-screen character grid,
blue panels with double-line frames, a cyan menu bar, a function-key bar, grey dialogs with
green buttons and drop shadows. TwinFerry borrows that *visual language*, not the program: no
DN names, logos, icons, help texts or about screens. TwinFerry has its own icon and its own text.

Related: SPEC §7 (behaviour, keys, dialogs), SPEC §8a (shell version).

---

## 1. Principles
1. **One grid, two hosts.** The whole UI is a grid of character cells (glyph + fg + bg).
   The shell version draws it in the terminal; the GUI draws the *same* grid in a native
   window. Same layout, same colours, same keys. (Rendering: §9.)
2. **Keyboard first, mouse welcome.** Everything reachable by keys; mouse is a shortcut.
3. **Colour has meaning.** Colours encode role and state (§3), never decoration only.
4. **Dense, calm, predictable.** No animations, no transitions, no popups that steal focus
   except dialogs the user caused or that need a decision (host key, password).
5. **Remote is always visible.** You can tell at a glance which pane is remote, which host,
   and whether a transfer goes Direct or via this PC.

## 2. Palette (16-colour VGA)

| # | Name | Hex | # | Name | Hex |
|---|---|---|---|---|---|
| 0 | black | `#000000` | 8 | darkgray | `#555555` |
| 1 | blue | `#0000AA` | 9 | lightblue | `#5555FF` |
| 2 | green | `#00AA00` | 10 | lightgreen | `#55FF55` |
| 3 | cyan | `#00AAAA` | 11 | lightcyan | `#55FFFF` |
| 4 | red | `#AA0000` | 12 | lightred | `#FF5555` |
| 5 | magenta | `#AA00AA` | 13 | lightmagenta | `#FF55FF` |
| 6 | brown | `#AA5500` | 14 | yellow | `#FFFF55` |
| 7 | lightgray | `#AAAAAA` | 15 | white | `#FFFFFF` |

Themes may only reference these 16 names (classic themes) or hex values (modern themes).
In 16-colour terminals the names map 1:1 to ANSI colours; in truecolor terminals and the GUI
the exact hex values are used, so it looks identical everywhere.

## 3. Colour roles – theme `dn-classic` (default)

Format: `fg on bg`. Code refers to roles only, never to colours.

**Screen**
| Role | Colours | Use |
|---|---|---|
| `desktop` | lightgray on blue, fill `░` | area not covered by panels (panels hidden, very wide window) |
| `menubar` | black on cyan | top line |
| `menubar.hotkey` | white on cyan | highlighted letter of a menu title |
| `menubar.selected` | white on black | opened/focused menu title |
| `menubar.clock` | black on cyan | `HH:MM:SS`, right aligned |
| `menu` / `menu.frame` | black on cyan | drop-down body, single frame |
| `menu.hotkey` | yellow on cyan | |
| `menu.selected` | white on black | |
| `menu.disabled` | darkgray on cyan | |
| `menu.shortcut` | black on cyan | right-aligned shortcut text, e.g. `F5`, `Ctrl+R` |
| `queueline` | lightgray on black | line above the key bar (§4) |
| `queueline.error` | lightred on black | short error message in the queue line (§7) |
| `keybar.num` | white on black | `1`…`10` |
| `keybar.label` | black on cyan | `Help`, `Copy`, … |

**Panels**
| Role | Colours | Use |
|---|---|---|
| `panel` | lightcyan on blue | background, regular files |
| `panel.frame` | lightcyan on blue | double frame, column separators |
| `panel.title` | lightcyan on blue | path in the top frame (inactive pane) |
| `panel.title.active` | black on cyan | path in the top frame (active pane) |
| `panel.header` | yellow on blue | column titles |
| `panel.dir` | white on blue | directories, `..` |
| `panel.exec` | lightgreen on blue | executables: `+x` bit (remote), `.exe .com .bat .cmd .ps1 .sh` (local) |
| `panel.archive` | lightmagenta on blue | `.zip .7z .rar .tar .gz .tgz .bz2 .xz .zst` |
| `panel.hidden` | lightblue on blue | dotfiles / hidden attribute (deliberately dim) |
| `panel.link` | lightcyan on blue + `→` marker | symlink; broken link: lightred on blue |
| `panel.selected` | yellow on blue | marked files |
| `panel.cursor` | black on cyan | cursor bar in the active pane |
| `panel.cursor.selected` | yellow on cyan | cursor on a marked file |
| `panel.cursor.inactive` | — | inactive pane shows no bar; the cursor row is drawn as `panel` |
| `panel.status` | lightcyan on blue | mini-status line (file under cursor) |
| `panel.summary` | yellow on blue | selection summary embedded in the bottom frame |
| `panel.loading` | white on blue | `Reading directory…` centred in the panel |

File-type highlight groups (`exec`, `archive`, …) are defined in the theme as
`{"group": "archive", "patterns": ["*.zip", …]}` and are user-editable. First match wins;
`dir`, `selected` and `cursor` override groups.

**Connection badges** (left of the path in the panel title)
| Role | Colours | Text |
|---|---|---|
| `badge.local` | — | none; local panes show the bare path |
| `badge.sftp.ok` | black on green | ` SFTP ` |
| `badge.sftp.busy` | black on brown | ` SFTP ` while connecting / reconnecting (no blinking) |
| `badge.sftp.down` | white on red | ` OFF ` connection lost |

**Dialogs**
| Role | Colours | Use |
|---|---|---|
| `dialog` | black on lightgray | body, labels |
| `dialog.frame` / `dialog.title` | white on lightgray | double frame, centred title |
| `dialog.hotkey` | red on lightgray | `~C~opy` style hotkey letter |
| `dialog.input` | black on cyan | text input |
| `dialog.input.focused` | white on blue | focused text input, block cursor |
| `dialog.check` | black on lightgray | `[x]` / `(•)`; focused item: white on lightgray |
| `dialog.list` / `.selected` | black on cyan / white on blue | lists (site manager) |
| `button` | black on green | `[  Copy  ]` |
| `button.default` | white on green | button triggered by Enter |
| `button.focused` | yellow on green | |
| `button.shadow` | black on lightgray, `▄` `▀` | 1-cell half-block shadow under/right of a button |
| `shadow` | darkgray on black | dialog/menu drop shadow: 2 cells right, 1 row down; covered cells keep their glyph |
| `dialog.error` | white on red | error dialogs (frame white, buttons as `button`) |
| `dialog.warning.title` | yellow on red | host key *changed* title |
| `progress.fill` / `progress.empty` | blue on lightgray `█` / blue on lightgray `░` | progress bars in dialogs |
| `info` | black on cyan | short hint line inside dialogs |

**Viewer / log** (F3, Ctrl+L): `viewer` lightcyan on blue, `viewer.header` black on cyan,
`viewer.search` black on yellow. Log levels: `log.debug` darkgray, `log.info` lightcyan,
`log.warn` yellow, `log.error` lightred (all on blue).

**Contrast rule:** every role except `panel.hidden`, `menu.disabled` and `log.debug` must reach
WCAG contrast ≥ 4.5:1 (checked by a unit test over each shipped theme).
`dn-classic` keeps the DOS colours above, so these roles are exempt in that theme only:
`menubar.hotkey`, `menu.hotkey`, `panel.cursor.selected`, `panel.link.broken`, `badge.sftp.busy`,
`dialog.frame`, `dialog.title`, `dialog.hotkey`, `dialog.check.focused`, `button.default`,
`button.focused`, `log.error`. `shadow` is exempt everywhere.

## 4. Screen layout

Minimum 80×25 cells. Rows: menu bar (1) · panels (rows − 3) · queue line (1) · key bar (1).
Panels split the width equally; an odd column goes to the left panel.

```
 Left  Files  Commands  Connection  Options  Right                      14:32:07
╔═[SFTP] web01:/var/www ═══════════════╗╔══ C:\Projects\site ══════════════════╗
║    Name      │  Size  │  Date  │ Time║║    Name      │  Size  │  Date  │ Time║
║..            │UP--DIR │18.12.26│09:14║║..            │UP--DIR │18.12.26│10:02║
║assets        │SUB-DIR │17.12.26│22:03║║css           │SUB-DIR │02.12.26│11:40║
║index.php     │   4 812│18.12.26│08:55║║js            │SUB-DIR │02.12.26│11:40║
║backup.tar.gz │  812 MB│18.12.26│03:00║║favicon.ico   │  15 086│30.11.26│17:21║
║.htaccess     │     612│01.12.26│16:20║║index.html    │   9 377│18.12.26│09:58║
║              │        │        │     ║║              │        │        │     ║
╟──────────────┴────────┴────────┴─────╢╟──────────────┴────────┴────────┴─────╢
║index.php     4 812  18.12.26 08:55   ║║css         SUB-DIR  02.12.26 11:40   ║
╚═ 2 files, 812 MB selected ═══════════╝╚══════════════════════════════════════╝
 ▶ web01 → db01  Direct·rsync  █████████░░░░░░  57%  38.2 MB/s  0:12   +2 queued
1Help   2Rename 3View   4Edit   5Copy   6Move   7MkDir  8Delete 9Menu   10Quit  
```

Legend (colours from §3): left pane active → its title `black on cyan`, `[SFTP]` badge
`black on green`; `index.php` row = `panel.cursor`; `backup.tar.gz` = `panel.archive`
+ `panel.selected` (yellow); `.htaccess` = `panel.hidden`.

**Panel anatomy**
- Top frame: `[badge] host:path` (remote) or path (local), centred if it fits, otherwise
  left-aligned and shortened from the left keeping the last segments: `…/www/assets`.
- Column header row, file rows, `╟─┴─╢` separator, mini-status, bottom frame with the
  selection summary (`N files, SIZE selected`; nothing when nothing is marked).
- Column separators `│` run from the header to the separator.
- Empty rows below the last file keep the column separators.

**View modes** (per pane, `Ctrl+1/2/3`, persisted):
| Mode | Columns |
|---|---|
| Brief | names only, 3 columns per pane |
| Full (default) | Name · Size · Date · Time |
| Detailed | Name · Size · Date · Time · Perm (`rwxr-xr-x`) · Owner (remote only) |

**Text formatting**
- Size: digits grouped by a space (`4 812`); if it doesn't fit, `K`/`M`/`G`/`T` with up to
  3 significant digits (`812 MB`). Directories show `SUB-DIR`, parent `UP--DIR`; while a
  directory size is computed (Space on a dir) it shows `  …` then the size.
- Date/time: default `dd.mm.yy` + `HH:MM`; setting `iso` → `yyyy-mm-dd` (column widens).
- Long names: cut in the middle of the stem, keep the extension: `very_long_fi…me.tar.gz`.
  Overflow marker is `…` (ASCII fallback `}`).
- Sorting: `..` first, then dirs, then files; sort indicator `▲`/`▼` after the column title.

**Queue line**: shows the most important running job: direction `src → dst`, strategy
(`Direct·rsync`, `Direct·scp`, `Relay·this PC`, `Same host`), bar, %, speed, ETA, and
`+N queued`. Idle: `No transfers`. `Ctrl+Q` expands it into the queue window (a dialog-style
window, §5).

**Key bar**: 10 slots, each `num(1–2 cells) + label(6 cells)`, widened evenly on wider screens.
While a modifier is held it shows that layer (`Alt`: `1Left 2Right … 7Find`, `Ctrl`, `Shift`).
Labels come from SPEC §7 bindings, never hard-coded in the widget.

## 5. Windows and dialogs
- Dialogs: centred, double frame, title centred in the top frame (` Copy `), 1-cell inner
  padding, drop shadow. Buttons in the bottom row, centred, 2 cells apart; default button first.
- Modal stack: newest on top, background stays visible (with shadow), not dimmed.
- Queue window, site manager, viewer and log are larger windows with the same chrome,
  and can be zoomed to full screen with `Ctrl+F5` (toggle) or a double click on the title.
- Drop-down menus: single frame, `menu` colours, shadow, separators `├──┤`.

Copy dialog example:
```
        ╔═══════════════════════ Copy ═══════════════════════╗
        ║                                                    ║
        ║  Copy 2 files (812 MB) to:                         ║
        ║  sftp://admin@db01:/srv/backup/                    ║
        ║                                                    ║
        ║  Mode     (•) Auto   ( ) Direct   ( ) Relay        ║
        ║  Direct: rsync on web01 → db01, key ~/.ssh/db01    ║
        ║  [x] Keep date/time     [x] Keep permissions       ║
        ║  If exists: [ Ask                            ▼]    ║
        ║                                                    ║
        ║         [  Copy  ]▄  [ Queue ]▄  [ Cancel ]▄       ║
        ║          ▀▀▀▀▀▀▀▀▀    ▀▀▀▀▀▀▀▀    ▀▀▀▀▀▀▀▀▀        ║
        ╚════════════════════════════════════════════════════╝▒▒
          ▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒
```
(`▒` marks the shadow area in this sketch; on screen it is the `shadow` role.)
The strategy hint line is `info`-coloured; if Relay was chosen automatically it reads
`Relay via this PC: web01 cannot reach db01 (timeout)` in `dialog.hotkey` red.

**Host key dialogs**: unknown key → normal dialog, SHA256 fingerprint on its own line,
buttons `[ Accept once ] [ Accept & save ] [ Cancel ]`, default = Cancel.
Changed key → `dialog.error` with `dialog.warning.title`, old and new fingerprint,
only `[ Cancel ]` and `[ Details ]`; replacing the key needs typing `yes`.

## 6. Glyphs

| Purpose | Unicode | ASCII fallback |
|---|---|---|
| Frames (double) | `╔ ╗ ╚ ╝ ═ ║` | `+ + + + = \|` |
| Frames (single), separators | `┌ ┐ └ ┘ ─ │ ├ ┤ ┴ ╟ ╢` | `+ + + + - \| + + + + +` |
| Progress | `█ ░` | `# .` |
| Shadow/buttons | `▄ ▀` | (none, shadow by colour only) |
| Fill | `░` | space |
| Markers | `▲ ▼ → … • ▶ ×` | `^ v > } * > x` |

ASCII fallback is a setting (`glyphs: unicode|ascii`), auto-selected when the terminal
reports a non-UTF-8 locale or code page.

## 7. Interaction feedback
- Focus: only the active pane shows the cursor bar; Tab moves it.
- Text inputs: block cursor, blinks every 530 ms (only animation in the app, can be disabled).
- Clock updates once per second; nothing else repaints without a reason.
- Busy state: a pane being read shows `panel.loading`; long actions show progress in the
  queue line, never a spinning or blinking element.
- Errors: dialog for errors the user must act on; otherwise a one-line message in the queue
  line (`lightred on black`) for 5 s and in the log.
- Mouse: left click = move cursor / press; double click = Enter; right click = toggle mark;
  wheel scrolls; click on key bar = press that key; drag from pane to pane = F5 (with Shift = F6);
  click on menu bar opens menus; click outside a dialog does nothing.

## 8. Themes
Shipped themes (JSON in `internal/look/themes/`, user themes in `<config>/themes/`):

| Theme | Purpose |
|---|---|
| `dn-classic` | default, §3 |
| `dn-mono` | black/lightgray/white only; used automatically with `NO_COLOR` or monochrome terminals |
| `midnight` | modern dark, hex colours, same roles and layout |
| `high-contrast` | black background, white/yellow text, for accessibility |

```json
{
  "name": "dn-classic",
  "palette": "vga16",
  "roles": {
    "panel":         { "fg": "lightcyan", "bg": "blue" },
    "panel.cursor":  { "fg": "black",     "bg": "cyan" },
    "button":        { "fg": "black",     "bg": "green" }
  },
  "groups": [
    { "group": "archive", "role": "panel.archive", "patterns": ["*.zip", "*.7z", "*.tar.gz"] },
    { "group": "exec",    "role": "panel.exec",    "patterns": ["*.exe", "*.sh"], "execBit": true }
  ]
}
```
Missing roles inherit from the parent role (`panel.cursor.selected` → `panel.cursor` → `panel`).
Unknown role names in a theme are an error at load time (logged, theme rejected, default used).

## 9. Rendering (implementation guidance)

**Shared**: `internal/look` holds palette, roles, theme loading, glyph sets and layout metrics.
All screens are built with tview/tcell in `internal/tui`; they draw into a `tcell.Screen`.

**Shell version**: standard tcell terminal screen. Truecolor when the terminal supports it,
otherwise 16 ANSI colours (exact VGA mapping), otherwise `dn-mono`.

**GUI**: Fyne is only the window host. `internal/ui/cellscreen` implements `tcell.Screen`
on top of a Fyne `canvas.Raster`:
- Grid size = window size ÷ cell size; resizing the window emits `tcell.EventResize`.
- Glyphs rendered with `golang.org/x/image/font/opentype` into an RGBA image, glyph atlas
  cached per (rune, fg, bg); only dirty cells are redrawn.
- **Box-drawing and block characters (`U+2500–U+259F`) are drawn procedurally**, not from the
  font, so lines join seamlessly at any cell size.
- Fonts: default bundled **Px437 IBM VGA 9x16** (Ultimate Oldschool PC Font Pack by VileR,
  CC BY-SA 4.0 – credit in About and `THIRD_PARTY.md`); fallback bundled Go Mono
  (`golang.org/x/image/font/gofont/gomono`, BSD); user may pick any installed monospace font.
- Font size: `Ctrl+=` / `Ctrl+-` / `Ctrl+0`; pixel fonts snap to integer scale (1×, 2×, 3×)
  unless "smooth scaling" is on. HiDPI: scale by Fyne's canvas scale.
- Fyne keyboard/mouse events are translated to `tcell.EventKey` / `tcell.EventMouse`
  (F-keys, Alt/Ctrl/Shift layers, wheel, double click detection in tcell terms).
- Native extras only where a terminal can't: OS clipboard, files dropped from the OS onto a
  pane (= upload to that pane), window title `TwinFerry – <active path>`, app icon.

## 10. Icon
Own design in the same spirit: a blue square with a double light-cyan frame, two vertical
panes, a small yellow arrow from left pane to right pane. Sizes 16–1024 px; `.ico` (Windows)
and `.icns` (macOS) generated from one SVG in `packaging/icon/`.
