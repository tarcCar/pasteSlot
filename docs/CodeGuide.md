# PasteSlot Code Guide

This guide describes how to implement PasteSlot consistently. Product behavior and acceptance criteria live in [`SPEC.md`](SPEC.md); component boundaries and platform decisions live in [`ARCHITECTURE.md`](ARCHITECTURE.md); work is tracked in [`TASKS.md`](TASKS.md). If this guide conflicts with those documents, follow the spec and architecture and update the documents when a decision changes.

## Product and architecture at a glance

PasteSlot is a local-first Go desktop utility for permanent text slots. It uses GOUI for one shared popup and settings interface, versioned JSON for local persistence, and small native adapters for operating-system integration. Windows is the first target; macOS and Linux support must be validated separately.

```text
GOUI views  <── typed actions/state ──>  app coordinator  <──> JSON persistence
                                             ▲
                                             │ platform events / requests
                                       OS adapter(s)
                         global shortcuts · tray · clipboard · focus · paste
```

- The coordinator owns workflows and application state.
- UI code renders state and sends user actions. It does not call native APIs or write configuration files directly.
- Persistence owns config loading, validation, migration, and safe writes.
- Platform adapters own OS-specific behavior and report failures/capabilities explicitly.
- Shared product logic must not assume an OS feature exists just because a GUI toolkit exposes a similarly named in-window feature.

## Project layout

Use the architecture document as the intended layout; adapt it to the actual repository without creating empty or speculative packages.

```text
cmd/pasteslot/                 # executable entry point and startup wiring
internal/app/                  # coordinator, lifecycle, actions, state
internal/config/               # config schema, defaults, validation, migrations
internal/slots/                # slot model and slot operations
internal/persistence/          # JSON paths, load/save, atomic replacement
internal/platform/              # shared capability contracts and event types
internal/platform/windows/      # initial Windows adapter
internal/platform/darwin/       # macOS adapter when implemented
internal/platform/linux/        # Linux adapter; keep X11/Wayland distinctions
internal/ui/                    # GOUI application, shared popup, settings
docs/                           # product and engineering documentation
```

Keep packages small and organized around ownership. Do not introduce service/controller/repository layers merely to imitate a web backend. Add an abstraction when it isolates a real boundary or materially improves testing.

## Go standards

- Use the Go version declared by the project and standard formatting (`gofmt`).
- Prefer clear, idiomatic Go and small functions with explicit inputs, outputs, and errors.
- Return errors with useful operation context; preserve the underlying error with `%w` where appropriate.
- Avoid panic for recoverable runtime, configuration, clipboard, shortcut, and filesystem failures.
- Use context cancellation for operations with a meaningful lifetime or timeout. Do not block the GOUI event thread on native calls or unbounded waits.
- Keep shared code portable. Put OS-specific calls and build constraints in the relevant platform package.
- Avoid `unsafe` unless required by a native binding; isolate it, document ownership/lifetime assumptions, and check all native return values.
- Prefer the standard library for JSON, filesystem, synchronization, and testing. Add dependencies only for demonstrated needs; review maintenance, license, build, and runtime impact.
- Do not add global mutable state where lifecycle-owned state or explicit dependencies are practical.

## GOUI usage

- Pin GOUI to a reviewed version in module metadata; do not depend on floating `latest` in reproducible builds.
- Check the official repository/docs and examples for the pinned version before using an API. GOUI's public API evolves while it is `v0.x`.
- Use documented declarative `ui` or widget APIs for shared UI. Keep paste and save modes in one popup component with mode-specific labels/actions.
- Verify window lifecycle, popup positioning, focus, event dispatch, and UI-thread rules in a small platform prototype before relying on them.
- Treat GOUI clipboard support and in-window keyboard shortcuts as UI capabilities. They do not by themselves provide OS-level global hotkeys, a system tray, focus restoration, or injected paste.
- Do not claim native integration is supported until the adapter has been exercised on the target OS.

