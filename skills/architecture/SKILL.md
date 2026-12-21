---
name: architecture
description: How beacon fits together - the alert engine, daemon, API, event stream, tray, notifiers and the multi-machine model. Read before changing more than one internal package.
---

# Architecture

```
checks/streams ──> runner ──> alert.Engine ──sink──> store (SQLite)
                                  ▲          └─────> server.Hub ──SSE──> tray(s), beacon watch
beacon emit ──HTTP──> server ─────┘
tray menu / CLI ──HTTP (ack, silence, pause, ...)──> server
```

## Packages

| Package | Job |
| --- | --- |
| `internal/alert` | Alert model and the engine. No I/O. The caller passes the time. Every change goes to one sink, under the engine lock, in order. |
| `internal/config` | Parses the monitor file and evaluates rules. See `skills/monitor-config/SKILL.md`. |
| `internal/runner` | Runs checks on a ticker and streams in a restart loop. Feeds `ObserveCheck` and `Emit`. Raises the health alert. |
| `internal/store` | SQLite (`modernc.org/sqlite`, no cgo): current alerts, the history of events, the pause. |
| `internal/server` | HTTP API and the SSE event stream. The same handler serves the local go-ipc stream (no token) and TCP (bearer token). |
| `internal/daemon` | Wires the parts, owns the listeners, the reload and the tick. |
| `internal/client` | The API client: `ipc:<name>` (a go-ipc stream, `ipc.DialStream`) or HTTP(S). |
| `internal/notify` | Desktop notifications. `New(kind)` picks beacon's own cards or the system's backend. |
| `internal/popup` | The cards beacon draws itself: layout and painting in pure Go (`card.go`), one window per card behind the `backend` interface: X11 (`xserver.go`) or AppKit (`appkit.go`). It knows nothing of alerts. |
| `internal/tray` | Follows one daemon, keeps the icon and menu current, pops and retracts notifications. The `UI` interface hides `fyne.io/systray`. |
| `internal/install` | systemd user unit and XDG autostart on Linux, LaunchAgents on macOS. Templates in `templates/`. |
| `cmd/beacon` | The CLI. One cobra command per file. |

## Invariants

- **The daemon decides when to pop.** A tray shows a notification only on an `notify` event. `for`, `repeat`, silences, quiet hours and the pause all live in the engine.
- **State is central.** Every tray and CLI talks to one daemon. An ack anywhere is an `update` event everywhere, and each tray retracts its notification.
- **An answer resolves the alert.** A pushed alert can carry choices. A pick sets `Answer` and resolves, so the `resolve` event carries the answer and each tray retracts. `beacon ask` waits for that event.
- **Work that runs is an alert with `Progress`.** A push with no title moves the progress of a live alert and keeps the rest. That update has the note `progress`. The store writes no history row for it. A tray lists such an alert apart from the others and does not count it as firing.
- **Work that is over is `Progress.Ended`.** The alert stays live, to show a result. Its card is dim and goes after `BannerTime`. `Progress.Result` (`succeeded`, `failed` or empty) picks the color of the card in `notify/own.go`. The severity does not. A tray lists it under the work that runs, and it changes no icon and no count. It does not repeat. Work that runs again clears `NotifiedAt`, so it pops again.
- **A pop that a mute holds back stays due.** `NotifiedAt` stays zero until a pop goes out, and `Tick` sends it when the mute ends.
- **A tray reconnect re-pops unseen pages.** The snapshot replaces the tray state. A firing, unsilenced page that this process has not shown pops again. So does an alert whose `NotifiedAt` is later than any pop the tray read, as a banner sent while the daemon restarts.
- **No silent degradation.** A lost daemon shows a ring icon with `!`. A missing StatusNotifierItem host is logged and shown as a notification. A failed tray action pops a notification.
- **Retries are fixed-interval and endless.** The tray reconnects every 2s. A stream restarts every 5s.

## Alert IDs

`<source>/<rule>/<key>`. A push from `beacon emit` uses source `emit` and rule `event` unless told otherwise. CLI commands accept an exact ID, a unique prefix, or a unique substring (`alert.Engine.Find`).

## API

| Method and path | Body | Answer |
| --- | --- | --- |
| `GET /v1/alerts` | | `{alerts, paused_until}` |
| `GET /v1/events` | | SSE |
| `GET /v1/checks` | | runner status per source |
| `GET /v1/history?id=&limit=` | | events, newest first; `id` matches by substring |
| `POST /v1/emit` | `alert.EmitSpec` | the alert |
| `POST /v1/silence` | `{id, for}` | the alert |
| `POST /v1/answer` | `{id, choice}` | the alert, resolved |
| `POST /v1/pause` | `{for}` (empty or `0` resumes) | `{alerts, paused_until}` |
| `POST /v1/reload` | | `{status}` |

404 is no such alert, 409 is an ambiguous query, 401 is a missing or incorrect token. 400 covers a choice the alert does not offer.

## Platforms

