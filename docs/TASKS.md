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
- [x] 0.6a Complete or explicitly disposition the remaining native acceptance checks for task 0.6: successful capture in Notepad, a browser text field, and a terminal; timeout with no selection; actual clipboard restoration; Escape cancellation; and overwrite confirmation. Record observed limits; do not claim support from fake tests alone.
  Owner acceptance (2026-12-12): Phase 0 is closed with the remaining native cases accepted as known gaps, not as passed checks. The prior attempt safely refused before Ctrl+C in the tested clipboard state; the successful native cases remain without recorded evidence. Task 3.5a remains required before selected-text capture is enabled in the Windows MVP.
- [x] 0.7 Owner-close the optional resource/latency characterization work at the user's direction.
  Owner closure (2026-12-12): The user requested closing this optional characterization task without the full measurements. Verified only the Windows/amd64 build (Go 1.26.5), visible prototype window, processor model (Intel Core i7-14650HX), 24 logical processors, and executable size (6,643,200 bytes). Idle/private memory, popup-visible memory, process-tree/helper memory, p95 hotkey-to-popup latency, idle CPU, and installed RAM were not measured. No resource or latency acceptance is required.
- [x] 0.7a Optional characterization: record Windows prototype resource use and shortcut latency for reference. This is not a phase, product, or release acceptance requirement.

  Windows measurement (2026-12-12): ASUS ROG Strix G16 G615JMR, Intel Core i7-14650HX, 24 logical processors, 33,943,138,304 bytes installed RAM, Windows 11 Home 10.0.26300 build 26300 x64, Go 1.26.5 `windows/amd64`, PowerShell 7.7.0. Source commit `430b25a07273554dfe3d37229a6bb3dac4b5bd67`. The regular measured executable was built with `CGO_ENABLED=0; go build -trimpath -ldflags='-s -w -H=windowsgui' -o pasteslot-0.7a.exe ./cmd/pasteslot`; size 6,643,200 bytes, SHA-256 `BDF96596E040E39AD72CA918DC1898AFC15479AC8F2F51F8AE47324833520B73`.

  Memory used Windows performance counters at one-second intervals after a 60-second warm-up. The five-minute idle sample (300 samples) was taken while the main window was visible; private bytes averaged 74.285 MiB (peak 74.355), private working set averaged 38.747 MiB (peak 38.961), and total working set averaged 75.730 MiB (peak 78.039). These are optional visible-window characterization results, not acceptance thresholds. Popup visible: 30 samples over 30 seconds; private bytes averaged 114.494 MiB (peak 114.496), private working set averaged 67.744 MiB (peak 67.746), and total working set averaged 115.100 MiB (peak 115.102). `Win32_Process` snapshots before/after observed no child processes, so the measured process-tree total was the PasteSlot process alone.

  Idle CPU was measured separately after a 60-second warm-up for 300 one-second samples with the main window visible: 0.2002% average and 4.6310% peak of one logical processor, or 0.0083% average and 0.1930% peak normalized across 24 logical processors. The process was idle, and the values exclude system-wide CPU.

  Shortcut latency used a temporary timestamp-only diagnostic build. Go's monotonic `time.Now` timestamp began when the registered hotkey event reached the app event channel and ended when `MenuButton.Open` returned after `PopoverMenu.Visible()` became true in pinned GOUI v0.8.2. Ten first-popup samples after process starts: p50 258.113 ms, p95 274.018 ms. Thirty-two warm samples: p50 159.179 ms, p95 164.973 ms. Percentiles use nearest rank (`ceil(p*n)`). Raw nanosecond samples are in [`docs/measurements/2026-12-12-windows-latency-samples.csv`](measurements/2026-12-12-windows-latency-samples.csv). This endpoint measures GOUI logical visibility, not the first presented display frame; render/presentation delay was not measured. Popup private working set averaged 67.744 MiB; warm p95 was 164.973 ms. The visible-window idle private working set averaged 38.747 MiB; background-idle memory was not measured. These historical observations are optional characterization only: no performance threshold was adopted, and these values or missing samples do not gate a phase, feature, or release.
- [x] 0.8 Record the GOUI/Windows feasibility disposition and owner decision on Phase 0 completion.
  Owner disposition (2026-12-12): Phase 0 is complete and accepted as a project decision, and Phase 1 may begin with the remaining functional evidence gaps recorded here. This acceptance does not claim that every proof-of-concept criterion passed. Successful native save-flow cases and POC item 7 (JSON restart persistence, invalid-edit recovery, and multiline Unicode) remain unverified. Performance characterization is optional and is not a gate. The 0.5 user-confirmed checks still lack per-case details. Do not claim Windows product support from this disposition. Complete task 3.5a before enabling selected-text capture; complete the persistence/recovery/Unicode tests in tasks 1.4, 1.7, and 4.1 as applicable.

## Phase 1 — Shared core and configuration

