# beacon (tray-tool)

Keyed desktop alerts for Linux and macOS: `beacon daemon` runs checks and keeps state, `beacon tray` shows the icon and notifications, the CLI pushes and manages alerts. Several machines can share one daemon over TCP with a bearer token.

- Build and test: run `go-toolchain` in the repo root. It also runs `dats/*.dats` against the built binary. Never run bare `go`.
- `skills/architecture/SKILL.md` -- packages, invariants, the API, the multi-machine model.
- `skills/monitor-config/SKILL.md` -- the monitor file: checks, streams, rules, decode modes, quiet hours.
- The engine (`internal/alert`) has no I/O and takes the time as an argument. Keep it that way. Test time logic there.
- The daemon decides every pop. A tray shows a notification only on a `notify` event.
- The macOS tray needs cgo (`fyne.io/systray`). Everything else is pure Go. Build tags live in `internal/tray/systray*.go`.
- D-Bus tests need `dbus-daemon` on the machine.
- CLI: one cobra command per file in `cmd/beacon`, each registers itself in `init()`.