beacon ships as one Actually Portable Executable, built with `GOOS=cosmo` and no cgo. The same file runs on Linux and macOS. Under cosmo the `linux` build tag is always on and the `darwin` tag never is, and `runtime.GOOS` names the host. So every platform choice is a `runtime.GOOS` switch at run time.

| Host | Tray | Notifications |
| --- | --- | --- |
| Linux | `fyne.io/systray`: a StatusNotifierItem over D-Bus, pure Go (`systray.go`) | beacon's own cards on the X display (`notify/own.go`, `internal/popup`). With `--notifier system`, or with no X display: `org.freedesktop.Notifications` over D-Bus (`notify/dbus.go`) |
| macOS | A native `NSStatusItem` with an `NSMenu`, made in-process through `internal/objc` (`menubar.go`). Apple Silicon only. | beacon's own cards in AppKit panels (`popup/appkit.go`). With `--notifier system`, or where the bridge cannot run: `NSUserNotificationCenter`, in-process (`notify/usernote.go`), then terminal-notifier, else `osascript` (`notify/mac.go`) |

## Cards (`internal/popup`)

- **A card is one override-redirect X11 window of exactly its own size.** No window manager adds a frame, a shadow margin or focus. A click one pixel beside a card reaches the window under it. Keep it so: no shaped or transparent margin, no toolkit.
- **`card.go` is pure.** `Layout` places a `Content` (title, note, body, bar, buttons), closed or open, and lists every hit rectangle. `Draw` paints it into an `image.RGBA`. Add a part there, and test it with no X server.
- **A card is closed until Ctrl is down with the pointer on it.** A closed card is the title row alone, with a faint back (ARGB visual, premultiplied pixels) and an empty Shape input region, so a click goes through it. No event reaches a closed card, so `Display.poll` reads the pointer on a ticker and opens or closes one card. The open card grows over the cards under it. They do not move.
- **Progress is the back of the card.** The done part takes a mix of the accent color. Work with no known end shows blocks along the bottom edge.
- **Without a compositor the cards are solid.** `xserver` looks for the `_NET_WM_CM_Sn` owner again and again, and the cards go faint when one starts.
- `notify/own.go` moves a body part that ends in ` left` to the note of work that runs, and gives no button for the link. A click on the card opens it.
- The design is in `design/card/`: a Claude design canvas, one `.dc.html` per board.
- **`xserver.go` talks to the X server through `github.com/jezek/xgb`, pure Go.** It stacks the cards down from the top right corner of the primary monitor, inside `_NET_WORKAREA`. A card with no room stays unmapped until one above it goes.
- **A card redraws in place.** The tray sends each change of an alert that is on screen to a notifier that is a `notify.Updater`. That is how a progress bar moves.
- **A card with a time shows a countdown strip** along its bottom edge, in the solid accent color. `Display.poll` runs the clock and repaints only when the strip moves by a pixel. The ticker runs at `frameEvery` while a countdown runs on the screen, else at `pollEvery`. A card with no room loses no time.
- **The pointer on a card holds it.** Ctrl does not matter. The clock stops and the strip goes back to full. When the pointer leaves, the card gets a fresh countdown of `HoverLinger`.
- **`Alert.Show` sets the time of a card**, from `beacon emit --show`. Zero is the default: `BannerTime` for a banner, no end for a page, a question and work that runs. The D-Bus backend sends it as the expire timeout.
- **An expired alert with a show time keeps its card.** On a notifier that is a `notify.SelfTimer`, the tray forgets it and does not retract it. The card ends on its own clock. Every other resolve retracts.
- **Scale** comes from `BEACON_SCALE`, else from `Xft.dpi`. The fonts are the Go fonts, compiled in.
- The X11 tests start a private `Xvfb` and click through XTEST.

### Cards on macOS (`popup/appkit.go`)

- **The Display counts pixels from the top left. AppKit counts points from the bottom left.** `appkit.points` and `appkit.pointer` convert. The fonts get the pixels in one point as their scale. A card is the same size in points as on Linux and sharp on a Retina screen.
- **A card is one borderless `NSPanel` with the non-activating style.** A click on it does not make beacon the active application. It has no shadow, sits at the status window level and joins every Space. `setIgnoresMouseEvents:` is the empty input region of X11.
- **Every window call goes to the main thread** through `objc.MainSend`: `dispatch_sync_f` on the main queue, with `mainCallStub` as the work function. A caller that is the main thread calls directly. That is the case before the AppKit loop runs.
- **Paint** copies the `image.RGBA` into a CoreGraphics bitmap in sRGB, makes a `CGImage`. It hands it to the view as an `NSImage` of the card's size in points.
- **The mouse.** The view is `BeaconCardView`, an `NSImageView` subclass. `cardMouseStub` is each of its mouse methods and writes the event to a pipe, as `actionStub` does. Only the left button clicks, as on X11. Ctrl with a left click reaches the view as `mouseDown:`, because the view has no menu. A right click, or a click with multiple fingers, comes as `rightMouseDown:`, which the view does not take.
- **A panel that shows sends itself an expose input.** AppKit has no Expose event, and the Display paints a window only while it shows.
- **The screen is read again every `screenEvery`.** The stack moves when the first screen or the Dock changes. The pixels in one point stay as they were at the start.
- The tests run on `objc.FakeHost` off a Mac. On a Mac they run in a child process against real panels and send real `NSEvent` objects to the view.

