# PasteSlot Product Specification

## 1. Purpose

PasteSlot is a small, local-first desktop utility for saving user-defined text in permanent clipboard slots and pasting a chosen slot with a keyboard shortcut. It runs in the background, exposes a system tray menu, and uses one shared UI for its paste and save-to-slot popups.

The product prioritizes reliable focus/paste behavior, keyboard use, and simple local data. Efficient resource use is a nice-to-have. It is not a clipboard-history recorder: text is captured only after an explicit user action.

## 2. Initial platform and stack

- Language: Go.
- Shared interface: GOUI, pinned to a reviewed release because public APIs are `v0.x` and may change.
- Persistence: versioned JSON using Go's `encoding/json`, stored in the user's application data directory.
- Platform integration: small OS-specific adapters for global shortcuts, tray, clipboard, focus handling, and synthesized paste/copy where permitted.
- First supported target: Windows. macOS and Linux follow after the shared core and adapter contract are proven.
- No server, account, telemetry, network dependency, or clipboard polling.

GOUI's official repository documents a native Go UI, Windows/macOS/Linux desktop targets, native rendering and text, clipboard support, and no embedded browser. It also explicitly says its public APIs are evolving. Its documented feature list does not establish a built-in global-hotkey registrar or system-tray API. Treat those as platform integration requirements until demonstrated otherwise. See [GOUI repository](https://github.com/golang-gui/goui) and [GOUI feature/platform documentation](https://golang-gui.github.io/).

## 3. Users and key workflow

Users keep reusable strings such as email addresses, commands, templates, and prompts in named slots. They can edit slots in the settings UI or edit the JSON file while PasteSlot is closed.

### Paste a slot

1. User presses the configured global paste shortcut (initial default `Ctrl+Shift+V`).
2. PasteSlot records the foreground target as supported by the platform adapter and displays the shared slot popup.
3. User selects a slot by click, configured quick key, arrows plus Enter, or Escape to cancel.
4. PasteSlot closes the popup, returns focus to the prior target when the OS permits, and pastes the slot text.
5. Clipboard preservation/restoration follows the adapter's documented and tested behavior; failure must not silently lose the user's prior clipboard contents.

On Windows, PasteSlot sends short single-line slots to the target as Unicode
keyboard input. It uses this route for valid text of up to 4,096 UTF-16 code
units with no control characters or line separators. PasteSlot leaves the
clipboard untouched on that route. Keyboard selection commits when Enter or
the quick key is released.

Longer slots and text with tabs, line breaks, or other control characters use
clipboard paste. PasteSlot preserves empty and standard text clipboards,
including Unicode, ANSI, OEM text and locale, while it can verify clipboard
ownership and sequence. Windows paste text uses CRLF line endings while saved
text keeps its original line endings. Other clipboard formats cause a visible
refusal before any write or input. Windows paste rejects embedded NUL and
invalid UTF-8. Input submission is reported separately from delivery because
Windows does not acknowledge insertion into the destination field.

### Save selected text to a slot

1. User selects text in another application and presses the configured save shortcut (initial default `Ctrl+Shift+C`).
2. The adapter requests a copy using the platform's supported mechanism, captures the resulting text, and opens the same popup in save mode.
3. User selects a slot. Empty slots are saved directly; replacing a populated slot follows the configured overwrite-confirmation preference.
4. Escape cancels without changing a slot. A failed copy reports a clear message and does not save stale clipboard text as if it were newly selected.

Selected-text capture is best-effort: operating systems generally expose clipboard contents, not arbitrary selections. The implementation must validate that the copy action produced a fresh value before offering it for saving.

The experimental macOS adapter cannot establish the writer of a pasteboard
change. It reports selected-text capture as unsupported before issuing a copy,
including when replacement consent is supplied. macOS product support remains
subject to native validation and a verified capture strategy.

On Windows, PasteSlot preserves an empty clipboard or a Unicode-text-only clipboard when it can verify ownership and sequence state. If other formats prevent safe preservation, it stops before requesting Ctrl+C and asks for one-time confirmation. Cancel makes no copy request and changes no slot. Continue allows PasteSlot to request a fresh target-owned Unicode copy without restoring the previous clipboard; the UI must state that limitation and must not claim restoration. This consent is per operation and is never saved as a preference. Save remains disabled in the normal build until the integrated Windows acceptance checks pass; the `pasteslot_save_acceptance` build tag is reserved for that acceptance run.

