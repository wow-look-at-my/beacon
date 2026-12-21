# beacon

Keyed desktop alerts for Linux and macOS. One Go binary that runs checks, keeps alert state, and shows a tray icon and notifications. Point several machines at one daemon and they share that state: ack on the laptop and the notification closes on the desktop too.

## Why

Turn on Do Not Disturb and leave it on. On GNOME, DnD still lets **critical** notifications through, and those stay. This is on screen until you act on them. beacon sends critical urgency only for alerts at `page` severity. Everything else lands in the tray menu or the message list.

An alert has a key. A new key fires. A key that disappears resolves on its own. A key that stays active stays quiet. "CI is failing" is one alert, not one notification per poll.

## Quick start

```bash
beacon config example > ~/.config/beacon/monitor.xml   # edit it
beacon install                                         # daemon + tray now and at login
beacon emit --key backup --severity page "backup failed"
beacon list
beacon ack backup
```

On macOS the monitor file lives at `~/Library/Application Support/beacon/monitor.xml` (see `beacon config path`).

`brew upgrade beacon` upgrades the daemon too. The daemon sees the new binary, checks that it starts, and restarts on it in place. The daemon alerts, trays and TCP clients carry on with no gap. A build that does not start raises an alert, and the old daemon keeps running. Under Homebrew `install` records the link in the prefix, so the entries stay valid across upgrades. The daemon gets the PATH of the shell that ran `install`, so a check finds `beacon` and your other tools by name.

The tray follows the upgrade too. It restarts on the new binary in place, and its notifications close and show again.

## Ask a question

```bash
answer=$(beacon ask --key deploy --choice Yes --choice No "Deploy to production?")
```

Every tray shows the choices, on the notification and in the menu. A pick on any machine resolves the alert, and `ask` prints the pick. `beacon answer deploy Yes` picks from a shell. `beacon ask --help` lists the exit statuses.

## Show progress

```bash
beacon progress --key build --value 0/40 "Building the app"
beacon progress --key build --value 12/40
beacon progress --key build --done
```

The item shows as a card with a bar. It also sits in the tray menu, apart from the alerts, and the icon shows the percent. It stays until `--done`. With no `--value`, it shows work whose end is not known. Give `--ttl` on each call, and a script that dies does not leave the item behind.

```bash
beacon progress --key build --value ended "Build failed"
```

`--value ended` keeps the item to show a result. Its card goes dim, counts down and goes by itself. The tray no longer counts it as in progress.

Say how it ended and the card takes that color: `--value succeeded` is green, `--value failed` is red with a strong title. Plain `ended` is grey. The severity gives no color to work that is over.

## Show a message for a moment

```bash
beacon emit --show 5s --ttl 5s "Saved"
```

The card stays on the screen for the `--show` time, and a bar along its bottom edge runs down. `--ttl` resolves the alert after that time. It does not stay in the tray menu. The card ends on its own clock.

## Cards

beacon draws each alert itself, as a card in the top right corner. The cards are the same on Linux and macOS. It does not use the desktop's notifications.

- A card is one plain window of exactly its own size. It has no frame and no shadow margin, so a click beside it reaches the window under it.
- A card rests closed: one line with the title, the time left and the percent. Its back is half see-through and a click goes through it. On Linux, a compositor must run for the see-through back.
- Hold Ctrl and point at a card to open it. An open card is solid and shows its body, its buttons and the cross. A click on it opens the link of the alert.
- The back of a card fills from the left as work runs. It moves in place.
- A banner card goes away by itself, and so does the dim card of work that is over. A page, a question and work that runs stay until they end. The cross hides a card on this machine only.
- A card that goes away by itself shows a bar along its bottom edge that runs down. The pointer on the card stops the clock and the bar goes back to full. When the pointer leaves, the card stays one more second.
- On Linux, cards need an X display: Xorg, or XWayland in a Wayland session. `BEACON_SCALE` sets the size when the desktop's DPI is not right.
- On macOS, a card is a panel under the menu bar, on every Space. A click on it does not take the keyboard from the application you work in. `BEACON_SCALE` makes the cards larger or smaller.

`beacon tray --notifier system` uses the desktop's notifications in place of cards.

## Laptop + desktop

```bash
desktop$ beacon install --listen :7777
desktop$ beacon token                # copy this to the laptop
laptop$  beacon install --no-daemon --server http://desktop:7777 --token-file ~/.config/beacon/remote-token
```

Keep the port on a private network (WireGuard, Tailscale), or give the daemon `--tls-cert` and `--tls-key`. Every TCP request needs the token. The local channel is shared memory ([go-ipc](https://github.com/wow-look-at-my/go-ipc)), not a socket. It needs no token and only you can open it.

## Severities

| Severity | What you see |
| --- | --- |
| `log` | Nothing. History only. |
| `badge` | Tray icon and menu. No pop-up. |
| `banner` | A card that goes away by itself. As a system notification: normal urgency, hidden during DnD. |
| `page` | A card that stays until you act. As a system notification: critical urgency, shows during DnD. |

## Commands

Run `beacon --help` for the list and `beacon <command> --help` for each one.

## Platform notes

- **Linux:** the tray needs a StatusNotifierItem host. On GNOME, that is the AppIndicator extension (`gnome-extensions enable ubuntu-appindicators@ubuntu.com`). The tray tells you when no host runs. Notifications still work without one.
- **macOS:** the menu bar item is a native `NSStatusItem`, made in-process with no cgo and no helper. Apple Silicon only. The cards are native panels, made the same way. With `--notifier system`, beacon posts macOS notifications itself as `io.pazer.beacon`, and they show under "beacon" in System Settings > Notifications. If macOS does not confirm a notification, beacon says so in its log and uses `terminal-notifier` or `osascript`. A macOS notification has no choice buttons, so answer a question from its card or from the menu bar.

## Docs

- [Monitor file format](skills/monitor-config/SKILL.md)
- [Architecture](skills/architecture/SKILL.md)

## Dependencies

| Module | License |
| --- | --- |
| fyne.io/systray | Apache-2.0 |
| github.com/godbus/dbus/v5 | BSD-2-Clause |
| modernc.org/sqlite | BSD-3-Clause |
| github.com/spf13/cobra | Apache-2.0 |
| github.com/wow-look-at-my/api-dsl (pulls in Sprig) | MIT |
| github.com/stretchr/testify (tests) | MIT |

beacon itself is MIT.
