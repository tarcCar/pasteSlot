# PasteSlot Implementation Tasks

Tasks are ordered by dependency. Each implementation task should include focused tests for its logic; the project owner can decide when to run the broader verification suite. Do not mark a platform supported based on compilation alone.

## Phase 0 — Verify GOUI and Windows feasibility

- [x] 0.1 Pin a GOUI release and record the repository URL, version, Go version requirement, runtime libraries, and relevant API docs in the project notes.
- [x] 0.2 Build a minimal GOUI window and shared list-based popup on Windows; verify popup show/hide, keyboard focus, key events, click handling, and thread rules.
- [x] 0.3 Prototype Windows global shortcut registration and conflict reporting behind a small adapter; verify unregister on shutdown and configurable bindings.

  Windows verification (2026-12-11): default and alternate paste/save shortcuts opened their matching popups; a second instance reported conflicts for the default shortcuts; closing an owner released its shortcuts for a fresh instance; with only the alternate-binding instance active, the old default paste shortcut did not open PasteSlot and the alternate paste shortcut did. Alternate bindings are configured at launch, so changing them requires restarting the prototype.
- [x] 0.4 Prototype tray icon/menu independently of GOUI; verify one icon per process and clean shutdown.

  Windows verification (2026-12-11): The user confirmed manual validation of one icon per process, tray menu activation and the sample action, two concurrent instances, and icon removal on quit. Windows version/build and exact observed steps were not supplied.
- [x] 0.5 Prototype target capture, clipboard snapshot/write, focus restoration, and paste into Notepad, a browser text field, and a terminal. Record elevated-app limitations and clipboard restoration results.

  Windows verification (2026-12-11): The user confirmed completing manual validation for the requested Notepad, browser text field, terminal, clipboard restoration, and elevated-target cases. Per-case outcomes, Windows version/build, and exact steps were not supplied.
- [x] 0.6 Implement the Windows explicit selected-text capture prototype using a copy request and freshness/timeout detection. The user owner-closed this implementation task after PR #11 merged.
  Windows prototype implementation (2026-12-12): explicit Ctrl+C capture waits for a clipboard listener update with a three-second deadline, rejects unchanged sequence numbers and clipboard owners outside the selected target process, and restores the prior Unicode text/empty clipboard state after a successful capture. Fake-based tests cover freshness, timeout, ownership, cleanup, restoration and save/overwrite/cancel state. `go test -count=1 ./...`, `$env:CGO_ENABLED=0; go build -trimpath -o "$env:TEMP\pasteslot-0.6.exe" ./cmd/pasteslot`, changed-file `gofmt -d`, and `git diff --check` passed on Windows/amd64. Manual attempts (Windows 10.0.26300 x64, Go 1.26.5): with selected synthetic Notepad text, PasteSlot reported that the clipboard could not be safely preserved and stopped before sending Ctrl+C; the clipboard was not changed. The clipboard formats were not inspected. Successful Notepad/browser/terminal capture, timeout with no selection, actual clipboard restoration, Escape, and overwrite confirmation remain unverified. The user closed task 0.6 after PR #11 merged; this checkbox does not assert native end-to-end acceptance or platform support.
