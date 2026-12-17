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