## 4. Functional requirements

### Slots and persistence

- Support a documented initial set of ten quick slots (`1`–`9`, `0`), with stable IDs, editable names, text, and configurable quick keys. A quick key is exactly one ASCII letter (`A`–`Z`, case-insensitive) or digit (`0`–`9`); other values are invalid configuration and are preserved for recovery by the existing invalid-file behavior. The data model should not make ten a permanent architectural limit.
- Version 1 uses a top-level `version`, `slots`, `shortcuts`, and `settings` object. Each slot has `id`, `name`, `text`, and `quick_key`; shortcut chords have portable `modifiers` and symbolic `key` fields. Modifier names are lowercase and ordered `ctrl`, `alt`, `shift`, `meta`; they are not OS key codes.
- First-run defaults are ten empty slots named `Slot 1` through `Slot 10`, with stable IDs `slot-1` through `slot-10` and quick keys `1` through `9`, then `0`. The paste and save shortcuts default to Ctrl+Shift+V and Ctrl+Shift+C. Settings default to overwrite confirmation on, dark theme, and start on login off. Theme values are `system`, `light`, or `dark`. Existing saved preferences remain unchanged.
- Persist slots and settings locally in one versioned JSON configuration file. Use atomic replacement (temporary file, flush/close, rename where supported) to reduce corruption risk.
- Provide sensible defaults on first run. Create the data directory with user-only permissions where supported.
- Validate schema, duplicate IDs, invalid/duplicate shortcuts, and malformed JSON. On invalid external edits, retain the last valid in-memory configuration, notify the user, and preserve the invalid file for recovery rather than overwriting it.
- Save edits from the UI immediately or with an explicit save action; the selected behavior must be consistent and visible.
- Support direct JSON editing. Reload changes on app restart for MVP. Live file watching is deferred unless implemented with robust atomic-write and conflict behavior.
- Support empty slots and multiline Unicode text. Do not truncate persisted text silently.

The following abbreviated JSON shows the version 1 field names and the first default slot; a complete first-run configuration contains all ten defaults listed above. Slot text is plain text in the local file and is not encrypted.

```json
{
  "version": 1,
  "slots": [{"id": "slot-1", "name": "Slot 1", "text": "", "quick_key": "1"}],
  "shortcuts": {
    "paste": {"modifiers": ["ctrl", "shift"], "key": "V"},
    "save": {"modifiers": ["ctrl", "shift"], "key": "C"}
  },
  "settings": {
    "confirm_overwrite": true,
    "theme": "dark",
    "start_on_login": false
  }
}
```

### Shortcuts and popup

- Provide configurable global shortcuts for opening paste mode and save-to-slot mode. Show registration conflicts or permission/platform failures in settings and tray status.
- Quick keys, arrow navigation, Enter, and Escape work while the popup is active. Quick-key behavior is configurable per slot and collision-validated.
- Use a single popup component with explicit `paste` and `save` modes and appropriate title/instructions.
- Allow mouse selection and keyboard-only operation. Include clear empty-slot states and safe handling for an empty slot (no paste, explain why).
- Cancel reliably on Escape and when the popup loses its intended interaction context, according to the platform adapter behavior.
- Popup position should be predictable. Centering is the initial default; pointer/active-window positioning can be added only if GOUI/platform support is proven.

### Tray and settings

- Tray menu provides Open Settings, show/hide or open popup as appropriate, Start on Login toggle where supported, and Quit.
- Settings permit editing slot name/text/key, shortcuts, overwrite confirmation, theme where supported, and startup behavior where supported.
- The centered picker uses a compact window with keyboard selection, visible quick-key badges and scrolling. Save mode previews up to 120 Unicode characters from the verified capture while retaining the full text for saving. Search is outside the MVP.
- Settings group Slots, Shortcuts and Preferences. Changes apply after a successful save. System appearance follows GOUI system settings when selected.
- Tray and settings actions must reflect actual platform capability; unsupported actions are disabled with an explanation.
- On Windows, Start on Login manages a product-owned value in the current user's `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` key. Settings and app status shown after a tray action are based on the value read from Windows, not only the JSON preference. Windows may delay starting Run-key applications after sign-in; registration does not guarantee an exact launch time. If the executable is moved or the registered command points elsewhere, surface that mismatch and require an explicit repair or removal.

