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

## Task 6.4 — Wayland feasibility

This is a source review dated 2026-12-17. No native Wayland portal session,
permission dialog, shortcut, focus transition or paste was exercised. The
existing isolated X11 tests do not cover Wayland or XWayland. No Wayland
combination is supported by this investigation.

### Protocol and policy findings

| Capability | Candidate and limits |
| --- | --- |
| Global shortcuts | [GlobalShortcuts](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.GlobalShortcuts.html) v2 creates an application-bound session. BindShortcuts can be attempted once per session. The preferred trigger is a suggestion and the user may bind fewer shortcuts. Use returned IDs and trigger descriptions, Activated/Deactivated and ShortcutsChanged. ConfigureShortcuts requires v2. Recreate a session for changed bindings when needed, and report denied or missing bindings. Check the installed interface version. |
| Focus | [XDG activation](https://wayland.app/protocols/xdg-activation-v1) requests activation of a surface using a token. The compositor can reject a token, including one lacking a suitable recent input serial. A shortcut activation may provide an activation token for the app window. There is no portable portal operation here to identify and restore an arbitrary prior application's focused surface. Closing a popup does not guarantee the original target receives focus. |
| Input | [RemoteDesktop](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.RemoteDesktop.html) creates a session, selects device types and starts it with user-controlled permission. Check the granted keyboard bit. With v2, ConnectToEIS provides an [EI](https://libinput.pages.freedesktop.org/libei/) connection when available. After connecting, send input exclusively through EI. The portal also documents D-Bus NotifyKeyboard methods. Neither submission path proves delivery to the intended application. Permission may be revoked or the session closed. Avoid input before a valid grant and target assurance. |
| Clipboard and save | [Clipboard](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.Clipboard.html) extends compatible RemoteDesktop or InputCapture sessions. RequestClipboard must precede session start; check clipboard_enabled in the start response. MIME transfers use file descriptors and asynchronous ownership signals. An ownership change does not authenticate the writer or prove a fresh selection from the intended application. No safe selected-text capture or universal restoration is established. Fail before requesting copy until attribution is demonstrated. Bound transfers and preserve or explicitly disclose loss of prior formats and ownership. |
| Input capture | [InputCapture](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.InputCapture.html) lets the compositor activate capture, currently using pointer barriers. It cannot be activated immediately by the client and is not a global shortcut registrar or a paste mechanism. |
| UI and tray | [GOUI v0.8.2](https://github.com/golang-gui/goui/blob/v0.8.2/README.md#platforms-and-dependencies) requires X11 on Linux and XWayland in Wayland sessions. Native Wayland rendering is not established. Validate window lifecycle and focus under XWayland independently. Tray hosting and menu behavior need separate StatusNotifierItem or other desktop integration validation. XEmbed results do not transfer automatically. |

The [shortcuts specification](https://specifications.freedesktop.org/shortcuts/latest/)
describes preferred trigger syntax using XKB key names. A portal backend and
its compositor determine what is actually available. Discover the session bus
interface and version before requesting a session. Handle request cancellation,
denial, missing interfaces, session closure and changes without silently
claiming a binding. Avoid retaining activation or restore tokens longer than
needed. Do not request remote input or clipboard access without explicit user
action. The product must not monitor the clipboard.

### Backend source comparison

The following are source observations. Distribution packaging, desktop identity,
portal routing, compositor version and policy can change runtime behavior.

| Candidate | Source evidence | Runtime status |
| --- | --- | --- |
| GNOME | [GNOME portal 48.0 GlobalShortcuts](https://github.com/GNOME/xdg-desktop-portal-gnome/blob/48.0/src/globalshortcuts.c) uses GNOME Shell accelerator methods and exposes backend version 1. [RemoteDesktop](https://github.com/GNOME/xdg-desktop-portal-gnome/blob/48.0/src/remotedesktop.c) uses Mutter remote desktop and clipboard integration. | Untested on GNOME Wayland. Version 2 shortcut configuration cannot be inferred from this backend. |
| KDE Plasma | [KDE portal 6.3.0 GlobalShortcuts](https://github.com/KDE/xdg-desktop-portal-kde/blob/v6.3.0/src/globalshortcuts.cpp) exposes backend version 1 and maps actions through KDE shortcut facilities. [RemoteDesktop](https://github.com/KDE/xdg-desktop-portal-kde/blob/v6.3.0/src/remotedesktop.cpp) depends on KWin integration and session policy. | Untested on Plasma Wayland. Check available devices and clipboard permission at runtime. |
| wlroots / Sway | The [wlr backend README](https://github.com/emersion/xdg-desktop-portal-wlr) lists Screenshot and ScreenCast. Other interfaces require another configured backend or a separate compositor-specific solution. | Untested. wlr alone does not provide GlobalShortcuts or RemoteDesktop. |

### Task 6.5 validation matrix

These are proposed test combinations. Record actual distribution, compositor,
portal frontend/backend and version, session type, keyboard layout, GOUI
backend and permission state for every run. No row currently has a passing
native result.

| Session candidate | Version to record | Status |
| --- | --- | --- |
| GNOME Wayland | GNOME Shell, Mutter, xdg-desktop-portal-gnome, portal frontend | Untested |
| KDE Plasma Wayland | Plasma, KWin, xdg-desktop-portal-kde, portal frontend | Untested |
| Sway or another wlroots compositor | Compositor, wlr backend, any additional backend, portal frontend | Untested |
| XWayland within each candidate | XWayland and GOUI versions, compositor and portal versions | Untested separately |

In an isolated session, explicitly grant or deny each requested permission.
Using synthetic text and a disposable configuration, test default and alternate
shortcut bindings, conflicts, rebinding, cancellation and session loss. Check
that popup focus and Escape leave the target unchanged, then verify paste in an
editor, browser field and terminal. Exercise focus changes during the popup,
keyboard layouts and delayed clipboard reads. Test save only after independent
fresh writer attribution is proven, including no selection, denial, changed
ownership and overwrite cancellation. Verify clipboard formats and restoration
with synthetic fixtures and confirm unsupported cases fail before mutation.
Check tray availability and Quit separately. Record observed delivery and
restoration independently of input submission. Stop on unsafe or unverifiable
operations. Declare support only for combinations with documented passing
acceptance evidence and explicit capability limits. No permission requests or
runtime tests were performed for this source review.
