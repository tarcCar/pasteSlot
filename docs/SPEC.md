# PasteSlot Product Specification

## 1. Purpose

PasteSlot is a small, local-first desktop utility for saving user-defined text in permanent clipboard slots and pasting a chosen slot with a keyboard shortcut. It runs in the background, exposes a system tray menu, and uses one shared UI for its paste and save-to-slot popups.

The product prioritizes reliable focus/paste behavior, keyboard use, low idle resource use, and simple local data. It is not a clipboard-history recorder: text is captured only after an explicit user action.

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

### Save selected text to a slot

1. User selects text in another application and presses the configured save shortcut (initial default `Ctrl+Shift+C`).
2. The adapter requests a copy using the platform's supported mechanism, captures the resulting text, and opens the same popup in save mode.
3. User selects a slot. Empty slots are saved directly; replacing a populated slot follows the configured overwrite-confirmation preference.
4. Escape cancels without changing a slot. A failed copy reports a clear message and does not save stale clipboard text as if it were newly selected.

Selected-text capture is best-effort: operating systems generally expose clipboard contents, not arbitrary selections. The implementation must validate that the copy action produced a fresh value before offering it for saving.

## 4. Functional requirements

### Slots and persistence

- Support a documented initial set of ten quick slots (`1`–`9`, `0`), with stable IDs, editable names, text, and configurable quick keys. The data model should not make ten a permanent architectural limit.
- Persist slots and settings locally in one versioned JSON configuration file. Use atomic replacement (temporary file, flush/close, rename where supported) to reduce corruption risk.
- Provide sensible defaults on first run. Create the data directory with user-only permissions where supported.
- Validate schema, duplicate IDs, invalid/duplicate shortcuts, and malformed JSON. On invalid external edits, retain the last valid in-memory configuration, notify the user, and preserve the invalid file for recovery rather than overwriting it.
- Save edits from the UI immediately or with an explicit save action; the selected behavior must be consistent and visible.
- Support direct JSON editing. Reload changes on app restart for MVP. Live file watching is deferred unless implemented with robust atomic-write and conflict behavior.
- Support empty slots and multiline Unicode text. Do not truncate persisted text silently.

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
- Tray and settings actions must reflect actual platform capability; unsupported actions are disabled with an explanation.

### Privacy and security

- No automatic clipboard history, network requests, telemetry, or background collection.
- Store only slot data and preferences in the app config. Do not log slot text or clipboard contents.
- Make clear that slots are plain text in a local JSON file and are not encrypted in the MVP.

## 5. Non-functional requirements

- Event-driven idle behavior; no busy polling for keyboard input or clipboard changes.
- Memory is measured, not promised from framework marketing. Initial Windows targets: idle background process set at or below 30 MiB private working memory; popup-visible at or below 50 MiB. Report measurement method and include helper processes, if any. GOUI's official Linux reference reports a minimal app at 58.8 MiB RSS / 28.6 MiB PSS, so the Windows target is a hypothesis to test, not an assumed outcome.
- From shortcut event to visible popup: p95 no more than 100 ms on the reference Windows machine. Measure cold and warm cases separately.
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
- Manual resource and latency measurements in the proof of concept and acceptance run.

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
8. Measure idle and popup-visible memory, popup latency, idle CPU, and executable size on a named reference machine/build. Compare measurements against targets in §5; revise targets or architecture from evidence.

**Technical acceptance gate:** the proof-of-concept criteria above remain the evidence required to claim that the corresponding behavior is verified or to claim Windows product support. A project owner may explicitly accept known gaps and begin Phase 1, but that disposition does not convert missing evidence into passing results or waive the later feature-specific acceptance requirements. Record the accepted gaps and retain them in the relevant implementation and release tasks.

**Windows save deferral (2026-12-12).** Phase 0 records the save prototype results. Task 3.5a tracks the shortcut defect and remaining native save checks during Windows MVP integration. Complete 3.5a before enabling selected-text capture in the Windows MVP.
**Owner disposition (2026-12-12): Phase 0 complete and accepted for transition to Phase 1, with known evidence gaps.** This is an explicit project decision to proceed under accepted risk; it is not a statement that every proof-of-concept criterion passed. Successful native save-flow cases remain unverified, POC item 7 (JSON restart persistence, invalid-edit recovery, and multiline Unicode) has no recorded acceptance evidence, and background-idle memory remains unmeasured. The prototype's popup-memory and warm-latency results miss their initial hypotheses. The remaining persistence checks are assigned to tasks 1.4, 1.7, and 4.1; the native save checks remain gated by task 3.5a. See `docs/TASKS.md` for evidence and limits. This disposition does not establish Windows product support or a general Windows clipboard failure.

**Windows prototype performance evidence (2026-12-12).** The measured GOUI v0.8.2 prototype on Windows 11 Home build 26300 averaged 38.747 MiB private working set while idle with its main window visible, and 67.744 MiB with the popup visible; its warm hotkey-to-GOUI-visible-state p95 was 164.973 ms. The popup and latency results miss the initial ≤50 MiB popup and ≤100 ms warm p95 hypotheses. The idle sample is a visible-window baseline and does not establish background-idle memory against the ≤30 MiB hypothesis. Full provenance and samples are recorded in `docs/TASKS.md` task 0.7a and `docs/measurements/2026-12-12-windows-latency-samples.csv`. These performance hypotheses were not met or revised; the owner accepted the measured misses and unmeasured background-idle state as Phase 0 transition risks. This result covers the measured prototype/build only and does not establish resource use or latency for an MVP or release.

## 8. Acceptance criteria

- A clean install creates defaults and starts without network access.
- User can edit a slot, restart the app, and paste the same Unicode/multiline text.
- Global shortcuts can be changed; conflicts and registration failures are visible and recoverable.
- Paste popup offers click and keyboard selection; cancel causes no clipboard or target-app changes.
- Successful paste reaches the prior target in the tested supported cases; clipboard preservation behavior is verified and documented.
- Save popup only writes text freshly captured by the explicit save flow; cancel and failed capture leave slots unchanged.
- Overwrite preference is honored.
- Tray can open settings and quit cleanly; startup toggle matches the OS capability and actual state.
- Invalid JSON does not replace active valid state or get silently overwritten.
- No clipboard text appears in logs; no network traffic or automatic clipboard-history capture occurs.
- Resource/latency results and platform limitations are recorded; no claim of cross-platform support until each target's acceptance run passes.

## 9. Risks and decisions

- Global shortcut registration, tray, focus restoration, and synthetic paste are OS capabilities, not established GOUI features. Keep them behind native adapters and validate each individually.
- macOS may require Accessibility permissions for input simulation. Linux Wayland may restrict global shortcuts, focus manipulation, and injected input; X11 and Wayland must not be treated as equivalent.
- Clipboard ownership and delayed rendering differ by OS. Define restoration behavior after the Windows prototype and test against applications that read clipboard asynchronously.
- GOUI is evolving. Pin the version, record the tested commit/release, and upgrade only with migration review.
- Low memory is a measured goal. GOUI's published measurements are Linux references and do not guarantee PasteSlot's runtime memory on Windows/macOS.