## The Objective-C bridge (`internal/objc`)

The bridge calls AppKit from pure Go. It works only inside the arm64 payload on a macOS host.

- **Symbols.** On macOS the APE loader gives the runtime a table of host functions, `runtime.__syslib`. That holds `dlopen` and `dlsym`. `host_arm64.go` reads it through `go:linkname`. Its struct must match the fork's `os_cosmo_arm64.go`.
- **Calls.** `callOnStack` in `call_arm64.s` switches to a private mapped C stack and calls the function with integer and float registers set. `invoke` wraps it in `runtime.entersyscall` and `runtime.exitsyscall`, as `syscall.Syscall` does, so a call that never returns (the AppKit loop) blocks nothing.
- **Callbacks.** Go code cannot run when AppKit calls back as plain C. `actionStub` is an assembly method that reads the sender's tag and writes it to a pipe. A goroutine reads the pipe and runs the handler.
- **R27.** The Go arm64 assembler loads a Go variable through R27, and C keeps R27 across a call. Every stub that C calls saves R27 before its first load and restores it. A stub that does not corrupts its caller: libdispatch aborts in `free`.
- **Threads.** The status item changes only on the main thread. `tray` locks the main goroutine there in `init`, runs `[NSApp run]` on it, and sends each change with `performSelectorOnMainThread:`.
- **Limits.** A call passes its arguments in registers only: the limits are in `call`. There are no struct returns.

## Native macOS notifications (`notify/usernote.go`)

macOS gives a notification identity only to an app bundle, and beacon is a bare executable. So beacon makes the identity itself:

- `WriteIdentityBundle` writes `beacon.app` under the config directory, with `io.pazer.beacon` in its `Info.plist`. `lsregister` records it with LaunchServices.
- `objc.SetBundleIdentifier` replaces `-[NSBundle bundleIdentifier]` with `bundleIDStub`. The main bundle then answers `io.pazer.beacon`. Every other bundle keeps its own.
- The delegate is made of assembly stubs. A delivery or a click writes a record to a pipe, and `userNotifier.listen` reads it.
- `Show` waits `DeliveryTimeout` for the delivery record. With none, it logs an error once and sends this alert and each later one through the fallback.
- A test child that dies inside AppKit prints the macOS crash report and the system log of the process. Read those first: the Go traceback cannot walk a C stack.

The kernel cannot exec an APE directly, so `install` writes `/bin/sh <path> ...` into the systemd unit, the autostart entry and the LaunchAgents.

## Install

- **The path.** `install.StableExe` picks the path that goes into each entry. For a binary in a Homebrew Cellar that is the link that leads to it: the invoked path, `<prefix>/bin`, or `<prefix>/opt/<formula>`. A Cellar path names one version and goes away on an upgrade.
- **The PATH.** The unit and the LaunchAgents set PATH: the directory of that path, then the PATH of the installing shell, then the system defaults. A check command inherits it from the daemon.
- **The upgrade in place** (`internal/selfupdate`). The daemon and the tray watch `install.StableExe` of their own binary. A new file there gets a probe: `/bin/sh <path> <the same args> --preflight`. Keep `--preflight` on both commands in every later version. An old process runs it on the new binary.
- **The daemon's restart** (`internal/daemon/upgrade.go`). It stops its sources and dups the TCP listener into `BEACON_LISTEN_FD`. It closes the listeners, then the hub with a `restart` event. It shuts the servers down, closes the store and execs `/bin/sh <path> <args>`. The PID stays, so systemd and launchd see nothing. A failed probe raises `beacon/upgrade/binary`.
- **The tray's restart** (`internal/tray/upgrade.go`). It retracts its notifications and passes their IDs in `BEACON_TRAY_HANDOFF`. The new tray shows them again at its first snapshot. The exec closes the X11 and D-Bus connections. The lock comes free.
- **Clients follow a restart.** `client.Events` reads a `restart` event, opens the stream again on the new process for up to `RestartWait`, and hands its snapshot on. A tray, `ask` and `watch` see no drop.
- **The restart.** On Linux, `install` restarts the unit and spawns `beacon tray --replace`. `tray.Take` finds the tray that holds the lock in `/proc/locks`, sends it SIGTERM and waits for the lock. On macOS, `launchctl` restarts both agents.

CI runs the same suite on `ubuntu-latest` and `macos-latest`. A test for one host skips on the other.

## Tests

The D-Bus tests in `internal/notify` and `internal/tray` start a private `dbus-daemon`. `dats/cli.dats` drives the shipped binary, including a daemon with a TCP listener.
