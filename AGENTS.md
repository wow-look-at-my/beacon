# beacon

Keyed desktop alerts for Linux and macOS: `beacon daemon` runs checks and keeps state, `beacon tray` shows the icon and notifications, the CLI pushes and manages alerts. Several machines can share one daemon over TCP with a bearer token.

- Build and test: run `go-toolchain` in the repo root. It also runs `dats/*.dats` against the built binary. Never run bare `go`.
- `skills/architecture/SKILL.md` -- packages, invariants, the API, the multi-machine model.
- `skills/monitor-config/SKILL.md` -- the monitor file: checks, streams, rules, decode modes, quiet hours.
- The engine (`internal/alert`) has no I/O and takes the time as an argument. Keep it that way. Test time logic there.
- The daemon decides every pop. A tray shows a notification only on a `notify` event.
- No cgo. The binary is one APE (`GOOS=cosmo`) for Linux and macOS. Pick a platform with `runtime.GOOS` at run time, not with a `linux` or `darwin` build tag.
- An APE starts through a shell: `/bin/sh /path/beacon ...`. Never exec it directly from a unit, a plist or a script.
- D-Bus tests need `dbus-daemon` on the machine. The card tests need `Xvfb`.
- beacon draws its notifications itself (`internal/popup`): one exact window per card, no toolkit. Linux uses X11 windows, macOS uses AppKit panels, and both show the same pixels. The system's notifications are the fallback.
- CLI: one cobra command per file in `cmd/beacon`, each registers itself in `init()`.