- [x] 0.6a Record the native Windows save prototype results and defer the remaining acceptance work to task 3.5a.

  Owner deferral (2026-12-12): Continue with task 0.7a. The shortcut defect, Windows Terminal run, and independent readback of saved text remain tracked under 3.5a.

  Adapter update in the 0.6a worktree build: the save flow snapshots the prior empty clipboard or standard Unicode, ANSI, OEM, and locale formats. It checks the update sequence and owner under the same clipboard lock used for the Unicode read and restoration.

  Verified on Windows x64 build 10.0.26300, Go 1.26.5: `go test -count=1 ./...` and `$env:CGO_ENABLED='0'; go build -trimpath -ldflags='-s -w -H=windowsgui' -o bin/pasteslot-0.6a.exe ./cmd/pasteslot` passed. A separate Win32 smoke attempt stopped during private window station setup with access denied, before any clipboard operation. The affected clipboard format IDs from the original Notepad refusal are unknown.

  Native snapshot check on the same Windows build: Win32 enumerated clipboard formats 13, 16, 1, and 7 (Unicode, locale, ANSI, and OEM text). A temporary test tool called the real adapter snapshot on that format set and passed without writing to the clipboard or recording text. PasteSlot and Notepad opened, but an unrelated Windows Security prompt blocked desktop input before any save shortcut was sent.

  Desktop verification (2026-12-12): Windows 10.0.26300 x64, Notepad 11.2609.11.0, Edge 159.0.4402.55, and the local 0.6a GUI build from base `654fa34` plus the adapter changes (SHA-256 `f9bd503d202606cc1e218c87012f82acb4afaE38b1dcf786d4060a6f5bdecd29`). Keyboard input used Windows computer use on synthetic text only.

  - Default `Ctrl+Shift+C` in Notepad reported a copy timeout and replaced the selected fixture with a literal keypress. Undo restored the buffer. An independent clipboard check confirmed the prior synthetic text and sequence were unchanged. Ordinary Ctrl+C updated the clipboard. `Ctrl+F9` succeeded once (fresh Save menu and prior text restored) and on a retry reproduced the buffer edit and timeout. This is consistent with modifier timing during injected Ctrl+C; the runs did not isolate the exact key event ordering.
  - `Alt+F9` opened Save for selected text in both Notepad and a local Edge textarea. The browser empty-slot save and both overwrite choices reported the expected result, and the previous synthetic clipboard text matched after capture. Escape closed Save in Notepad, and attempting to replace a slot through the manual menu afterward reported cancellation, confirming the pending selection had cleared. The stored byte values were not independently read back.
  - `Alt+F9` with no selection in Notepad timed out without opening Save or modifying the buffer. A separate test with a synthetic HTML format and text already on the clipboard refused capture before copy, preserving the format, fixture value, and clipboard sequence.
  - The clipboard fixture helper expired before restoring the original clipboard at test cleanup. The final check found the synthetic fixture.
- [x] 0.7 Owner-close the resource/latency measurement work at the user's direction. Technical measurement acceptance remains tracked by 0.7a.
  Owner closure (2026-12-12): The user requested closing this task without the full measurements. Verified only the Windows/amd64 build (Go 1.26.5), visible prototype window, processor model (Intel Core i7-14650HX), 24 logical processors, and executable size (6,643,200 bytes). Idle/private memory, popup-visible memory, process-tree/helper memory, p95 hotkey-to-popup latency, idle CPU, and installed RAM were not measured. This checkbox records owner status; it does not claim resource or latency acceptance.
- [x] 0.7a Complete task 0.7 performance acceptance: measure idle/private memory, popup-visible memory, process-tree memory if helpers exist, p95 shortcut-to-popup latency, idle CPU, and executable size; record CPU model, installed RAM, OS/build, architecture, Go version, build flags, sampling method, and results against SPEC.md targets.
- [ ] 0.8 Decide GOUI/adapter feasibility. If a required behavior fails or targets are missed, record evidence and revise SPEC/ARCHITECTURE before proceeding.
  Gate: assess the remaining Phase 0 requirements, including 0.7a measurements and the JSON proof of concept in SPEC §7, then record the feasibility decision before beginning Phase 1. The remaining native save checks are deferred to 3.5a.

## Phase 1 — Shared core and configuration

- [ ] 1.1 Create Go module, package layout, pinned GOUI dependency, build metadata, and Windows-only initial entry point.
- [ ] 1.2 Define slot, settings, shortcut, and versioned config types with stable IDs and documented defaults.
- [ ] 1.3 Implement config path resolution for Windows and first-run defaults.
- [ ] 1.4 Implement JSON load, strict validation, known-version migration, and invalid-file recovery behavior.
- [ ] 1.5 Implement atomic serialized JSON writes and error reporting.
- [ ] 1.6 Implement slot use cases: create/update, quick-key uniqueness, empty-slot handling, and overwrite policy.
- [ ] 1.7 Add unit tests for defaults, malformed/unknown config, Unicode/multiline strings, duplicate keys/IDs, migrations, and write failures.

## Phase 2 — App coordination and UI

