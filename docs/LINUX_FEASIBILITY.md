# Linux X11 feasibility

Task 6.2 is a standalone experiment. It establishes a candidate X11 integration for further adapter work. PasteSlot has no Linux product support yet. Wayland and XWayland require separate investigation.

## Probe

The probe uses [XGB v1.3.1](https://pkg.go.dev/github.com/jezek/xgb@v1.3.1) under its BSD-3-Clause and Google patent licenses. It adds a pure Go X11 client to the binary and requires no native build toolchain. XTEST, XFixes and an XEmbed tray host are used when available. The probe registers Ctrl+Shift+V and Ctrl+Shift+C, discovers lock modifiers, waits for key release, and declines input when focus changes. It provides a tray menu with Quit. It accepts only an explicit authenticated, local Xvfb display owned by the current user. It refuses shared desktops, including WSLg `:0`.

Build with `CGO_ENABLED=0 go build -o /tmp/pasteslot-x11-prototype ./cmd/linux-x11-prototype`. Run with `--display :97` only against a separately started private Xvfb with a private Xauthority file and `-nolisten tcp`. Ctrl+C or the tray menu exits. The scripts below create and clean up their own display and session. The optional `--allow-text-snapshot` flag permits reoffering synthetic UTF-8 text. Reoffered text can be lost when the probe exits, and the original X11 owner cannot be restored. Occupied clipboards are declined by default.

Selection transfers are bounded to 64 KiB and timed out. The probe rejects unsupported targets, checks ownership before replacement and restoration, and never logs selection contents. Ownership checks and replacement are not atomic. An X11 owner ID cannot authenticate the writer. Copy from an initially empty clipboard is observed only as an experiment, and the probe refuses to save the result. XTEST submission alone does not confirm paste delivery.

## Evidence from 2026-12-17

The implementation starts from `1ba5f28`. Tests ran in a dedicated WSL2 Ubuntu 24.04.5 LTS x86-64 distribution with kernel `6.18.33.1-microsoft-standard-WSL2` and Go 1.26.5. The private Xvfb server used X11, an authenticated local socket, no TCP listener and the default `evdev` / `pc105` / `us` layout. Xvfb was `2:21.1.12-1ubuntu1.9`, Xauth `1:1.1.2-1build1`, Xfce session 4.18.3, panel 4.18.4, xfwm4 4.18.0, Plasma workspace 5.27.12, KWin X11 5.27.11, and Mousepad 0.6.1. Each desktop ran on the private display with a separate D-Bus session and temporary home and XDG directories. These were headless X11 sessions under WSL, not a native Linux hardware session or WSLg/XWayland.

| Case | Result | Scope |
| --- | --- | --- |
| Key mapping, lock variants, release bitmap, transfer bounds | Passed | Portable tests with synthetic inputs |
| Shortcut conflict and release on shutdown | Passed | Private Xvfb, competing client and restart |
| Held shortcut timeout and changed focus | Passed | Private Xvfb, input declined |
| UTF-8 and TARGETS transfers, including INCR | Passed | Private synthetic selection owner |
| Refusal, timeout, cancellation and changed owner | Passed | Private synthetic selection owner |
| Paste, text reoffer and explicit copy | Passed | Private fixture confirms delivery; capture is refused without attribution |
| Tray host loss, redocking, menu cancellation and Quit | Passed | Private fixture |
| Xfce X11 tray embedding, focus and editor paste | Passed | Real xfwm4, panel and Mousepad; editor explicitly copied the pasted test text for verification |
| Plasma X11 tray embedding, focus and editor paste | Passed | Real KWin, plasmashell, xembedsniproxy and Mousepad; activation requested through the window manager |
| Browser and terminal paste | Untested | No browser or terminal client installed in the lab |
| Other layouts, native hardware, GOUI integration and full product acceptance | Untested | Required for further adapter and platform verification |
| Wayland and WSLg/XWayland | Untested | Separate capability investigation |

The XEmbed route worked with the tested Plasma proxy and Xfce panel. StatusNotifierItem integration remains a candidate for environments without an XEmbed host. The editor checks confirm only the tested Mousepad workflow. Focus and clipboard ownership can change between checks, and application-specific paste behavior remains unverified.

## Reproduction

Install Go 1.24 or newer, Xvfb and xauth. Desktop runs additionally require `dbus-run-session`, `setsid`, `xprop`, Mousepad and the corresponding Xfce or Plasma X11 packages. Plasma uses `kwin_x11`, `plasmashell` and `xembedsniproxy`. Run from the repository root in Linux. The lab used a local module cache with `GOSUMDB=off` because WSL could not validate the network proxy certificate. Existing `go.sum` checks remained in force.

```sh
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 sh scripts/test-linux-x11-wsl.sh
CGO_ENABLED=0 PASTESLOT_X11_DESKTOP=xfce sh scripts/test-linux-x11-wsl.sh
CGO_ENABLED=0 PASTESLOT_X11_DESKTOP=plasma sh scripts/test-linux-x11-wsl.sh
```

All five commands passed in the lab. Windows/amd64 also passed `go test -count=1 ./...`, `go build ./...` and a CGO-disabled Linux/amd64 probe cross-build. The scripts use synthetic data and do not connect to the user's desktop clipboard. Task 6.3 retains adapter and native acceptance verification.

## Task 6.3 — X11 adapter verification

The experimental adapter in `internal/platform/linux` implements configured
global grabs, foreground tokens, XEmbed tray actions and bounded clipboard
paste. It uses the existing XGB v1.3.1 dependency. It accepts only local X11
displays and declines Wayland/XWayland. No Linux product entry point is wired.

An X11 selection owner does not authenticate the copy writer. Selected-text
capture therefore reports unsupported before requesting a copy, including when
replacement consent is supplied. Paste accepts an empty clipboard or a
reproducible UTF-8 selection advertising only TARGETS and UTF8_STRING. Other
formats and transfers above 64 KiB are declined before replacement. Transfers
are bounded and ownership is checked before replacement and restoration.

For an external previous owner, the adapter reoffers the previous UTF-8 text
while running, but reports ClipboardRestored=false because the original owner
cannot be restored. Reoffered data can disappear on exit. Empty or
adapter-owned selections can be restored if ownership remains unchanged.
XTEST submission reports ambiguous delivery. A new clipboard owner is left
untouched. These limits apply even when a tested editor received the text.

### Verification environment and results

The 2026-12-17 run used Ubuntu 24.04 x86-64 under WSL2, Go 1.26.5,
private authenticated Xvfb with TCP disabled, and isolated D-Bus sessions.
The desktop tests used Xfce and KDE Plasma X11 with Mousepad. The lab uses
synthetic text and a separate temporary home. The test scripts verify the
private server before sending input.

- `CGO_ENABLED=0 go test -count=1 ./...` and `CGO_ENABLED=0 go build ./...` passed.
- `CGO_ENABLED=0 sh scripts/test-linux-x11-wsl.sh` passed. Adapter tests covered
  grab conflicts and release, held modifiers, cancellation, changed focus,
  bounded incremental transfers, unsupported formats, changed owners,
  reoffering, tray host loss and redocking, menu cancellation and Quit.
- `CGO_ENABLED=0 PASTESLOT_X11_DESKTOP=xfce PASTESLOT_X11_ADAPTER_ONLY=1 sh scripts/test-linux-x11-wsl.sh`
  and the equivalent `plasma` command passed. Both embedded the icon and
  delivered synthetic text to Mousepad, verified by an explicit copy.
  The desktop runs use separate sessions to avoid clipboard-manager state
  crossing between the prototype and adapter tests.
- Windows/amd64 `go test -count=1 ./...`, `go build ./...`, Linux/amd64
  CGO-disabled adapter cross-build, changed-file `gofmt -d` and
  `git diff --check` passed.

Native Linux hardware, browser and terminal targets, GOUI integration,
selected-text attribution and full product acceptance remain unverified.
These results do not establish Linux or Wayland product support.

## Task 6.3 — Review corrections, round 1

The adapter now synchronizes XFixes notifications and tracks a local selection
generation, including repeated timestamps and same-window reacquisition.
Final target, keyboard and selection checks and XTEST submission occur under
a server grab. A competing selection is preserved during restoration and close.
The exact Control key assigned to ControlMask is used for input. Failed input
attempts release successfully pressed keys and retain delivery ambiguity.

The optional TrayStatusSource contract exposes current availability and changes
without content. Failed docking is retried with bounded, cancellable delays.
The contract reports a successful docking request, and the isolated desktop
tests separately verify actual embedding.

The 2026-12-17 correction run passed Windows/amd64 `go test -count=1 ./...` and
`go build ./...`. The isolated Ubuntu/WSL lab passed `CGO_ENABLED=0 go test
-count=1 ./...`, `CGO_ENABLED=0 go build ./...`, and
`CGO_ENABLED=0 sh scripts/test-linux-x11-wsl.sh`. The private Xvfb suite
covered queued same-owner changes, changed focus, competing shutdown ownership,
Control remapping, every XTEST failure boundary, delayed reads, cancellation,
tray failure and recovery, host replacement and stream closure. The desktop
test is skipped in the Xvfb-only run and passed separately in isolated Xfce
and Plasma sessions with `PASTESLOT_X11_ADAPTER_ONLY=1` and
`PASTESLOT_X11_DESKTOP=xfce` or `plasma` using the same script.

Native hardware, browser and terminal targets, GOUI integration and full
product acceptance remain unverified. X11 cannot authenticate copy writers or
confirm application delivery. Task 6.3 remains unchecked.

## Task 6.3 — Review corrections, round 2

Clipboard notifications are active only during an explicit paste and its
restoration. The adapter fences queued events before another subscription.
A failed cleanup disables further subscriptions. Reoffered text remains
available until ownership is lost or the adapter closes.

A persistent barrier window and a pool of four requestor windows bound XID use.
Cancelled conversions keep their requestor quarantined until the old response
and any INCR transfer finish and queued events are fenced. Unresponsive peers
can exhaust the pool. A timed-out barrier is retired to prevent a late event
from acknowledging a later fence. Tray menu windows are retained between
openings. Redocking reuses the allocated icon, font and graphics context IDs
after fencing earlier events.

The 2026-12-17 correction run passed these commands on Windows/amd64

```sh
go test -count=1 ./...
go build ./...
git diff --check
```

The changed Go files also passed `gofmt -d` with no output. The isolated
Ubuntu/WSL lab passed

```sh
CGO_ENABLED=0 go test -count=1 ./internal/platform/linux
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 sh scripts/test-linux-x11-wsl.sh
CGO_ENABLED=0 PASTESLOT_X11_DESKTOP=xfce PASTESLOT_X11_ADAPTER_ONLY=1 sh scripts/test-linux-x11-wsl.sh
CGO_ENABLED=0 PASTESLOT_X11_DESKTOP=plasma PASTESLOT_X11_ADAPTER_ONLY=1 sh scripts/test-linux-x11-wsl.sh
```

Private Xvfb tests covered idle subscription state, cleanup failure, cancellation,
100 sequential barriers and conversions under a two-window budget, repeated
paste, quarantined late notifications and INCR writes, pool exhaustion and
recovery, connection loss, and 20 tray menu and redock cycles under a two-window
budget. A destroyed icon was also recovered. The desktop test was skipped in
the Xvfb-only run and passed separately with Xfce and Plasma and Mousepad.

Native hardware, browser and terminal targets, GOUI integration and full
product acceptance remain unverified. Task 6.3 stays unchecked.

## Task 6.3 — Review correction, round 3

Private window creation retains its allocated ID after a confirmed X protocol
error. An indeterminate result retires the private-window facility until the
connection closes. No unknown window is reused or explicitly destroyed.

The 2026-12-17 Windows run passed `go test -count=1 ./...`, `go build ./...`,
changed-file `gofmt -d` and `git diff --check`. The isolated Linux lab passed

```sh
CGO_ENABLED=0 go test -count=1 ./internal/platform/linux
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 sh scripts/test-linux-x11-wsl.sh
CGO_ENABLED=0 PASTESLOT_X11_DESKTOP=xfce PASTESLOT_X11_ADAPTER_ONLY=1 sh scripts/test-linux-x11-wsl.sh
CGO_ENABLED=0 PASTESLOT_X11_DESKTOP=plasma PASTESLOT_X11_ADAPTER_ONLY=1 sh scripts/test-linux-x11-wsl.sh
```

The private Xvfb suite exercised 50 confirmed creation failures for each
caller under a two-ID budget, recovery with the retained IDs, and ambiguous
creation results that retired the facility without destroying an unknown
window. Desktop checks passed separately in Xfce and Plasma. Native hardware,
browser and terminal targets, GOUI integration and full acceptance remain
unverified. Task 6.3 stays unchecked.

## Owner closure for task 6.3

On 2026-12-17 the owner directed closing 6.3 because native Linux hardware is
unavailable. The isolated WSL Xvfb, Xfce and Plasma checks passed. Native
hardware, browser and terminal targets, GOUI integration and full product
acceptance remain unverified. This closure does not establish Linux, XWayland
or Wayland product support.