### Pinned release baseline

PasteSlot pins [GOUI v0.8.2](https://github.com/golang-gui/goui/releases/tag/v0.8.2) from the [official repository](https://github.com/golang-gui/goui). The module requires Go 1.24 or newer. Use the release-specific [module API](https://pkg.go.dev/github.com/golang-gui/goui@v0.8.2), [declarative UI API](https://pkg.go.dev/github.com/golang-gui/goui@v0.8.2/ui), and [widget, event, focus, and popup API](https://pkg.go.dev/github.com/golang-gui/goui@v0.8.2/gui) when checking framework behavior. The [getting-started guide](https://golang-gui.github.io/getting-started/) records build and runtime requirements.

GOUI builds with `CGO_ENABLED=0` and does not require a C/C++ compiler, but still loads native runtime libraries. Its documented v0.8.2 targets are:

- Windows x64: Win32 windows and DirectWrite text; Direct2D, OpenGL, or software drawing.
- macOS Apple Silicon: AppKit windows and Core Text; OpenGL or software drawing. Signing and notarization are separate distribution steps.
- Linux x64/X11: Pango/Cairo text and OpenGL or software drawing; requires X11, GL, GLib, Fontconfig, Pango/Cairo, and GTK runtime libraries. Wayland runs through XWayland and needs validation on each target desktop.

The public API is still evolving. These UI and widget references do not establish a system-wide hotkey registrar or system-tray API; validate those separately in the platform adapter.
### GOUI v0.8.2 reference baseline

PasteSlot pins [GOUI](https://github.com/golang-gui/goui) v0.8.2 in `go.mod`. The project requires Go 1.24 or newer. GOUI is pre-1.0 and its public API evolves, so use the documentation for the pinned release:

- [v0.8.2 module documentation](https://pkg.go.dev/github.com/golang-gui/goui@v0.8.2)
- [Getting started and platform requirements](https://golang-gui.github.io/getting-started/)
- [Declarative app and window API (`ui`)](https://pkg.go.dev/github.com/golang-gui/goui@v0.8.2/ui), including `ui.Run`, `ui.Window`, view composition, and UI dispatch.
- [Widget, event, and window API (`gui`)](https://pkg.go.dev/github.com/golang-gui/goui@v0.8.2/gui).

GOUI supports builds with `CGO_ENABLED=0`, but it loads native system libraries at runtime. The documented v0.8.2 environments are:

- **Windows x64:** Win32 windows and DirectWrite.
- **macOS Apple Silicon:** AppKit and Core Text.
- **Linux x64 on X11:** requires X11, GL, GLib, Fontconfig, Pango/Cairo, and GTK runtime libraries. Wayland sessions use XWayland and must be validated on the target desktop.

Packaging, signing, and native behavior still need platform-specific verification. These UI APIs do not establish OS-level global-hotkey registration, a system tray, focus restoration, or injected paste. Keep those capabilities in platform adapters and verify them separately as required by the spec.

### GOUI API review for v0.8.2

The Windows entry point uses `ui.Run` from main, `ui.Window` for the
declarative window, and `App.FindWindow`, `Show` and `RequestState` to manage
its lifetime. The pinned [app source](https://github.com/golang-gui/goui/blob/v0.8.2/ui/app.go)
documents that window handles are GUI-thread-affine. Background callbacks use
`App.Post` before accessing them. The [window source](https://github.com/golang-gui/goui/blob/v0.8.2/ui/window.go)
and [GUI window API](https://pkg.go.dev/github.com/golang-gui/goui@v0.8.2/gui#Window)
define the window operations.

Shared views use `ui.MakeState`, bound inputs, labels, buttons, boxes and
scroll views. The [state source](https://github.com/golang-gui/goui/blob/v0.8.2/ui/state.go)
and [UI API](https://pkg.go.dev/github.com/golang-gui/goui@v0.8.2/ui)
describe these APIs. [Window and view shortcuts](https://github.com/golang-gui/goui/blob/v0.8.2/ui/shortcut.go)
handle input within the focused UI. Windows global shortcuts and the tray
remain the responsibility of the native adapter. This source review does not
establish native acceptance.

### Windows dependency notices

The portable ZIP includes [third-party notices](../packaging/windows/THIRD_PARTY_NOTICES.txt)
for the normal Windows amd64, CGO-disabled executable and the Go runtime.
The package build checks the notices against the linked module versions and
their license files. After changing dependencies or the Go toolchain, run
`./packaging/windows/generate-notices.ps1`, review the changes and run
`./packaging/windows/generate-notices.ps1 -Check` and
`./packaging/windows/test.ps1` on Windows. Inspect upstream notices for any
new obligations before distributing a new dependency.

## Platform integration

- Keep global shortcut registration, tray lifecycle, foreground-target handling, clipboard operations, simulated copy/paste, and startup behavior behind narrow adapter contracts.
- Model unsupported capabilities, permission requirements, registration conflicts, and partial failures explicitly. Do not silently substitute a no-op implementation.
- Capture the target application before showing the popup when the platform supports it. Keep target tokens opaque to shared code.
- Treat selection capture as an explicit copy request. Validate freshness; never present stale clipboard contents as newly selected text.
- Coordinate clipboard writes, target focus, paste simulation, and any restoration in the adapter. Clipboard ownership and delayed reads vary by OS, so promise only verified behavior.
- Use event-driven input. Do not poll for global shortcuts or clipboard changes.
- macOS permissions and signing, Linux X11 behavior, and Linux Wayland restrictions require distinct validation. Build success alone is not platform acceptance.

## Configuration and slot data

- Store settings and slots in the versioned local JSON format described by the spec.
- Keep slot IDs stable and independent of display order. Preserve multiline Unicode text exactly.
- Validate schema version, IDs, quick-key uniqueness, shortcut conflicts, and required values before activating config.
- Migrate only known older versions. Reject unknown future versions without overwriting the user's file.
- Write through a temporary file in the same directory and replace atomically where supported. Surface failures and preserve a recovery path for invalid input.
- Serialize writes so concurrent edits cannot lose newer state. The MVP reloads external file edits on next launch; do not add live watching without conflict and atomic-write handling.
- Configuration is plain text and is not encrypted in the MVP. Do not log slot contents or clipboard text.

## UI and workflow behavior

- Keep workflow rules in the coordinator, not in view callbacks or platform code.
- Support mouse selection and keyboard operation: configured quick key, arrows, Enter, and Escape.
- Escape/cancel must not alter a slot or paste text.
- Empty slots must not trigger a paste; explain the state clearly.
- Prevent duplicate concurrent paste/save operations and make loading/failure states visible.
- Keep keyboard focus visible and labels understandable. Ensure every primary action is reachable without a mouse.

## Testing and verification

- Add focused Go tests for changed core behavior: config validation/migrations, safe persistence, slot operations, and coordinator state transitions.
- Use temporary directories for filesystem tests. Do not use real clipboard, tray, or desktop state in unit tests.
- Keep platform-specific behavior behind adapter boundaries so core logic can be tested with small fakes.
- Native integration requires manual checks on the target OS and, where relevant, representative target applications. Record exact environment, steps, and observed limitations.
- Resource-use and latency measurements are optional and do not gate implementation or release. If reporting a concrete performance claim, measure the relevant build and OS, state the method, and say whether helper processes are included; do not present estimates as facts.
- Do not claim a test, build, or platform check passed unless it was actually run.

## Privacy, reliability, and scope

- No automatic clipboard history, clipboard polling, network activity, telemetry, account, server, or backend.
- Capture text only after explicit user action. Keep transient captured text only as long as needed.
- Never include slot or clipboard contents in logs, crash messages, or diagnostic output.
- Preserve valid in-memory configuration when a file edit is invalid; report the problem and leave the input available for recovery.
- Keep changes aligned with the MVP. Defer search, groups, variables, encryption, profiles, and import/export unless the user or updated spec requests them.
- Update `SPEC.md`, `ARCHITECTURE.md`, and `TASKS.md` when implementation evidence changes product behavior, platform support, or a project decision.

### Linux runtime and integration baseline

GOUI v0.8.2 documents Linux x86-64 on X11. Its
[pinned README](https://github.com/golang-gui/goui/blob/v0.8.2/README.md#platforms-and-dependencies)
lists X11, Xext, Xrender, Xrandr, Xcursor, GL/GLX, GLib/GIO, Fontconfig and
Pango/Cairo runtime libraries. GTK supplies appearance settings and native
file dialogs. Actual library use depends on the backend and features used.
The GOUI build can use CGO_ENABLED=0 without a C compiler or development
headers. Runtime libraries must still be available on the target desktop.

Task 6.2 tested XGB v1.3.1 on private Xvfb displays with Xfce and KDE Plasma
under WSL. The [feasibility record](LINUX_FEASIBILITY.md) lists commands,
versions and limitations. The probe uses X11 key grabs, XTEST, XFixes and XEmbed.
Keep platform integration separate from GOUI. X11 selection ownership alone
cannot prove the source process. Require fresh target-attributed evidence for
capture. The owner closed task 6.3 with native hardware verification outstanding
because no Linux hardware is available. Verify native behavior before claiming
Linux support, and keep XWayland and native Wayland validation separate. The
[architecture](ARCHITECTURE.md#linux) records the protocols and limits.

### X11 adapter verification

The experimental `internal/platform/linux` adapter uses XGB v1.3.1 already
pinned for the feasibility probe. Keep the probe's private-display guard
separate from product connections. Use the adapter only on local X11 and keep
Wayland capability decisions separate. Never interpret a selection owner or
client-supplied PID as proof of a copy writer.

Run `CGO_ENABLED=0 sh scripts/test-linux-x11-wsl.sh` in the isolated Linux lab.
For the adapter's desktop tests, set `PASTESLOT_X11_ADAPTER_ONLY=1` and
`PASTESLOT_X11_DESKTOP=xfce` or `plasma` for separate runs. The scripts
create an authenticated Xvfb server and private session directories. The
[verification record](LINUX_FEASIBILITY.md#task-63--x11-adapter-verification)
lists the results and unverified native cases.

For X11 selection changes, synchronize XFixes notifications before comparing
ownership generations. Same-window reacquisition can change the selection.
Keep target validation and input submission within the bounded server grab.
Use the verified Control keycode and release keys pressed by a failed input
sequence. Preserve ambiguous delivery in the result.

When integrating an optional TrayStatusSource, read its current status and
consume its changes alongside tray actions. The change channel retains the
latest status for slow consumers. Surface unavailable or failed states without
including clipboard or slot contents.

Scope X11 clipboard notifications to explicit paste and restoration.
Fence queued notifications before resubscribing. Retain a cancelled requestor
until its response and any INCR transfer finish. Fence events before reuse.
If the fence fails or the pool is exhausted, decline safely. Keep tray IDs
bounded and fence earlier events before recreating a destroyed icon.

### Wayland investigation

The [feasibility record](LINUX_FEASIBILITY.md#task-64--wayland-feasibility)
separates portal protocol evidence from compositor runtime validation.
Discover interface versions and actual grants, bind once per session, and
handle cancellation and session closure. Keep activation tokens transient.
A portal clipboard ownership change cannot authenticate a copy writer.
Keep the X11 session guard in place until a separately validated Wayland
integration exists. GOUI v0.8.2 requires XWayland for Linux UI on Wayland.
Use isolated sessions and synthetic data for the task 6.5 matrix.