- [ ] 2.1 Define typed app actions/events and a coordinator that owns popup mode, selection, transient captured text, and operation status.
- [ ] 2.2 Define narrow platform capability interfaces and result/error types based on POC evidence; include unsupported and permission/conflict states.
- [ ] 2.3 Implement the shared GOUI popup in paste/save modes using APIs from the pinned version.
- [ ] 2.4 Implement click, quick-key, arrow/Enter, Escape, empty-slot, and visible focus behavior.
- [ ] 2.5 Implement settings UI for slot names/text/keys, paste/save shortcuts, overwrite confirmation, and platform-supported startup behavior.
- [ ] 2.6 Verify all UI updates from platform events happen through GOUI-supported thread dispatch; avoid blocking UI callbacks.
- [ ] 2.7 Add UI/coordinator tests for mode changes, cancellation, duplicate action suppression, and successful selection.

## Phase 3 — Windows MVP integration

- [ ] 3.1 Implement single-instance lifecycle and Windows platform adapter.
- [ ] 3.2 Register configured paste/save hotkeys; show conflicts and recover when user changes bindings.
- [ ] 3.3 Implement tray icon/menu with Settings, applicable popup action, startup toggle if supported, and Quit.
- [ ] 3.4 Implement foreground token capture/restore, clipboard handling, and text paste; preserve clipboard only with proven safe behavior.
- [ ] 3.5 Implement explicit copy capture with freshness/timeout handling; never save stale clipboard data as new selection.
- [ ] 3.5a Fix the Windows Save shortcut before enabling selected-text capture in the MVP. Verify release of the triggering keys and recheck target focus before sending Ctrl+C. Retest the default and alternate bindings for unintended target edits. Verify exact saved text and clipboard restoration in Notepad, a browser text field, and Windows Terminal, including the no-selection, Escape, and overwrite cases from 0.6a.
- [ ] 3.6 Wire the paste workflow end-to-end: hotkey → shared popup → selection → return focus → paste.
- [ ] 3.7 Wire the save workflow end-to-end: hotkey → explicit copy → shared popup → selection → durable save.
- [ ] 3.8 Add startup behavior only if it can be enabled/disabled and observed accurately.
- [ ] 3.9 Handle errors in settings/tray without logging slot or clipboard contents.
- [ ] 3.10 Run SPEC acceptance criteria on a clean Windows profile; document unsupported target applications and privilege cases.

## Phase 4 — Hardening and release

- [ ] 4.1 Test restart persistence, corrupt-file recovery, interrupted writes, repeated hotkey activation, and clean quit.
- [ ] 4.2 Measure resource/latency acceptance targets with a reproducible method and publish results.
- [ ] 4.3 Package Windows app with icon/version metadata and clear install/uninstall behavior.
- [ ] 4.4 Document JSON format, config path, shortcut defaults, privacy, plain-text storage, permissions, and known limitations.
- [ ] 4.5 Review pinned GOUI/API use and license notices before release.

## Phase 5 — macOS

- [ ] 5.1 Research and prototype global shortcut, status item, target focus, clipboard, and paste behavior on supported macOS versions.
- [ ] 5.2 Implement macOS adapter and permission-state reporting.
- [ ] 5.3 Verify app bundle identity, signing/notarization path, startup behavior, and installation UX.
- [ ] 5.4 Run platform acceptance criteria and document permission/target-app limits before declaring support.

## Phase 6 — Linux

- [ ] 6.1 Define initial Linux scope (X11 first or another explicit target) and required runtime libraries.
- [ ] 6.2 Prototype global hotkeys, tray, clipboard, focus, and paste on representative desktops.
- [ ] 6.3 Implement and verify X11 adapter if feasibility passes.
- [ ] 6.4 Separately investigate Wayland portals/compositor policy for shortcuts, focus, and input simulation.
- [ ] 6.5 Only declare Wayland support for tested combinations with documented capability limits.

## Definition of done

- Relevant tests pass and behavior has been exercised on the target OS.
- Errors, unsupported capabilities, and permission states are visible and recoverable.
- No slot or clipboard content is logged or collected automatically.
- Documentation and measured performance match actual shipped behavior.
