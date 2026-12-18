# PasteSlot Architecture

## 1. Design goals

- Keep slot/configuration and workflow logic independent of operating-system APIs.
- Reuse one GOUI popup and settings UI.
- Put global hotkeys, tray, clipboard, focus, copy/paste simulation, and startup integration behind narrow platform interfaces.
- Use local JSON and event-driven operation; avoid a server, database, clipboard monitor, and busy loops.
- Prefer simple boundaries that can be validated by the Windows proof of concept.

## 2. Capability evidence and constraints

The [official GOUI repository](https://github.com/golang-gui/goui) describes a native Go UI for Windows, macOS, and Linux, native rendering/text, clipboard operations, windows, menus/overlays, shortcuts/input, and an evolving `v0.x` API. The official feature list does **not** claim an OS-level global-hotkey registration service or a system-tray API. In-window shortcuts and commands are not equivalent to global shortcuts. Therefore, those responsibilities belong to platform adapters unless a specific official API is verified in code and covered by the POC.

### Phase 0 owner disposition and remaining evidence (2026-12-12)

The owner accepted Phase 0 as complete and authorized transition to Phase 1 with known functional evidence gaps. This disposition is a project decision, not evidence that every prototype behavior passed or that Windows product support is established. The recorded task 0.6 attempt safely refused before sending Ctrl+C when it could not safely preserve the existing clipboard; successful native save-flow cases remain unverified. POC item 7 (JSON restart persistence, invalid-edit recovery that preserves the source file, and multiline Unicode round-tripping) has no recorded acceptance evidence. Performance characterization is optional and does not gate the transition. See `docs/TASKS.md` for the evidence and owner-accepted limitations. Complete the persistence/recovery/Unicode checks in tasks 1.4, 1.7, and 4.1 as applicable. Complete task 3.5a before enabling selected-text capture in the Windows MVP. Platform support still requires target-OS acceptance evidence.

GOUI's published Linux memory figures are framework references, not PasteSlot requirements or predictions. Resource-use and latency characterization is optional; base any concrete performance claim on measurements of the relevant PasteSlot build and target environment. Pin GOUI and review upgrades.

## 3. Runtime shape

```text
                           ┌────────────────────────┐
                           │       GOUI UI          │
                           │ shared popup/settings  │
                           └───────────┬────────────┘
                                       │ typed app actions/state
┌──────────────────┐       ┌───────────▼────────────┐       ┌──────────────────┐
│ Platform adapter │◄─────►│     App coordinator   │◄─────►│ JSON repository  │
│ hotkey/tray/etc. │       │ workflows + validation│       │ local config     │
└──────────────────┘       └────────────────────────┘       └──────────────────┘
```

The app coordinator owns state transitions and workflow policy. UI callbacks send typed intents; UI does not call OS APIs or modify files directly. Adapter events are delivered to the coordinator/UI on the GOUI-supported UI thread. Confirm thread-affinity and window lifecycle APIs against the pinned GOUI version during POC; do not assume an unverified method.

## 4. Suggested source layout

```text
cmd/pasteslot/main_windows.go   # current Windows-only prototype entry point
internal/app/                 # lifecycle, coordinator, actions
internal/buildinfo/            # content-free executable version provenance
internal/config/              # schema, defaults, validation, migrations
internal/slots/               # slot model and use cases
internal/persistence/         # atomic JSON load/save and path selection
internal/platform/platform.go # interfaces and shared result types
internal/platform/windows/    # first adapter
internal/platform/darwin/     # later adapter
internal/platform/linux/      # later adapter; separate X11/Wayland capabilities
internal/ui/                  # GOUI app, shared popup, settings, tray-facing actions
```

Only the Windows-specific entry point currently exists; the other packages above are the planned shared layout. The current prototype's build and run commands are documented in `README.md`. Building or cross-compiling alone does not establish OS support.

Avoid package splitting beyond useful ownership boundaries. Keep OS build constraints in adapter packages and ensure unsupported platform builds fail clearly rather than silently selecting a stub that claims support.

## 5. Core model

`internal/config` defines the platform-independent version 1 JSON contract. Its `Config` contains `Version`, `Slots`, `Shortcuts`, and `Settings`. A `Slot` stores stable `ID`, editable `Name`, plain-text `Text`, and `QuickKey`. `Shortcuts` groups paste/save `Shortcut` values, each with portable modifier names and a symbolic key name; persisted values do not contain OS virtual-key codes. `Settings` stores overwrite confirmation, theme (`system`, `light`, or `dark`), and start-on-login preference. The JSON field names and a representative fragment are specified in `docs/SPEC.md`.

`config.Defaults()` returns schema version 1 with ten empty slots named `Slot 1` through `Slot 10`, IDs `slot-1` through `slot-10`, and quick keys `1` through `9`, then `0`. The default global shortcuts are Ctrl+Shift+V and Ctrl+Shift+C. Preferences default to overwrite confirmation enabled, dark theme, and start on login disabled. Existing configuration values are preserved.

This package currently supplies the model and defaults. Config path resolution, parsing, validation, migration, recovery, and persistence are separate Phase 1 tasks; do not infer that those behaviors exist from the model types.

## 6. Platform boundary

`internal/platform` defines optional, independently implemented capabilities. There is intentionally no composite adapter interface: an OS can provide shortcuts while lacking a tray, or provide foreground capture without offering selected-text capture. Potentially blocking calls receive a context, and event-driven inputs use channels.

```go
type Hotkeys interface { Register(context.Context, ShortcutBinding) error; Events() <-chan HotkeyEvent; Close() error }
type Tray interface { Start(context.Context, []TrayAction) (<-chan TrayEvent, error); Close() error }
type Startup interface { State(context.Context) (StartupState, error); SetEnabled(context.Context, bool) (StartupChange, error) }
type Foreground interface { Capture(context.Context) (TargetToken, error); Restore(context.Context, TargetToken) error }
type TextCapture interface { CaptureSelectedText(context.Context, TargetToken, CaptureOptions) (CaptureResult, error) }
type TextPaster interface { PasteText(context.Context, TargetToken, string) (PasteResult, error) }
```

These contracts are in `internal/platform/platform.go`; they are not a GOUI API or a claim that any adapter is implemented. In particular:

- Shortcut registration outcome is separate from later shortcut events. `platform.Failure` provides typed unsupported, permission-required/denied, conflict, cancellation, timeout, stale, clipboard-not-preservable, clipboard-owner-mismatch, and generic failure categories inspectable with `errors.Is`; its diagnostic string does not include supplied operation strings or text.
- Tray, startup, foreground capture/restoration, explicit text capture, and paste are separate capabilities. Startup state is queried from the operating system and is never inferred from the JSON preference. A returned startup change retains an opaque rollback snapshot so a later config-write failure can restore the prior OS value without exposing its command to shared code.
- Clipboard snapshot/restore semantics must account for ownership and delayed reads. Avoid guaranteeing restoration until tested.
- `TargetToken` is opaque to shared workflow code; the OS adapter owns its mapping and lifetime.
- `TextCapture` exposes non-empty `CaptureResult.Text` only for a fresh explicit copy. On error it never exposes clipboard text, but may report that copy input could have changed the clipboard. Freshness evidence and clipboard restoration limitations remain adapter-specific.
- `CaptureOptions.AllowClipboardReplacement` is one-operation consent, never a persisted preference. When false, unsupported clipboard formats fail before copy injection. When true, adapters still verify a fresh sequence and target-process owner, skip restoration, and return `ClipboardRestored: false` on success.
- `PasteResult` reports complete input submission, possible partial delivery,
  and clipboard state separately. An adapter reports text delivery when its
  platform can verify it. The Windows adapter reports input submission from
  `SendInput` and treats target insertion as unverified.
- Capabilities should expose unsupported operation explicitly for platforms where OS policy prevents it.

Prefer context cancellation, bounded waits, and explicit errors. Do not block the GOUI event thread while waiting on clipboard or native input operations.

## 7. Workflows

### Paste

1. Adapter emits paste-hotkey event.
2. Coordinator requests/captures foreground token and opens shared popup in paste mode.
3. User selects a non-empty slot; coordinator starts a paste operation and prevents duplicate triggers.
4. UI hides/closes according to proven GOUI window behavior; adapter restores target focus where supported and performs paste.
5. Report success/failure. Apply clipboard restoration only according to tested adapter semantics.

The Windows runner commits paste keyboard selections on GOUI key release while
the picker still has focus. It verifies the picker is hidden before dispatching
native work. The native adapter revalidates the target token and verifies
foreground and modifier state before sending input.

The Windows adapter chooses the output method before clipboard access. Eligible
single-line slots use a bounded batch of Unicode key-down and key-up pairs.
Notepad receives one character at a time with a 35 ms interval and a fresh
focus check before each character. Native trials found that unpaced input
and a 5 ms interval could alter text in Notepad. Other supported text uses Ctrl+V with a temporary Windows text payload. The
clipboard transaction copies all supported text representations and locale,
compares the post-close sequence and owner before sending and restoring, and
leaves newer clipboard writes intact. It refuses files, images, and other
unpreservable formats before replacing the clipboard. Partial submission
requires the user to check the target before retrying.

### Save selected text

1. Adapter emits save-hotkey event and captures target token.
2. Coordinator requests a copy and waits for a bounded, fresh clipboard result. If safe preservation preflight fails because unsupported formats are present, it requests per-operation user consent before any copy injection.
3. Cancel ends the workflow without copy or config mutation. Continue retries against the same valid foreground target, requires a fresh target-owned clipboard result, and reports that the prior clipboard was not restored.
4. On success, coordinator opens the same popup in save mode with captured text held in transient memory.
5. Selection updates the slot and persists the new config only after the write succeeds. Cancel drops transient text and changes nothing.
6. Never log the transient text.

The Windows adapter checks every format in the prior clipboard before offering preservation. Once it verifies a fresh copy from the target process, it reads the Unicode text representation even when the target also publishes other formats. Restoration still depends on the recorded sequence and owner.

## 8. JSON persistence

- Resolve the platform-specific user config directory using documented OS conventions; filenames and permissions are adapter/path concerns.
- Load with a strict schema/version check. Migrate known older versions explicitly; reject unknown future versions safely.
- Validate unique slot IDs, unique one-character ASCII alphanumeric quick keys (letters are case-insensitive), and non-conflicting shortcuts before activating a config. Unsupported quick-key values invalidate the config and follow the existing recovery behavior.
- Version 1 is the initial persisted schema. The shared loader accepts v1 and rejects unsupported versions; no legacy conversion is defined until an earlier persisted format exists. Loading is read-only, and callers replace active config only after the complete candidate validates.
- `internal/persistence.SaveConfig` validates the complete config, writes it to a restrictive same-directory temporary file, syncs and closes it, then replaces the destination; replacement atomicity follows the platform filesystem semantics. Failures preserve the previous destination and are returned without config text.
- Saves to the same path are serialized within the process. Cross-process locking is not provided; UI settings reload/edit conflict behavior should be explicit.
- MVP reads external JSON edits on next launch; no watcher is required.

## 9. UI composition

- One popup view receives a mode (`Paste` or `Save`), slots, selected index, and callbacks.
- Mode changes the title, explanatory text and selection action. Save mode also displays a bounded preview of the transient verified capture. Layout and keyboard behavior remain shared.
- Settings view edits slots, shortcuts, overwrite preference, and supported startup preference.
- The slot editor and save picker share an informational plain-text privacy notice. It does not inspect or restrict slot content.
- `internal/ui` supplies shared GOUI style sheets and presentation components. The Windows runner owns a separate, centered picker window during an active workflow. Window operations and focus changes run on the UI thread. Theme changes follow successful settings persistence; system mode resolves against GOUI system settings on rebuild.
- UI must use GOUI's documented declarative `ui` or widget APIs from the pinned version. Confirm popup/window lifecycle, focus control, key dispatch, and interaction with native adapter events in POC.
- Do not assume GOUI's ordinary window positioning or transparency APIs can create an always-on-top global popup with correct focus behavior until tested.

## 10. Platform rollout

### Windows first

Validate global shortcut registration, tray lifecycle, foreground capture/restore, clipboard write/read, explicit copy, synthesized paste, startup registration, packaging, and high-DPI behavior. Resource-use characterization is optional. Use the native Windows APIs through a small Go adapter or maintained Go bindings selected during POC. Avoid unsafe calls without lifetime/error handling.

The startup adapter uses `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` with the current executable path, quotes the command, rejects commands longer than the documented 260-character Run-key limit, and verifies each change by reading the value back. Settings and app status after a tray action describe the registry registration, not proof that Windows will launch PasteSlot at an exact time; Windows may delay Run-key applications. If the registered command targets another executable, surface the mismatch and require an explicit replace or remove action. Do not silently repair it during a read; allow removal even when the current executable path is too long to register.

The Phase 0 save prototype showed that the default shortcut can insert a literal character into the target. The observed failure is consistent with a key timing issue during simulated copy. Task 3.5a owns the fix and the remaining native acceptance checks. Keep the copy request inside the Windows adapter and revalidate foreground focus before injecting input after shortcut key release. Complete these checks before enabling selected-text capture in the Windows MVP.

### macOS

Implement a separate adapter after Windows workflow is stable. Verify global shortcut mechanism, status item, paste/copy input permission requirements, app identity/signing, and clipboard restoration. Report and request permissions only when needed.

The [macOS adapter](../internal/platform/darwin) uses Carbon hotkeys, an AppKit
status item and process-scoped activation, and Core Graphics input through a
Darwin cgo bridge. Its caller must run an AppKit main event loop and invoke
blocking adapter operations from a background goroutine. Close the adapter while
that loop is still running. The bridge queries Accessibility trust and input
posting access separately. Permission requests require an explicit user action.
The startup capability and product entry point remain unimplemented.

The adapter accepts only stable empty or single plain-text pasteboard snapshots.
It conditionally restores the previous value while the recorded change count
matches. The check and write are not atomic, and a delayed target may read after
the restoration delay. Cancellation after posting retains the bounded delay.
The adapter resolves Command-V using the active keyboard layout and rechecks
the mapping before posting. Missing or ambiguous mappings are rejected.
Posting an event reports ambiguous delivery. A pasteboard
change count cannot identify the writer, so selected-text capture fails before
requesting a copy, even with replacement consent. The [feasibility report](MACOS_FEASIBILITY.md)
records the remaining native verification. No macOS support is established.

### Linux

The initial investigation targets Linux x86-64 in an X11 session.
Task 6.2 exercised Xfce and KDE Plasma X11 on private Xvfb displays under WSL.
The [feasibility record](LINUX_FEASIBILITY.md) distinguishes those results from
native hardware, GOUI integration and product acceptance. GOUI's X11 rendering
does not establish XWayland compatibility.

The prototype uses XGB for [X11 passive key grabs](https://www.x.org/docs/X11/xlib.pdf)
and [XTEST](https://www.x.org/releases/current/doc/libXtst/xtestlib.pdf). It
discovers lock modifiers, waits for release and checks focus before input.
Window managers can affect focus restoration. A posted input event alone does
not prove paste delivery. Validate each application and layout before support.

[X11 clipboard selections](https://www.x.org/docs/ICCCM/icccm.pdf) are owned by
clients and transfers can be asynchronous.
A selection owner window alone does not establish the source process or prove
that a copy came from the target. Require fresh target-attributed evidence
before saving, and fail closed when attribution cannot be established. Bound
transfers and restore only when safe, reporting skipped restoration or ambiguous
delivery. Test concurrent ownership changes and delayed reads using synthetic
text.

The [X11 system tray protocol](https://specifications.freedesktop.org/systemtray/latest/)
worked with the tested Xfce panel and Plasma XEmbed proxy. A host may be absent
or disappear. Report that state and clean up. D-Bus
[StatusNotifierItem](https://specifications.freedesktop.org/status-notifier-item/latest/)
remains a candidate where an XEmbed host is unavailable.

Wayland remains a separate feasibility and support decision. Test [portal](https://flatpak.github.io/xdg-desktop-portal/docs/)
availability, user permission, compositor behavior, global shortcuts, focus
and input independently. XWayland rendering does not establish native Wayland
integration. Tasks 6.4 and 6.5 cover that investigation and any tested support
boundary.

## 11. Reliability and privacy

- Single-instance ownership prevents duplicate hotkey registration and tray icons.
- Startup registration state and errors are visible from settings/tray; unknown state is not shown as Off.
- The Windows executable acquires a session-scoped named mutex before initializing configuration or shared OS resources; duplicate launches show a content-free notice and exit. The guard is released after application shutdown and on startup failure.
- Cancellation never mutates slot data.
- Paste operations are serialized; popup repeats cannot launch concurrent clipboard writes.
- No background clipboard listener, telemetry, network request, or sensitive-content logging.
- Plain JSON is not encrypted. Make this clear in product docs.

### Experimental macOS distribution and startup

The macOS bundle metadata and assembly tool live in `packaging/macos`.
The Darwin adapter implements the startup contract through ServiceManagement on
macOS 13 or later, requiring the matching application bundle. The OS status
is authoritative. Native validation and product entry-point wiring remain open.

### Experimental X11 adapter

`internal/platform/linux` uses the existing XGB dependency on a local X11
display. It rejects Wayland and forwarded displays. One event loop handles
configured passive grabs, bounded active grabs for key release, focus
invalidation, XEmbed tray events and selection requests. Opaque target tokens
are invalidated when their windows are destroyed or evicted. A changed external
focus is never intentionally displaced.

Paste requires XTEST and an empty or reproducible UTF-8-only selection.
Transfers are limited to 64 KiB and timed out. The adapter checks ownership
under a short server grab before replacing the selection. It reoffers external
text when ownership remains unchanged, but reports restoration as incomplete
because the original owner and its lifetime cannot be restored. XTEST does not
confirm delivery. Capture fails before requesting copy because X11 cannot
authenticate the writer. Tray host loss is handled by redocking when a host
returns. The adapter has no startup capability or product entry point.
See the [verification record](LINUX_FEASIBILITY.md#task-63--x11-adapter-verification).

X11 paste tracks XFixes selection notifications with a local generation.
A property-event barrier drains earlier notifications before comparisons.
The final selection, target and keyboard checks and XTEST submission run
under a server grab. Restoration and shutdown compare ownership before
changing it. Server grabs do not establish copy attribution or delivery.

The optional platform TrayStatusSource exposes a content-free status snapshot
and a latest-state change channel. The X11 adapter reports host loss and
docking failures and retries transient docking failures with bounded delays.
A successful docking request is reported as available. Desktop embedding is
verified separately in the isolated lab. Coordinator integration remains open.

Clipboard notifications are scoped to explicit paste and restoration.
Unsubscription is followed by an event fence before the next operation.
A persistent fence window and a bounded requestor pool prevent per-paste XID
growth. Cancelled requestors remain quarantined until their responses finish
and a fence drains earlier events. An unresponsive owner can exhaust the pool.
Tray menus retain their window, and icon IDs are reused after a fence when the
host destroys or replaces the icon. A failed fence prevents unsafe reuse.

The owner closed task 6.3 with native hardware verification outstanding because
no Linux hardware is available. The closure does not establish Linux product
support. Native application and GOUI acceptance remain unverified.

### Wayland feasibility boundary

[Task 6.4](LINUX_FEASIBILITY.md#task-64--wayland-feasibility) records a
source-only investigation. GlobalShortcuts is a session-based, user-controlled
binding mechanism. RemoteDesktop with a granted keyboard device may permit
input, and its optional Clipboard integration requires a separate grant.
Neither input submission nor clipboard ownership identifies the intended
application or confirms delivery. XDG activation tokens are subject to
compositor policy and cannot provide a portable arbitrary-window restore.
Require independent target and copy-writer evidence before implementing
these operations. Report unsupported and denied capabilities explicitly.

GOUI v0.8.2 uses X11 through XWayland in a Wayland session. The experimental
X11 adapter rejects that session. Native Wayland rendering, XWayland window
lifecycle, tray hosting and portal routing each need separate validation.
Task 6.5 owns the tested support decision.
