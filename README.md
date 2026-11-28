# flighttrack

A terminal flight tracker. Give it the flight number from your ticket and it
finds the aircraft, shows where it is, estimates an arrival time in GMT, and
counts down to it — or, in watch mode, sits quietly in the background and tells
you when a flight takes off or lands.

Data comes from the [OpenSky Network](https://opensky-network.org), which is
free and open. No account is required to start.

```
╭──────────────────────────────────────────────────────╮╭─────────────────────╮
│ QF2   callsign QFA2                                  ││ MENU                │
│                                                      ││                     │
│ Status        AIRBORNE                               ││ > Refresh now       │
│ Altitude      38950 ft                               ││   Notifications  on │
│ Ground speed  586 kts                                ││   Auto-refresh   on │
│                                                      ││   Change origin SYD │
│ Destination   LHR - London Heathrow (London, GB)     ││   Change destination│
│ Distance      2140 nm, bearing 298 NW                ││   Change flight     │
│                                                      ││   Quit              │
│ ETA (GMT)     09:14:22  Sun 6 Sep                    ││                     │
│ Countdown     3h 41m 07s                             ││ INFO                │
│                                                      ││ data age   1m32s    │
│ Progress      SYD ==============........ LHR   64%   ││ api calls  8 / 400  │
│               6820 nm flown of 10620 nm              ││ clock      05:33 GMT│
╰──────────────────────────────────────────────────────╯╰─────────────────────╯
 r refresh   n notify   a auto   o origin   d destination   f flight   q quit
```

## Requirements

- Windows 10 or 11 for desktop notifications; everything else is cross-platform.
- [Go](https://go.dev/dl/) 1.26 or newer, to build it.
- For the iOS app: a Mac with Xcode. See [iOS app](#ios-app).

## Install

### With the script

From the project folder, in any terminal:

```powershell
.\install.ps1
```

The script builds the binary, copies it to
`%LOCALAPPDATA%\Programs\flighttrack`, and adds that folder to your **user**
PATH. No administrator rights are needed and the machine-wide PATH is left
alone. Open a new terminal afterwards for the PATH change to take effect.

If PowerShell refuses to run the script, the cause is your execution policy.
This allows local scripts for your account only:

```powershell
Set-ExecutionPolicy -Scope CurrentUser RemoteSigned
```

Other flags: `-NoPath` installs without touching PATH; `-Update` and
`-Uninstall` are covered below.

### By hand

```powershell
go build -o flighttrack.exe ./cmd/flighttrack
```

Run `.\flighttrack.exe` from this folder, or copy the `.exe` anywhere on your
PATH. It is a single self-contained binary — the airport database is compiled
in, so there are no data files to keep next to it.

### Update

```powershell
.\install.ps1 -Update
```

This pulls the latest source, rebuilds, and replaces the installed binary. It
refuses if you have uncommitted changes in the source folder.

Separately, the dashboard checks GitHub for a newer release at most once a day,
caches the answer, and fails silently with no network. When an update exists it
shows a single line in the INFO panel; it never downloads anything or
interrupts you. `flighttrack version` runs the same check on demand. Builds
made without the install script report as `dev` and never check.

### Uninstall

```powershell
.\install.ps1 -Uninstall
```

Add `-Purge` to also delete your saved search history.

## Use it

```powershell
flighttrack                                   # opens the main menu
flighttrack -flight QF2 -from SYD -to LHR     # straight to the dashboard, no menu
flighttrack watch -flights QF2,CX251          # background, no interface
flighttrack history                           # show saved searches
flighttrack version                           # build, and whether it is current
flighttrack help                              # full option list
```

### Main menu

A bare `flighttrack` opens on the main menu, which everything else hangs off:

| Item | Does |
| --- | --- |
| Search | Start a new search: flight number, then origin (optional), then destination |
| Recently tracked flights | Your five most recent searches, ready to reopen |
| Setup Discord webhook | Paste a channel webhook URL; validated and remembered — see below |
| Settings | Pick a colour theme |
| Handbook | A scrollable in-app quick reference |

`Esc` steps back one level toward this menu from wherever you are; `q` quits
outright from a menu screen (not from a text box, where `q` is just a letter —
use `Esc` or `Ctrl+C` there).

Naming a flight on the command line (`-flight`) skips the menu entirely and
goes straight to the dashboard, same as before.

### Dashboard

Recently tracked flights are colour-coded by how fresh the saved position is:
green under 10 minutes, amber under an hour, red beyond that. Picking one opens
straight away on cached data if that is still usable, otherwise it fetches.

The same starting point can be given on the command line:

| Flag | Default | Does |
| --- | --- | --- |
| `-flight` | — | Flight number to open on, e.g. `BA117` |
| `-from` | — | Origin airport code; enables the route progress bar |
| `-to` | — | Destination airport code |
| `-refresh` | `5m` | How often to auto-refresh (minimum `1m`) |
| `-no-auto-refresh` | off | Start with auto-refresh disabled |
| `-webhook` | — | HTTPS URL to POST takeoff and landing events to |
| `-discord` | — | Discord channel webhook URL, for phone push via Discord's app |

Once the dashboard is open:

| Key | Does |
| --- | --- |
| `r` | Refresh now (uses 4 API credits) |
| `n` | Toggle desktop notifications |
| `a` | Toggle auto-refresh |
| `o` | Set or change the origin |
| `d` | Change the destination |
| `f` | Track a different flight |
| `q` | Quit |

The countdown ticks every second off your system clock and touches no network.
Only `r` and the auto-refresh spend API credits, and the INFO panel shows your
running total.

### Watch mode

No interface. Give it several flights and it reports their takeoffs and
landings.

```powershell
flighttrack watch -flights QF2,CX251,SQ322 -notify console,desktop
```

| Flag | Default | Does |
| --- | --- | --- |
| `-flights` | required | Comma-separated flight numbers; add `:DEST` (e.g. `BA117:LHR`) to get a "probably landed" alert when contact is lost on approach |
| `-interval` | `90s` | How often to poll OpenSky |
| `-notify` | `console` | Comma-separated: `console`, `desktop`, `webhook`, `discord` |
| `-webhook-url` | — | HTTPS endpoint to POST events to |
| `-discord-url` | — | Discord channel webhook URL |
| `-confirm` | `2` | Consecutive polls a change must hold before it is reported |
| `-lost-after` | `25m` | Report a loss of contact after this long with no data |
| `-state-file` | `flighttrack-watch-state.json` | Where flight phases are persisted across restarts |
| `-once` | off | Poll once and exit |

Webhooks receive the full event as JSON. Plain HTTP is refused to anything but
loopback, so events never cross a network in the clear.

### Phone notifications

The `discord` sink posts events into a Discord channel as a coloured embed
(blue takeoff, green landing, gold arriving-soon, red signal-lost), and
Discord's own mobile app handles delivery to your phone — which is the part
that matters, since it is the same infrastructure your regular messages use
rather than a shared free push service.

A Discord webhook posts into a channel; it cannot DM you directly, so the
practical way to get a private, DM-like experience is a small server with
just yourself in it (or a channel only you can see there), with mobile
notifications turned on for it.

1. In that server: **Server Settings → Integrations → Webhooks → New
   Webhook**, pick the channel, copy the webhook URL.
2. In flighttrack: main menu → **Setup Discord webhook** → paste it → Enter.
   It is validated immediately and remembered for next time. `ctrl+t` on that
   screen sends a real test notification, so you can confirm delivery there
   and then without needing `-dev` mode or a real flight.

The webhook is then used automatically by both the dashboard and watch mode.
For a one-off override, or for watch mode running somewhere without the
in-app screen, the command line still works the same way:

```powershell
flighttrack -flight QF2 -to LHR -discord https://discord.com/api/webhooks/123.../abcXYZ
flighttrack watch -flights QF2,CX251 -notify console,discord -discord-url https://discord.com/api/webhooks/123.../abcXYZ
```

The URL can also come from `FLIGHTTRACK_DISCORD`. A flag or env value always
wins over whatever was saved via Setup Discord webhook. Treat the URL like a
password — anyone with it can post into that channel — but unlike a bot token
it can't do anything beyond that one channel.

### Settings

Main menu → **Settings** picks a colour theme — Default, High Contrast, or
Monochrome — applied immediately and remembered. Monochrome trades away the
green/amber/red status colouring for a plain look; the others keep it.

## API credentials

Anonymous access gives about 400 credits a day, and a snapshot costs 4 — call
it 100 refreshes. A free account at
[opensky-network.org](https://opensky-network.org) raises that to 4000. Create
an API client, then:

```powershell
setx OPENSKY_CLIENT_ID "your-id"
setx OPENSKY_CLIENT_SECRET "your-secret"
```

Open a new terminal afterwards. Credentials are read from the environment only;
this app never writes them to disk.

## Where your data lives

| What | Where |
| --- | --- |
| Search history and cached positions | `%APPDATA%\flighttrack\history.json` |
| Discord webhook and colour theme | `%APPDATA%\flighttrack\config.json` |
| Watch-mode flight states | `flighttrack-watch-state.json` in the working directory |

The history keeps your five most recent searches. `flighttrack history` prints
it; `flighttrack history -clear` deletes it.

## What it cannot do

Worth knowing before you rely on it.

**It does not know where a flight is going.** OpenSky publishes a callsign and
a position, and nothing else — no route, no schedule, no destination. That is
why you type the destination yourself, and why there is no way to search for
"flights from DUB to LHR".

**The ETA is a straight-line estimate.** It is the great-circle distance to the
destination divided by current ground speed. It ignores winds, filed routing,
ATC vectoring, holding and the approach, so it reads optimistic — most
noticeably in the last hour. The dashboard labels it `[fair]` in cruise and
`[rough]` when the aircraft is close in or off cruise speed. It is a countdown,
not a promise.

**A flight has to be airborne and in coverage to be found.** ADS-B is
crowd-sourced, with real gaps over oceans, at low altitude, and anywhere
receiver coverage is thin. A flight that has not pushed back does not appear at
all. When contact is lost mid-flight, watch mode says exactly that rather than
guessing that it landed.

**Progress needs an origin.** Without one the app can only show how far the
aircraft has come since you started watching, and it says so on the bar
instead of dressing it up as route progress.

## iOS app

`ios/` is a native SwiftUI app for iPhone. It is not a rewrite: it runs the
same Go code as the terminal app, compiled into the app with
[gomobile](https://pkg.go.dev/golang.org/x/mobile/cmd/gomobile). Swift does
the screens and the iOS plumbing; every flight rule lives in Go, once.

### Run it

1. Open `ios/FlightClub.xcodeproj` in Xcode.
2. Pick the **FlightClub** scheme (not GoCore) and a simulator or a
   plugged-in iPhone.
3. Press ⌘R.

The first build installs gomobile and builds `ios/build/Flightcore.xcframework`
from the Go code, which takes a few minutes; later builds skip that unless a
Go file changed. Go itself must be installed (`brew install go`). If the Go
step fails, its output is in `ios/build/go.log`.

On a real iPhone, set a team under the FlightClub target's **Signing &
Capabilities**. A free Apple ID works (a "Personal Team"), but the install
expires after seven days; run it from Xcode again to reinstall. The first time,
the phone may ask you to turn on Developer Mode and to trust your Apple ID
under **Settings → General → VPN & Device Management**.

### What it does

| Tab | Shows |
| --- | --- |
| History | Your last five searches, each with Track to follow it again |
| Flights | Flights being followed: countdown, progress, and a detail screen |
| Settings | Notification status, Discord webhook, OpenSky credentials |

Landing alerts come in layers, because iOS does not let an app poll in the
background on its own schedule:

| Layer | When it fires | Reliable? |
| --- | --- | --- |
| Event notification | A refresh sees takeoff, landing, probable landing, lost contact, or arriving soon | Yes while the app is open; otherwise only when background refresh runs |
| ETA reminder | Ten minutes after the estimated arrival, rescheduled on every refresh | Always delivered, but an estimate |
| Background refresh | When iOS chooses, at most every 15 minutes | Best effort; not in the Simulator |
| Discord | Every notified event, if a webhook is set | As reliable as Discord's push |

For a dependable real-time landing alert with the app closed, run
`flighttrack watch -flights BA117:LHR -notify discord` on an always-on machine.

## How it fits together

```
 SwiftUI app (ios/)                 terminal app (internal/ui)
 screens, notifications,            Bubble Tea screens
 Keychain, background refresh              │
        │ Swift calls                      │
 mobile/flightcore (Go)                    │
 adapter only, no logic                    │
        │                                  │
 internal/session, internal/tracker  ◄── watch mode also uses tracker
        │                                  │
 internal/opensky, eta, airports, history, notify, config
 the core, shared by every front end
```

`gomobile bind` compiles `mobile/flightcore` and everything below it into a
native iOS framework with generated Objective-C headers. Swift imports it like
any Apple framework (`import Flightcore`); Go functions become Swift methods,
a Go `error` becomes a Swift `throws`, and Go structs become classes whose
fields are properties. The Go code runs inside the app process on the phone:
there is no server.

| Swift (iOS only) | Go (shared) |
| --- | --- |
| Screens, navigation | OpenSky fetching and parsing |
| Delivering notifications | Flight number parsing (BA117 to BAW117) |
| Scheduling the ETA reminder | Airport table and search |
| Keychain storage | Great-circle ETA and route progress |
| Background refresh timing | Takeoff, landing and probable-landing detection |
| The one-second clock | Alert rules, refresh interval, history, Discord |

`mobile/flightcore` exists because gomobile can only carry simple types across
to Swift (strings, numbers, booleans, and pointers to structs): no maps, no
`time.Time`, no slices of structs. It turns the core's types into flat ones
(Unix seconds for times, `Len`/`Get` wrappers for lists) and holds no logic of
its own.

The core must never depend on a front end. `internal/layering` holds a test
that fails if a core package imports Bubble Tea, the terminal UI or the iOS
binding.

The terminal app still has its own older copy of the takeoff, landing and
arriving-soon rules in `internal/ui/update.go`. Moving it onto
`internal/session` would remove that duplication.

## Building

```powershell
go build -o flighttrack.exe ./cmd/flighttrack   # build
go test ./...                                    # tests
go vet ./...                                     # vet
```

To render every screen without launching the app:

```powershell
go test -run TestPreviewRender -v ./internal/ui/
```

`flighttrack -dev` opens the dashboard on a fake flight without touching the
API; pressing `ctrl+t` then simulates its landing, which is the way to test
that notifications fire.

### Regenerating the airport table

`internal/airports/data_gen.go` holds 4,570 airports compiled into the binary,
generated from the public-domain
[OurAirports](https://github.com/davidmegginson/ourairports-data) dataset. To
refresh it, download `airports.csv` from that repository and run:

```powershell
go run ./cmd/genairports -in airports.csv -out internal/airports/data_gen.go
```

The CSV is not needed afterwards. Tests check known coordinates and route
distances, so a bad regeneration fails loudly rather than quietly producing
wrong ETAs.

### Layout

```
cmd/flighttrack/           the command line: dispatch, flags, help
cmd/genairports/           airport table generator
internal/ui/               the terminal dashboard (model, update, screens, panels)
internal/watch/            background watch mode
internal/session/          one tracked flight: ETA, progress, alerts, refresh policy
internal/tracker/          takeoff and landing state machine
internal/layering/         test that keeps the core free of any front end
internal/opensky/          API client, flight-number matching
internal/eta/              great-circle maths, arrival estimates
internal/airports/         embedded airport table
internal/history/          saved searches and position cache
internal/config/           saved Discord webhook and colour theme
internal/notify/           desktop, webhook and Discord notifications
internal/textfmt/          shared text helpers
internal/version/          build stamp and the GitHub release check
mobile/flightcore/         the Go API the iOS app sees (gomobile binding)
ios/FlightClub/            the SwiftUI app (App, Core, Notifications, Views)
ios/scripts/build-core.sh  builds the Go core into Flightcore.xcframework
```

Inside `internal/ui`, each screen keeps its key handling and its rendering in
one file (`screen_main.go`, `screen_history.go`, `screen_flight.go`,
`screen_airport.go`, `screen_dashboard.go`, `screen_discord_setup.go`,
`screen_settings.go`, `screen_handbook.go`), with `model.go` holding the
shared state, `update.go` routing messages between them, and `styles.go`
holding the colour themes.