- [x] 1.1 Create Go module, package layout, pinned GOUI dependency, build metadata, and Windows-only initial entry point. Completed in merged PR #16.
- [x] 1.2 Define slot, settings, shortcut, and versioned config types with stable IDs and documented defaults. Implemented in `internal/config`; schema version 1 and defaults are documented in `docs/SPEC.md` and `docs/ARCHITECTURE.md`. Merged in PR #17.
- [x] 1.3 Implement config path resolution for Windows and first-run defaults. Merged in PR #18. Windows/amd64 verification (Go 1.26.5): `go test ./internal/persistence ./internal/config` and the `CGO_ENABLED=0` Windows build passed; changed-file `gofmt -d` and `git diff --check` passed. Defaults remain in memory; JSON loading and durable writes are tasks 1.4 and 1.5. No ACL or Windows support claim is made.
- [x] 1.4 Implement JSON load, strict validation, known-version migration, and invalid-file recovery behavior; verify that invalid edits preserve the source file and last valid state. Merged in PR #19. Version 1 is the first persisted schema; the loader rejects unsupported versions without inventing a legacy conversion. Invalid files remain unchanged, and failed reloads retain the active config. Verification passed: `go test -count=1 ./...`; Windows/amd64 CGO-disabled build; changed-file `gofmt -d`; and `git diff --check`.
- [x] 1.5 Implement atomic serialized JSON writes and error reporting. `SaveConfig` validates before writing, serializes same-path saves within the process, writes and syncs a same-directory temporary file, then replaces the destination and cleans up on failure. Focused tests cover round-trip/replacement, invalid input, injected write/sync/close/rename failures, cleanup, and concurrent saves. Verification passed: `go test -count=1 ./internal/config ./internal/persistence`; `go test -count=1 ./...`; Windows/amd64 CGO-disabled build; changed-file `gofmt -d`; and `git diff --check`. Replacement atomicity follows platform filesystem semantics; no cross-process locking is provided.
- [x] 1.6 Implement slot use cases: create/update, quick-key uniqueness, empty-slot handling, and overwrite policy. `internal/slots` provides pure operations with stable generated IDs, immutable config results, case-insensitive quick-key collision checks, empty-slot paste rejection, and confirmation-gated replacement. Verification passed: `go test ./internal/slots ./internal/config ./internal/persistence -count=1`; changed-file `gofmt -d`; and `git diff --check`. No UI, persistence, clipboard, or platform integration is included.
- [x] 1.7 Add unit tests for defaults, malformed/unknown config, Unicode/multiline round-tripping, duplicate keys/IDs, version handling, and write failures. Coverage is in `internal/config/config_test.go`, `internal/config/decode_test.go`, `internal/persistence/load_test.go`, and `internal/persistence/save_test.go`; serialized duplicate slot IDs and quick keys are explicitly rejected at the decode boundary. Version 1 is the initial persisted schema, so unsupported older/future versions are rejected rather than migrated. File save/load round-tripping and invalid-file recovery provide the persistence/recovery evidence relevant to deferred POC item 7; this does not claim native Windows acceptance or complete task 4.1. Verification on Windows/amd64 (Go 1.26.5): `go test -count=1 ./internal/config ./internal/persistence`, `go test -count=1 ./...`, CGO-disabled Windows build, changed-file `gofmt -d`, and `git diff --check` passed.

## Phase 2 — App coordination and UI

