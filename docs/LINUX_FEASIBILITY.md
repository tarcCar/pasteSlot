# Linux X11 feasibility

Task 6.2 provides a disposable X11 protocol probe. No Linux product support is established. The probe uses XGB v1.3.1 (BSD-3-Clause and Google patent clause), a pure Go dependency with no native build toolchain. Its binary adds the X11 protocol client. XTEST and a tray host must be available on the server for their respective operations.

Build on Linux x86-64 with Go 1.24 or newer using `CGO_ENABLED=0 go build -o /tmp/pasteslot-x11-prototype ./cmd/linux-x11-prototype`. Run `/tmp/pasteslot-x11-prototype` in a disposable desktop session. Ctrl+C in the launching terminal exits. The probe requests Ctrl+Shift+V and Ctrl+Shift+C grabs and attempts XEmbed tray docking. It refuses to replace an occupied clipboard and never accepts an unverified copy as a saved slot. Synthetic paste delivery is ambiguous. The probe is experimental and does not implement the full product workflow.

Record distribution, architecture, desktop, X11 session, keyboard layout, revision and Go version. On native Xfce and Plasma X11, check shortcut conflicts and release, tray host presence and quit, focus and actual paste in an editor, browser and terminal, explicit copy with and without selection, and clipboard ownership changes. X11 owner window IDs cannot establish writer identity. Delayed transfers and restoration require additional native investigation. XWayland is a separate environment.

## Evidence

The Windows host has Ubuntu 24.04.3 x86-64 under WSLg with XWayland. Native Xfce and Plasma sessions were unavailable. Cross-builds and portable tests do not establish native behavior. No supported Linux configuration is declared. Task 6.3 retains native adapter verification and Wayland remains separate.

The current probe only checks selection ownership after copy. It does not
retrieve selection contents, restore target focus, wait for shortcut release,
or provide a tray menu. It assumes the usual Num Lock modifier mapping.
Consequently the native workflow and transfer criteria remain incomplete.
Windows/amd64 verification passed for `go test -count=1 ./internal/linuxx11probe`,
`go test -count=1 ./...`, `go build ./...`, the Linux/amd64 CGO-disabled
probe cross-build, and `git diff --check`. No native desktop run was performed.
