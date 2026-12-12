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
- [ ] 0.6a Complete the remaining native acceptance checks for task 0.6: successful capture in Notepad, a browser text field, and a terminal; timeout with no selection; actual clipboard restoration; Escape cancellation; and overwrite confirmation. Record observed limits; do not claim support from fake tests alone.
- [x] 0.7 Owner-close the resource/latency measurement work at the user's direction. Technical measurement acceptance remains tracked by 0.7a.
  Owner closure (2026-12-12): The user requested closing this task without the full measurements. Verified only the Windows/amd64 build (Go 1.26.5), visible prototype window, processor model (Intel Core i7-14650HX), 24 logical processors, and executable size (6,643,200 bytes). Idle/private memory, popup-visible memory, process-tree/helper memory, p95 hotkey-to-popup latency, idle CPU, and installed RAM were not measured. This checkbox records owner status; it does not claim resource or latency acceptance.
- [ ] 0.7a Complete and record Windows prototype resource and shortcut latency measurements against SPEC.md targets. The measurement set is nearly complete; the background-idle memory comparison remains open because the recorded idle sample used a visible main window.

  Windows measurement (2026-12-12): ASUS ROG Strix G16 G615JMR, Intel Core i7-14650HX, 24 logical processors, 33,943,138,304 bytes installed RAM, Windows 11 Home 10.0.26300 build 26300 x64, Go 1.26.5 `windows/amd64`, PowerShell 7.7.0. Source commit `430b25a07273554dfe3d37229a6bb3dac4b5bd67`. The regular measured executable was built with `CGO_ENABLED=0; go build -trimpath -ldflags='-s -w -H=windowsgui' -o pasteslot-0.7a.exe ./cmd/pasteslot`; size 6,643,200 bytes, SHA-256 `BDF96596E040E39AD72CA918DC1898AFC15479AC8F2F51F8AE47324833520B73`.

  Memory used Windows performance counters at one-second intervals after a 60-second warm-up. The five-minute idle sample (300 samples) was taken while the main window was visible; private bytes averaged 74.285 MiB (peak 74.355), private working set averaged 38.747 MiB (peak 38.961), and total working set averaged 75.730 MiB (peak 78.039). Treat these as a visible-window idle baseline; they do not establish background-idle memory against the SPEC §5 target. Popup visible: 30 samples over 30 seconds; private bytes averaged 114.494 MiB (peak 114.496), private working set averaged 67.744 MiB (peak 67.746), and total working set averaged 115.100 MiB (peak 115.102). `Win32_Process` snapshots before/after observed no child processes, so the measured process-tree total was the PasteSlot process alone.

  Idle CPU was measured separately after a 60-second warm-up for 300 one-second samples with the main window visible: 0.2002% average and 4.6310% peak of one logical processor, or 0.0083% average and 0.1930% peak normalized across 24 logical processors. The process was idle, and the values exclude system-wide CPU.

  Shortcut latency used a temporary timestamp-only diagnostic build. Go's monotonic `time.Now` timestamp began when the registered hotkey event reached the app event channel and ended when `MenuButton.Open` returned after `PopoverMenu.Visible()` became true in pinned GOUI v0.8.2. Ten first-popup samples after process starts: p50 258.113 ms, p95 274.018 ms. Thirty-two warm samples: p50 159.179 ms, p95 164.973 ms. Percentiles use nearest rank (`ceil(p*n)`). Raw nanosecond samples are in [`docs/measurements/2026-12-12-windows-latency-samples.csv`](measurements/2026-12-12-windows-latency-samples.csv). This endpoint measures GOUI logical visibility, not the first presented display frame; render/presentation delay was not measured. Popup private working set (67.744 MiB vs ≤50 MiB) and warm p95 (164.973 ms vs ≤100 ms) miss the initial hypotheses. The visible-window idle baseline is 38.747 MiB; background-idle memory has not been measured, so no background-target conclusion is recorded. No target was revised from this single prototype run. The Windows performance gate remains not passed; task 0.7a remains open pending a representative background-idle memory sample, and task 0.8 must record the feasibility disposition before Phase 1.
- [ ] 0.8 Decide GOUI/adapter feasibility. If a required behavior fails or targets are missed, record evidence and revise SPEC/ARCHITECTURE before proceeding.
  Current assessment (2026-12-12): HOLD; the available evidence does not establish that Phase 1 is feasible. The 0.6 attempt safely refused before Ctrl+C in the tested clipboard state. Successful native save-flow behavior remains under 0.6a; performance acceptance remains under 0.7a. POC item 7 (JSON restart persistence, invalid-edit recovery, and multiline Unicode) is unverified in this checkout. The 0.5 user-confirmed checks lack per-case details, so no outcomes are inferred.
  Gate: keep 0.8 open and do not begin Phase 1 until tasks 0.6a and 0.7a have verified evidence, POC item 7 persistence/recovery/Unicode checks are recorded, and feasibility is reassessed against the current SPEC targets (or requirements/targets are explicitly revised from evidence).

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