### Privacy and security

- No automatic clipboard history, network requests, telemetry, or background collection.
- Store only slot data and preferences in the app config. Do not log slot text or clipboard contents.
- Make clear that slots are plain text in a local JSON file and are not encrypted in the MVP.
- Show an informational warning above the Settings slot editor and in the save-mode popup advising against storing passwords, API keys, tokens, or confidential information. Do not inspect or block slot contents.

## 5. Non-functional requirements

- Event-driven idle behavior; no busy polling for keyboard input or clipboard changes.
- **Nice to have, not an acceptance requirement:** characterize idle and popup-visible memory use and shortcut-to-popup latency when useful for optimization. Historical Windows reference points were ≤30 MiB private working memory while idle, ≤50 MiB while the popup is visible, and ≤100 ms warm shortcut-to-popup p95. These values are optional goals; missing or exceeding them does not block implementation, feature acceptance, or release. GOUI's Linux measurements are framework references only and do not predict PasteSlot usage.
- No lost or stale slot content after normal shutdown/restart. A failed write must be surfaced.
- Keyboard behavior, popup, slots, JSON, and core business rules share one codebase. Platform adapter implementations may differ.
- Accessibility: visible focus, readable labels, and keyboard operation for all primary tasks.

## 6. Scope

### MVP

- Windows-first single-instance background app.
- Ten default slots with names/text/quick keys; edit through settings and JSON.
- Configurable paste and save global shortcuts, with conflict feedback.
- Shared paste/save popup, mouse and keyboard selection.
- Save explicitly selected text to a slot; overwrite confirmation setting.
- Paste selected slot into the previously focused application.
- Windows system tray and Quit/Settings actions.
- Versioned local JSON, validation, safe writes, and recovery behavior.
- Optional resource and latency characterization; it does not gate the proof of concept or acceptance run.

### Later

- macOS adapter, including required permission prompts and signing/distribution checks.
- Linux X11 adapter, then a separate Wayland feasibility/support decision.
- Live config reload, import/export, direct per-slot global shortcuts, search, groups, variables, encryption, and application profiles.
- Installer, auto-update, and polished release packaging.

## 7. Proof of concept (required before full implementation)

Build a disposable Windows prototype using a pinned GOUI release and minimal native adapter code. It must prove:

1. A background process can register and unregister a configurable global shortcut without polling.
2. The shortcut opens a GOUI popup and the same popup can render both paste and save modes.
3. Selection by click, quick key, arrows/Enter, and Escape behaves as specified.
4. The previously focused application receives the chosen text after popup dismissal, across at least Notepad, a browser text field, and a terminal. Record failures and limits (including elevated targets).
5. Saving selected text via an explicit copy operation works, with stale clipboard detection and overwrite/cancel behavior.
6. A system tray icon/menu can be implemented without assuming GOUI owns this capability.
7. JSON survives restart, invalid edits do not destroy last valid state, and slot text supports multiline Unicode.
8. (Optional characterization) Measure idle and popup-visible memory, popup latency, idle CPU, or executable size on a named reference machine/build when useful. These measurements do not gate feasibility or product acceptance.

**Technical acceptance gate:** functional proof-of-concept criteria 1–7 remain the evidence required to claim that the corresponding behavior is verified or to claim Windows product support. Optional performance characterization in item 8 is not a gate. A project owner may explicitly accept known functional gaps and begin Phase 1, but that disposition does not convert missing evidence into passing results or waive later feature-specific acceptance requirements. Record accepted functional gaps and retain them in the relevant implementation and release tasks.

**Windows save deferral (2026-12-12).** Phase 0 records the save prototype results. Task 3.5a tracks the shortcut defect and remaining native save checks during Windows MVP integration. Complete 3.5a before enabling selected-text capture in the Windows MVP.
**Owner disposition (2026-12-12): Phase 0 complete and accepted for transition to Phase 1, with known functional evidence gaps.** This is an explicit project decision to proceed under accepted risk; it is not a statement that every functional proof-of-concept criterion passed. Successful native save-flow cases and POC item 7 (JSON restart persistence, invalid-edit recovery, and multiline Unicode) have no recorded acceptance evidence. Performance measurements are optional characterization and do not gate the transition. The remaining persistence checks are assigned to tasks 1.4, 1.7, and 4.1; the native save checks remain gated by task 3.5a. See `docs/TASKS.md` for evidence and limits. This disposition does not establish Windows product support or a general Windows clipboard failure.

