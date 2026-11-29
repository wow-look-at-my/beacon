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
| `internal/server` | HTTP API and the SSE event stream. The same handler serves the unix socket (no token) and TCP (bearer token). |
| `internal/daemon` | Wires the parts, owns the listeners, the reload and the tick. |
| `internal/client` | The API client: unix socket or HTTP(S). |
| `internal/notify` | Desktop notifications: D-Bus `org.freedesktop.Notifications` on Linux, terminal-notifier or osascript on macOS. |
| `internal/tray` | Follows one daemon, keeps the icon and menu current, pops and retracts notifications. The `UI` interface hides `fyne.io/systray`. |
| `internal/install` | systemd user unit and XDG autostart on Linux, LaunchAgents on macOS. Templates in `templates/`. |
| `cmd/beacon` | The CLI. One cobra command per file. |

## Invariants

- **The daemon decides when to pop.** A tray shows a notification only on an `notify` event. `for`, `repeat`, silences, quiet hours and the pause all live in the engine.
- **State is central.** Every tray and CLI talks to one daemon. An ack anywhere is an `update` event everywhere, and each tray retracts its notification.
- **A pop that a mute holds back stays due.** `NotifiedAt` stays zero until a pop goes out, and `Tick` sends it when the mute ends.
- **A tray reconnect re-pops unseen pages.** The snapshot replaces the tray state. A firing, unsilenced page that this process has not shown pops again.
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
| `POST /v1/pause` | `{for}` (empty or `0` resumes) | `{alerts, paused_until}` |
| `POST /v1/reload` | | `{status}` |

404 is no such alert, 409 is an ambiguous query, 401 is a missing or incorrect token.

## Platforms

`fyne.io/systray` is pure Go on Linux and needs cgo on macOS. `internal/tray/systray.go` builds for `linux || (darwin && cgo)`. Other builds get `systray_none.go`, and `beacon tray` says it needs a cgo build. The rest of beacon builds with `CGO_ENABLED=0` everywhere.

## Tests

The D-Bus tests in `internal/notify` and `internal/tray` start a private `dbus-daemon`. `dats/cli.dats` drives the shipped binary, including a daemon with a TCP listener.
