# TwinFerry

A dual-pane SFTP file manager in the spirit of DOS Navigator and Total Commander, written in Go.
Each pane is this computer or an SFTP server, and files can be copied straight from one server to
another: the data passes through memory and is never written to your disk.

- `TwinFerry` – window version
- `twinferry-sh` – the same interface in a terminal, plus `ls` and `cp` for scripts

This is early software. Keep backups of files that matter.

## Download

Get the archive for your system from [Releases](https://github.com/varadig/TwinFerry/releases) and
unpack it; `SHA256SUMS.txt` lists the checksums. The programs are not code-signed, so Windows may
show a SmartScreen warning.

The Windows archives are **portable**: settings are kept beside the program and passwords are not
saved. Delete the file named `portable` to use `%APPDATA%\TwinFerry` and the Windows credential store.

On Linux the window version needs OpenGL and X11 libraries; `twinferry-sh` needs nothing.

## Use

| Key | Action |
|---|---|
| Tab | switch panel |
| Enter / Backspace | open / parent directory |
| any letters | filter the panel (Esc clears) |
| Space, Insert | select |
| Alt+F1, Alt+F2 | choose the left / right location or `sftp://` address |
| F5 / F6 / F7 / F8 | copy / move / make directory / delete |
| F1 / F9 / F10 | help / menu / quit |

```
twinferry-sh ls sftp://user@host/var/log
twinferry-sh cp -r sftp://user@hostA/data sftp://user@hostB/backup
```

Not there yet: direct server-to-server transfer (data currently relays through your computer),
file viewer, installers, macOS builds. See [docs/PROGRESS.md](docs/PROGRESS.md).

## Build

Go 1.27 or later. The window version needs a C compiler (CGO); on Linux also
`libgl1-mesa-dev xorg-dev libxkbcommon-dev libwayland-dev`.

```
go build ./cmd/twinferry-sh
go build ./cmd/twinferry
go test ./...
```

`build.ps1` builds into `dist/` on Windows. `release.ps1 -Version x.y.z` tags a release, which
GitHub Actions builds and publishes.

## Licence

[MIT](LICENSE). Bundled fonts and libraries: [THIRD_PARTY.md](THIRD_PARTY.md).