- [x] 2.1 Define typed app actions/events and a coordinator that owns popup mode, selection, transient captured text, and operation status. `internal/app` provides typed actions/results, explicit paste/save phases, content-free status/error codes, defensive configuration snapshots, and paste/save effects with operation IDs; completion must match the active effect before a save candidate is installed. Tests cover capture failure, cancellation, empty/missing slots, overwrite confirmation, duplicate/stale/invalid transitions, immutable config candidates, and content-free status. Verification passed: `go test ./internal/app -count=1`; `go test ./internal/app ./internal/slots ./internal/config -count=1`; `go test ./... -count=1`; `go list -deps ./internal/app` showed no GOUI or Windows platform dependency; `gofmt -d` on changed Go files; and `git diff --check`. No UI or native integration is included.
- [x] 2.2 Define narrow platform capability interfaces and result/error types based on POC evidence; include unsupported and permission/conflict states. `internal/platform` defines independent hotkey, tray, foreground, explicit capture, and paste contracts; typed content-free failures distinguish unsupported, permission, conflict, cancellation, timeout, stale data, and ordinary failure. Capture results are fresh-only and paste results preserve delivery versus clipboard-restoration outcomes. Verification passed: `go test -count=1 ./internal/platform`, `go test -count=1 ./...`, `go list -deps ./internal/platform` (only standard library and `internal/config` dependencies), Windows/amd64 CGO-disabled build, changed-file `gofmt -d`, and `git diff --check`. These are shared contracts only; no platform adapter or OS support claim is established.
- [x] 2.3 Implement the shared GOUI popup in paste/save modes using APIs from the pinned version. `internal/ui.Popup` builds a shared slot list with mode-specific headings and stable-ID click callbacks; slot text is not displayed. Verification: `go test ./internal/ui -count=1`, `go test ./... -count=1`, app dependency inspection, changed-file gofmt, and `git diff --check` passed. Native rendering/lifecycle, coordinator wiring, and platform integration remain outside this task; UI-thread dispatch and coordinator integration/testing are tracked in tasks 2.6 and 2.7.
- [x] 2.4 Implement click, quick-key, arrow/Enter, Escape, empty-slot, and visible focus behavior. The shared popup keeps click selection, binds configured single-letter/digit quick keys and Up/Down/Enter/Escape within its focused subtree, marks the active row, disables empty paste slots with a content-free explanation, and keeps empty save slots selectable. Config validation accepts only one ASCII letter or digit per quick key; duplicate direct-view bindings are omitted defensively. Verification passed: `go test ./internal/ui -count=1`, `go test ./... -count=1`, `go list -deps ./internal/ui` (no platform adapter dependency), `gofmt -d internal/ui/popup.go internal/ui/popup_test.go`, and `git diff --check`. The quick-key domain correction was verified with focused config/UI/persistence tests after review finding F-01. Native visual/focus behavior was not manually checked; task 2.6 UI-thread dispatch and 2.7 coordinator integration/tests remain open.
- [x] 2.5 Implement settings UI for slot names/text/keys, paste/save shortcuts, overwrite confirmation, and platform-supported startup behavior. `internal/ui.Settings` provides a shared declarative form with multiline slot text, quick keys, portable paste/save chord inputs, overwrite toggle, and a content-free status area. `SettingsSession` holds defensive active/draft configs, validates before calling the owner-supplied persistence callback, and advances active state only after callback success; cancellation, invalid input, and failed writes preserve active data. Start on login is visibly unavailable because no platform startup capability exists yet; a stored preference does not claim OS behavior. Verification passed: `go test ./internal/ui ./internal/config ./internal/persistence -count=1`, `go test ./... -count=1`, `go list -deps ./internal/ui` (no `pasteslot/internal/platform` adapter dependency), changed-file `gofmt`, and `git diff --check`. Native layout, coordinator integration, UI-thread event dispatch, theme editing, and startup behavior remain outside this task or assigned to later work; Windows support is not claimed.
- [x] 2.6 Verify all UI updates from platform events happen through GOUI-supported thread dispatch; avoid blocking UI callbacks. The Windows prototype posts hotkey events and menu-close cleanup with `ui.App.Post`; selected-text capture and paste run through a shared asynchronous helper that posts completions with `ui.App.Post`. The regression test blocks fake work, verifies the initiating callback returns, and verifies completion does not run until the queued UI callback is invoked (success and failure). Verified against pinned GOUI v0.8.2 `ui.App.Post` documentation/source. `go test -count=1 ./cmd/pasteslot`, `go test -count=1 ./...`, changed-file `gofmt -d`, and `git diff --check` passed on Windows/amd64. Native responsiveness and rendering were not manually checked; this does not claim Windows product support.
- [x] 2.7 Add UI/coordinator tests for mode changes, cancellation, duplicate action suppression, and successful selection. Added callback-to-coordinator tests for stable-ID paste/save selection and Escape cancellation, plus explicit coordinator mode-switch and duplicate-selection effect assertions. Merged in PR #29. Verified with `go test -count=1 ./internal/app ./internal/ui`, `go test -count=1 ./...`, `gofmt -d internal/app/coordinator_test.go internal/ui/popup_test.go`, and `git diff --check`.

## Phase 3 — Windows MVP integration