**Optional Windows prototype characterization (2026-12-12).** Historical measurements for the GOUI v0.8.2 prototype on Windows 11 Home build 26300 are recorded in `docs/TASKS.md` task 0.7a and `docs/measurements/2026-12-12-windows-latency-samples.csv`. They describe that prototype/build only; no performance threshold is an acceptance criterion, and these measurements do not establish resource use or latency for an MVP or release.

## 8. Acceptance criteria

- A clean install creates defaults and starts without network access.
- User can edit a slot, restart the app, and paste the same Unicode/multiline text.
- Global shortcuts can be changed; conflicts and registration failures are visible and recoverable.
- Paste popup offers click and keyboard selection; cancel causes no clipboard or target-app changes.
- Successful paste reaches the prior target in the tested supported cases; clipboard preservation behavior is verified and documented.
- Save popup only writes text freshly captured by the explicit save flow; cancel and failed capture leave slots unchanged.
- Unsupported Windows clipboard formats cause a pre-copy confirmation; declining leaves the clipboard and slots unchanged, while continuing requires fresh target ownership and reports that clipboard restoration was skipped.
- Overwrite preference is honored.
- Tray can open settings and quit cleanly; startup toggle matches the OS capability and actual state.
- Invalid JSON does not replace active valid state or get silently overwritten.
- No clipboard text appears in logs; no network traffic or automatic clipboard-history capture occurs.
- Platform limitations are documented; no claim of cross-platform support until each target's acceptance run passes.

## 9. Risks and decisions

- Global shortcut registration, tray, focus restoration, and synthetic paste are OS capabilities, not established GOUI features. Keep them behind native adapters and validate each individually.
- macOS may require Accessibility permissions for input simulation. Linux Wayland may restrict global shortcuts, focus manipulation, and injected input; X11 and Wayland must not be treated as equivalent.
- Clipboard ownership and delayed rendering differ by OS. Define restoration behavior after the Windows prototype and test against applications that read clipboard asynchronously.
- GOUI is evolving. Pin the version, record the tested commit/release, and upgrade only with migration review.
- Resource-use characterization is optional. Any concrete resource-use claim should be based on measurements of the relevant PasteSlot build and target environment.

### Experimental macOS login registration

The candidate macOS distribution uses a stable application bundle identifier
and the macOS 13 or later ServiceManagement login service. Registration is
explicit and subject to OS approval. Packaging and startup have not been
validated on macOS. Product support remains subject to task 5.4.

### Linux investigation scope

The initial candidate is Linux x86-64 on a native X11 session. Xfce and KDE
Plasma X11 sessions are candidates for prototype testing where available.
The prototype must establish shortcut, tray, focus, clipboard and paste
behavior before an X11 adapter is considered verified. Selected-text capture
requires fresh target-attributed evidence and must fail closed when the source
cannot be established. No Linux desktop is supported by this scope decision.
XWayland and native Wayland require separate validation of compositor policy,
permissions, shortcuts, focus and input. See [the architecture](ARCHITECTURE.md#linux).

### Experimental Linux X11 capability boundary

The X11 adapter is experimental and has no product entry point. It supports
configured shortcuts and XEmbed tray actions in the tested isolated Xfce and
Plasma sessions. Paste requires an empty clipboard or a bounded reproducible
UTF-8 selection. External owners cannot be restored. Previous text may be
reoffered while the adapter runs, with incomplete restoration reported.
Input submission leaves delivery unconfirmed. Selected-text capture is
unsupported until the copy writer can be independently verified. Wayland,
XWayland and full native Linux product acceptance remain unverified.

The owner closed task 6.3 on 2026-12-17 with native hardware verification
outstanding because no Linux hardware is available. This closure does not
establish Linux or Wayland product support.

### Wayland investigation boundary

The [Wayland feasibility record](LINUX_FEASIBILITY.md#task-64--wayland-feasibility)
compares portal and compositor capabilities. Shortcut bindings and input
permission are controlled by the desktop and user. Focus restoration, clipboard
preservation and copy attribution remain unverified. GOUI requires XWayland
on Wayland sessions. No native Wayland or XWayland product support is declared.
Task 6.5 requires evidence for each tested combination and its limits.