- [x] 3.1 Implement single-instance lifecycle and Windows platform adapter. A Windows-session named mutex is acquired before configuration loading or shortcut/UI startup; a duplicate launch receives a visible, content-free notice and starts no competing resources. Ownership is released on normal exit and startup failure. Windows-target tests cover duplicate detection/reacquisition and lifecycle cleanup. This establishes the process-ownership boundary only; it does not claim full Windows product support or complete the capability workflows in tasks 3.2–3.10.
- [x] 3.2 Register configured paste/save hotkeys; show conflicts and recover when user changes bindings. Windows startup now registers the validated persisted shortcuts (or first-run defaults) independently and reports per-action conflict/unavailable status. The in-window settings form saves through an asynchronous adapter/config transaction: it stages both bindings, persists only after registration, restores prior registrations after conflicts or write failures, supports chord swaps through a temporary registration, and reports failed rollback without claiming the old pair is active. Invalid configuration leaves its source file untouched and disables settings writes until it is repaired. Verification passed on Windows/amd64: `go test -count=1 ./internal/platform/windows ./internal/ui ./cmd/pasteslot`, `go test -count=1 ./...`, CGO-disabled Windows build, changed-file `gofmt -d`, and `git diff --check`. In-app native shortcut editing/conflict recovery was not manually exercised; this task does not establish Windows product support, and task 3.5a remains required before enabling selected-text capture. Merged in PR #31.
- [x] 3.3 Implement tray icon/menu with Settings, applicable popup action, startup toggle if supported, and Quit. The Windows native tray emits typed Settings, Open paste popup, and Quit actions; the app dispatches UI changes through GOUI `App.Post`, shows a content-free notice if tray startup fails, and closes the tray before hotkeys and single-instance ownership. Save capture remains unavailable pending task 3.5a; no startup toggle is shown because Windows startup integration is deferred to 3.8. Verification on Windows/amd64: focused `go test -count=1 ./cmd/pasteslot ./internal/platform/windows ./internal/platform ./internal/ui`, full `go test -count=1 ./...`, CGO-disabled Windows/amd64 build, changed-file `gofmt -d`, and `git diff --check` passed. Native tray interaction was not manually exercised; this does not establish Windows product support. Merged in PR #32.
- [x] 3.4 Implement foreground token capture/restore, clipboard handling, and text paste; preserve clipboard only with proven safe behavior. The Windows hotkey adapter emits random process-local target tokens backed by a bounded registry and a unique per-window instance marker; token resolution checks the marker plus process/thread identity so recycled HWNDs are rejected. Marker setup can fail with permission denied under Windows UIPI, in which case capture fails closed; markers are removed on final token eviction and adapter shutdown when the marker still matches. Shared foreground and text-paster contracts report content-free failures and separate definite, ambiguous, and restored outcomes. Paste snapshots only an empty or Unicode-text-only clipboard, restores only while its sequence and owner still match the temporary paste data, and leaves newer clipboard contents untouched. Fake-based tests cover token validation/staleness, same-HWND replacement, permission denial, marker cleanup, cancellation, operation ordering, failures, SendInput prefixes 0–3 and key-release cleanup, ambiguous-delivery UI guidance, and clipboard changes. Verification on Windows/amd64: `go test -count=1 ./internal/platform/windows ./internal/platform`, `go test -count=1 ./cmd/pasteslot ./internal/platform/windows ./internal/platform ./internal/ui`, `go test -count=1 ./...`, `$env:CGO_ENABLED=0; go build -trimpath -o "$env:TEMP\pasteslot-3.4.exe" ./cmd/pasteslot`, changed-file `gofmt -d`, and `git diff --check` passed. Native focus/paste and clipboard restoration were not manually exercised; this does not establish Windows support. Task 3.5a remains required before selected-text capture is enabled.
- [x] 3.5 Implement explicit copy capture with freshness/timeout handling; never save stale clipboard data as new selection. The Windows adapter implements `platform.TextCapture` with opaque foreground tokens, fresh clipboard sequence and target-owner checks, cancellable event-driven waiting, and content-free failures. Restoration now verifies that the clipboard sequence and target-process owner still match while holding the clipboard open; newer or unverifiable state is left untouched and reported as not restored. Fake tests cover freshness, timeout/cancellation, cleanup, and concurrent writes during snapshot/restoration. Verification passed: `go test -count=1 ./internal/platform/windows ./internal/platform`; `go test -count=1 ./...`; Windows CGO-disabled build; changed-file `gofmt -d`; and `git diff --check`. Implementation merged in PRs #34 and #35. Native selected-text capture remains unverified; task 3.5a is still required before enabling capture in the MVP.
- [x] 3.5a Fix the Windows Save shortcut before enabling selected-text capture in the MVP. PR #36 is merged. The adapter carries the exact registered save chord with its target token, releases the trigger and configured modifier keys, rechecks that the original target remains foreground, then sends Ctrl+C; release/focus failures stop before copy injection. Automated coverage verifies default/alternate bindings, ordering, focus changes, release failures, key release, and partial SendInput cleanup. Verification passed on Windows/amd64: `go test -count=1 ./internal/platform/windows ./internal/platform`, `go test -count=1 ./...`, CGO-disabled Windows build, changed-file `gofmt -d`, and `git diff --check`. **Owner closure (2026-12-14):** at the user's direction after PR #36 merged, this task is closed with the native acceptance gaps accepted, not passed. The default/alternate shortcuts and exact capture/restoration, no-selection, Escape, and overwrite cases in Notepad, a browser field, and Windows Terminal were not manually verified. This closure does not establish Windows product support or enable the save workflow; continue to keep it disabled until integrated acceptance is completed.
- [x] 3.6 Wire the paste workflow end-to-end: hotkey → shared popup → selection → return focus → paste. PR #37 merged (2026-12-14). The Windows runner uses validated configured slots and the shared coordinator/popup, dispatches paste through the Windows adapter asynchronously, and handles tray/hotkey targets. Focused tests, `go test -count=1 ./...`, CGO-disabled Windows build, gofmt, and `git diff --check` passed. **Owner closure (2026-12-14):** at the user's direction after PR #37 merged, this task is closed with the native paste acceptance gap accepted, not passed. In the recorded Notepad trial, the shortcut opened the picker and Escape returned focus to the unchanged target, but selecting configured slot 1 did not insert text; the cause was not established. Native failure/clipboard behavior checks also remain incomplete. This closure does not establish Windows product support.
- [x] 3.7 Wire the save workflow end-to-end: hotkey → explicit copy → shared popup → selection → durable save. Commit `3fd0fa3710ac44f3ab2897330ea7796b0de1718e` connects fresh explicit capture, one-time clipboard-replacement consent, the shared save/overwrite UI, coordinator operation IDs, and durable JSON writes. Normal Windows builds keep save disabled; `-tags=pasteslot_save_acceptance` is only for the native acceptance build. Automated verification on Windows/amd64 passed: `go test -count=1 ./cmd/pasteslot ./internal/app ./internal/ui ./internal/platform/windows ./internal/platform ./internal/persistence`, `go test -count=1 ./...`, `go test -count=1 -tags=pasteslot_save_acceptance ./...`, `go build ./...`, `go build -tags=pasteslot_save_acceptance ./...`, `$env:CGO_ENABLED='0'; go build -trimpath -o "$env:TEMP\pasteslot-3.7.exe" ./cmd/pasteslot`, changed-file `gofmt -d`, and `git diff --check HEAD^ HEAD`. **Owner closure (2026-12-14, at the user's direction):** closed with native acceptance gaps accepted, not passed. The documented Notepad retest saved the exact selection to a temporary config and confirmed it after restart. Initial Notepad/Sublime attempts showed that canceling the clipboard replacement prompt did not copy; continuing initially failed. A Sublime follow-up failed the required target-owner check (`clipboard owner PID 0`) after changing the clipboard, and restoration was not verified. Native overwrite, clipboard restoration, other target applications and shortcuts, and related acceptance cases in tasks 3.5a and 3.6 remain unverified. This closure does not establish Windows product support; the normal build remains gated.
- [x] 3.8 Add startup behavior only if it can be enabled/disabled and observed accurately. The Windows startup adapter manages a product-owned value in the per-user `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` key, quotes and verifies the current executable command, rejects values beyond the documented 260-character limit, and reports mismatched entries for explicit replacement or removal. Settings and the tray action use registry-observed state; startup preference persistence follows verified OS changes and rolls back the registration if the config write fails. Fake-backed tests cover state, transitions, path length, failure, rollback, and UI/tray wiring.

  Verification on Windows/amd64 (Go 1.26.5): `go test -count=1 ./internal/platform/windows ./internal/platform ./internal/ui ./cmd/pasteslot`, `go test -count=1 ./...`, `go test -count=1 -tags=pasteslot_save_acceptance ./...`, `go build ./...`, `go build -tags=pasteslot_save_acceptance ./...`, `$env:CGO_ENABLED='0'; go build -trimpath -o "$env:TEMP\pasteslot-3.8.exe" ./cmd/pasteslot`, `$env:CGO_ENABLED='0'; go build -tags=pasteslot_save_acceptance -trimpath -o "$env:TEMP\pasteslot-3.8-acceptance.exe" ./cmd/pasteslot`, changed-file `gofmt -d`, and `git diff --check` passed. Native Run-key and fresh-sign-in behavior were not manually exercised; this does not establish Windows product support. Windows may delay Run-key apps after sign-in, and moving the executable can leave a mismatched entry that must be explicitly removed or repaired.
- [x] 3.9 Handle errors in settings/tray without logging slot or clipboard contents. The tray Start on Login path now fails closed when configuration loading failed, so it does not mutate Windows startup state or save in-memory defaults over the invalid recovery file; the status directs the user to repair the file and restart. Settings and tray status messages use fixed, content-free diagnostics, and failures do not claim an unverified startup state. Fake-based tests cover invalid-file preservation and zero side effects, normal observed startup toggles, read/write/verification/rollback failures, partial rollback guidance for known and unknown startup state, tray startup and target-capture errors, and sensitive-marker exclusion. Tray Start on Login and shared Open Paste refusal/failure statuses set before requesting the existing main window to show. Table-driven tests cover the pending-toggle, active-workflow, Settings-visible, missing-target, and already-active refusals; they verify fixed messages, status-before-show ordering, one show request, and no operation start. Native minimized-window behavior was not manually exercised. Verification on Windows/amd64 (Go 1.26.5): `go test -count=1 ./cmd/pasteslot ./internal/ui`, `go test -count=1 ./...`, `$env:CGO_ENABLED='0'; go build -trimpath -o "$env:TEMP\pasteslot-3.9-review-fix-3.exe" ./cmd/pasteslot`, changed-file `gofmt -d`, and `git diff --check` passed. This does not establish Windows product support.
- [x] 3.10 Run SPEC acceptance criteria on a clean Windows profile; document unsupported target applications and privilege cases. **Owner closure (2026-12-16):** the owner accepted the remaining native acceptance gaps and directed work to proceed to 4.1. The clean-profile and target/privilege checks were not established as passing on this baseline. Notepad, browser, terminal, elevated targets, clipboard restoration, and native tray/quit behavior retain evidence gaps. Separate uncommitted 3.10 work is not included here. No Windows product support is claimed and the normal save gate remains disabled.

## Phase 4 — Hardening and release

- [x] 4.1 Test restart persistence, corrupt-file recovery, interrupted writes, repeated hotkey activation, and clean quit. On Windows/amd64 with Go 1.26.5, subprocess tests saved and reloaded synthetic multiline Unicode data, and an abrupt exit during a partial temporary-file write left the prior configuration intact. Corrupt reload preserved both the active configuration and invalid source; restoring the backup reloaded successfully. Tests also cover short/zero-progress writes, repeated popup opens across workflow phases, fake Windows hotkey delivery and buffer saturation, and tray/hotkey/instance cleanup order and error propagation. Passed: go test -count=1 ./internal/persistence; go test -count=1 ./internal/app ./internal/platform/windows ./cmd/pasteslot; go test -count=1 ./...; go test -count=1 -tags=pasteslot_save_acceptance ./...; CGO_ENABLED=0 go build -trimpath -o "$env:TEMP\pasteslot-4.1.exe" ./cmd/pasteslot. Native physical hotkeys and tray quit were not manually tested. The interruption test covers a process exit before rename, not power loss. No Windows product support is claimed.
- [x] 4.2 (Optional) Characterize resource use or latency when useful for optimization; no measurement or threshold is required for acceptance or release. Windows/amd64 executable sizes were measured for development and release-style builds to inform packaging. The [measurement report](measurements/2026-12-16-windows-executable-size.md) records the source revision, method, environment and limits. Runtime resource use and latency were not measured.
- [x] 4.3 Package Windows app with icon/version metadata and clear install/uninstall behavior. The Windows/amd64 portable ZIP contains the normal GUI executable and per-user install/removal instructions. The executable embeds an original icon and matching file/product versions; the build checks PE resources and refuses to overwrite an existing archive. Verification on Windows/amd64 passed: ./packaging/windows/generate-resource.ps1 (reproducible resource hash), ./packaging/windows/test.ps1 (archive contents, provenance, version, invalid version, existing archive and failed-build cleanup), go test -count=1 ./..., go test -count=1 -tags=pasteslot_save_acceptance ./..., go build ./..., go build -tags=pasteslot_save_acceptance ./..., changed-file gofmt -d, and git diff --check. Explorer display and native install/startup/removal were not manually exercised. Native Windows acceptance remains incomplete and the normal build keeps selected-text saving disabled.
- [x] 4.4 Document JSON format, config path, shortcut defaults, privacy, plain-text storage, permissions, and known limitations. The [user guide](USER_GUIDE.md) covers the version 1 schema and defaults, safe editing and recovery, Windows shortcuts and startup, plaintext access, and native acceptance limits. The README links the guide. On Windows/amd64, `go test -count=1 ./internal/config ./internal/persistence`, `go test -count=1 ./...`, and `go test -count=1 -tags=pasteslot_save_acceptance ./...` passed. The guide’s JSON example passed `config.DecodeJSON` and matched `config.Defaults()` in a temporary focused test; relative Markdown links and `git diff --check` passed. Native acceptance was not repeated and Windows product support is not claimed.
- [x] 4.5 Review pinned GOUI/API use and license notices before release. The GOUI v0.8.2 API and thread-affinity review is recorded in [CodeGuide](CodeGuide.md). The Windows amd64 portable ZIP now includes notices for the linked modules and Go runtime, checked against the dependency graph during packaging. On Windows/amd64 with Go 1.26.5, `./packaging/windows/generate-notices.ps1 -Check`, `./packaging/windows/test.ps1`, `go test -count=1 ./...`, `go test -count=1 -tags=pasteslot_save_acceptance ./...`, `go build ./...`, `go build -tags=pasteslot_save_acceptance ./...`, and `git diff --check` passed. Native acceptance was not repeated and Windows product support is not claimed.

## Phase 5 — macOS

- [x] 5.1 Research and prototype global shortcut, status item, target focus, clipboard, and paste behavior on supported macOS versions.
  A [standalone feasibility probe](MACOS_FEASIBILITY.md) and portable policy tests
  are prepared. On Windows/amd64 with Go 1.26.5, `go test -count=1 ./internal/macosprobe`, `go test -count=1 ./...` and `go build ./...` passed.
  A Darwin/arm64 cgo build attempt failed because clang is unavailable. Native
  macOS compilation and behavior remain unverified. No supported macOS version
  is established. Owner closure (2026-12-16) accepts the missing native build
  and runtime verification because no Mac is available. This closes the research
  task without establishing macOS support. Native verification remains open
  for tasks 5.2–5.4.
- [x] 5.2 Implement macOS adapter and permission-state reporting.

  Experimental adapter code in `internal/platform/darwin` provides Carbon
  hotkeys, an AppKit status item and process-level activation, pasteboard
  preservation and ambiguous paste reporting. Permission checks distinguish
  Accessibility trust from input-posting access and requests are explicit.
  Selected-text capture remains unsupported because pasteboard change counts
  cannot identify the writer. The product entry point and startup integration
  are not wired. On Windows/amd64 with Go 1.26.5, `go test -count=1
  ./internal/platform/darwin ./internal/macosprobe`, `go test -count=1 ./...`,
  `go build ./...`, `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build
  ./internal/platform/darwin` and `git diff --check` passed. The last build
  checks only the unsupported fallback. Native cgo compilation and target-OS
  acceptance remain unverified. Attempting `GOOS=darwin GOARCH=arm64
  CGO_ENABLED=1 go build ./internal/platform/darwin` failed because `clang`
  was not found. A macOS SDK and native toolchain are still required. See
  [macOS feasibility](MACOS_FEASIBILITY.md).

  Review corrections retain the paste grace period after cancellation and
  resolve Command-V using the active keyboard layout, rejecting unknown or
  ambiguous mappings. Portable regression tests cover these decisions and
  layout changes before posting. Windows/amd64 Go tests, build, and the Darwin
  non-cgo fallback build passed. The native cross-build still fails because
  `clang` is unavailable. Native compilation and layout behavior remain
  unverified.
  **Owner closure (2026-12-16):** The owner requested closing 5.2 because
  no Mac is available. Native cgo compilation and runtime behavior remain
  unverified, including permissions, hotkeys, status item, focus, paste,
  restoration and keyboard layouts. This closure does not establish macOS
  support. Task 5.4 retains platform acceptance; selected-text capture remains
  unsupported until the source of copied text can be verified.
- [x] 5.3 Verify app bundle identity, signing/notarization path, startup behavior, and installation UX.

  Experimental bundle assembly, required dependency notices, ServiceManagement
  login registration and distribution instructions are prepared. The bundle
  identifier is a candidate pending distributor confirmation. On Windows/amd64,
  `go test -count=1 ./packaging/macos ./internal/platform/darwin`,
  `go test -count=1 ./...`, `go build ./...`, changed-file `gofmt -d`,
  `git diff --check`, and Git's `sh -n packaging/macos/assemble.sh` passed.
  With `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0`,
  `go build ./internal/platform/darwin` passed for the unsupported fallback.
  With `CGO_ENABLED=1` the same cross-build failed because clang was not
  available. Native compilation, signing, notarization, installation and login
  behavior remain unverified. The product Darwin entry point is still absent.
  **Owner closure (2026-12-16):** The owner requested closing 5.3 with the
  missing native verification accepted. Signing, notarization, installation and
  login behavior remain unverified. This closure does not establish macOS
  support; task 5.4 retains platform acceptance.
- [x] 5.4 Run platform acceptance criteria and document permission/target-app limits before declaring support.

  The [acceptance record](MACOS_FEASIBILITY.md#task-54-acceptance-record) contains
  the native test matrix and commands. The 2026-12-16 Windows cross-build attempt
  initially lacked clang on PATH. A targeted retry with LLVM installed failed
  on missing macOS headers. Native compilation, permissions,
  target-app behavior, distribution and product acceptance remain unverified.
  The Darwin product entry point is absent.
  **Owner closure (2026-12-16)** The owner requested closing 5.4 with native
  verification gaps accepted. This does not establish macOS support.

## Phase 6 — Linux

- [x] 6.1 Define initial Linux scope (X11 first or another explicit target) and required runtime libraries.

  The initial investigation targets native X11 on Linux x86-64. Candidate
  sessions are Xfce and KDE Plasma on X11 where available. The
  [architecture](ARCHITECTURE.md#linux) records native integration candidates
  and attribution limits. The [CodeGuide](CodeGuide.md#linux-runtime-and-integration-baseline)
  records GOUI v0.8.2 runtime libraries. Wayland and XWayland remain subject
  to separate validation. No Linux support is established.

  On Windows/amd64 with Go 1.26.5, `go test -count=1 ./...`,
  `go build ./...` and `git diff --check` passed. The pinned GOUI README and
  X11 and freedesktop specifications were checked. Native Linux behavior was
  not tested; tasks 6.2 and 6.3 retain prototype and adapter verification.
- [x] 6.2 Prototype global hotkeys, tray, clipboard, focus, and paste on representative desktops.

  The [feasibility record](LINUX_FEASIBILITY.md) documents private Xvfb tests
  and Xfce and Plasma X11 sessions under WSL. Both embedded the tray icon and
  delivered paste to Mousepad. Capture attribution, other applications, native
  hardware and GOUI integration remain unverified. No Linux support is declared.
- [x] 6.3 Implement and verify X11 adapter if feasibility passes.

  The experimental adapter passed private Xvfb and isolated Xfce/Plasma X11
  checks under WSL, including Mousepad paste and tray embedding. The
  [verification record](LINUX_FEASIBILITY.md#task-63--x11-adapter-verification)
  documents the clipboard and capture limitations. Review corrections passed
  the isolated regression suites.

  **Owner closure (2026-12-17)** The owner directed closing 6.3 because native
  Linux hardware is unavailable. Native hardware, browser/terminal targets,
  GOUI integration and full product acceptance remain unverified. This closure
  does not establish Linux or Wayland product support.
- [x] 6.4 Separately investigate Wayland portals/compositor policy for shortcuts, focus, and input simulation.

  The [Wayland feasibility record](LINUX_FEASIBILITY.md#task-64--wayland-feasibility)
  compares the portal protocols and tagged GNOME/KDE backend sources with the
  wlr backend scope. It records consent, focus, input and clipboard limits and
  a separate 6.5 test matrix. This is source research only. Native Wayland and
  XWayland permissions, focus, delivery, save and tray behavior remain untested.
  No product support is declared. Windows/amd64 `go test -count=1 ./...`,
  `go build ./...` and `git diff --check` passed.

- [ ] 6.5 Only declare Wayland support for tested combinations with documented capability limits.

## UI redesign — 2026-12-17

- [x] Add shared dark, light and system styles, compact picker and confirmation views, grouped settings and a status window. New configurations default to dark and existing preferences remain valid.
- [x] Add tests for theme resolution, JSON round trips, failed and canceled theme edits, and Unicode preview bounds.
- [x] Inspect Windows rendering and exercise an isolated acceptance profile. The Notepad trial verified save capture, full-text persistence, paste, arrow navigation, Escape, focus-loss dismissal, and a Light theme save and restart. A clipboard-format consent prompt was displayed and canceled without changing the slot.
- [ ] Complete visual checks at 100%, 150% and 200% display scaling and the remaining native acceptance matrix. The consent continuation, overwrite dialog and system-theme change were not manually verified in this UI pass. The normal build retains its save gate.

Automated checks on Windows passed `go test -count=1 ./internal/ui ./internal/app ./internal/config`, `go test -count=1 ./...`, `go test -count=1 -tags=pasteslot_save_acceptance ./...`, `go build ./...`, and `git diff --check`. The isolated native test used `go build -tags=pasteslot_save_acceptance` with a temporary application-data profile.

## Slot privacy warning

- [x] Show the unencrypted plain-text warning in the slot editor and save picker without blocking input.
- [ ] Verify warning readability on Windows in light and dark themes at 100%, 150% and 200% display scaling.

## Windows direct typing — 2026-12-18

- [x] Route eligible single-line slots through Unicode keyboard input and
  check focus and modifier state before sending input. Commit keyboard
  selections on release and report submission separately from insertion.
- [x] Replace the clipboard paste snapshot with exact standard-text payload
  preservation and a post-close sequence check. Keep the native restoration
  probe separate from the standard test suite.
- [ ] Complete the remaining native paste checks for successful clipboard
  restoration, multiline and tabbed text, Windows Terminal, and a physically
  held picker key.

The normal CGO-disabled build ran on Windows 11 build 26300.9974 with Go
1.26.5, GlazeWM active, Notepad 11.2609.11.0, Chrome 159.0.8154.108, and
a temporary config containing synthetic slots. The final build inserted the
exact URL using Slot 1 in Notepad and by click in Chrome's address bar.
Chrome stayed on its original page. In Notepad, arrows and Enter inserted
the expected accented text and emoji. Changing focus to Notepad with the
Chrome picker open dismissed the picker without typing. The clipboard
sequence and format count matched before and after the direct-typing run.
A separate multiline trial with unsupported formats left Notepad unchanged
and displayed the clipboard-preservation message.

A single batch and a 5 ms character interval both produced incorrect URL
characters in Notepad. The successful build uses a 35 ms interval only for
the Notepad window class. Other targets use one batch. The tested binary
SHA-256 is `20882A23F30C166544E15C5C318398BD012D5FFBA36173B78442948A3E3ED58C`.

Passed on Windows amd64:

- `go test -count=1 ./...`
- `go test -count=1 -tags=pasteslot_save_acceptance ./...`
- `go build ./...`
- `$env:CGO_ENABLED='0'; go build -trimpath -ldflags="-H=windowsgui" -o "$env:TEMP\pasteslot-direct-typing-acceptance-20261218\pasteslot-typing-final.exe" ./cmd/pasteslot`
- `git diff --check`

The tagged clipboard probe compiled, but Windows denied creation of its
private window station before any clipboard call. Re-run it in an elevated
PowerShell process dedicated to the probe:

```powershell
go test -count=1 -tags=pasteslot_native_clipboard_probe ./internal/platform/windows '-run=^TestIsolatedNativeClipboard$' -v
```

## Definition of done

- Relevant tests pass and behavior has been exercised on the target OS.
- Errors, unsupported capabilities, and permission states are visible and recoverable.
- No slot or clipboard content is logged or collected automatically.
- Documentation accurately describes shipped behavior and known platform limitations.
