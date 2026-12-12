# Agent Instructions for PasteSlot

## Product context

PasteSlot is a lightweight, local-first permanent text-slot utility. Users explicitly save selected text or edit slots, then paste a chosen slot through a global shortcut and popup. Windows is first; macOS and Linux follow only after their native integration is validated. The shared UI is GOUI; configuration is local versioned JSON.

## Required workflow

1. Read `docs/SPEC.md`, `docs/ARCHITECTURE.md`, `docs/TASKS.md`, and `docs/CodeGuide.md` before changing behavior.
2. Follow `docs/CodeGuide.md` for Go style, GOUI usage, platform boundaries, persistence, privacy, and verification; the spec and architecture remain authoritative for product decisions.
3. Check the pinned GOUI version and its official docs/source before using an API. The GOUI public API is `v0.x` and evolves.
4. Implement only verified framework behavior. Do not infer a global hotkey or system-tray API from ordinary window shortcuts, menus, or UI controls.
5. Keep platform code behind small interfaces and compile-time platform-specific packages. Do not report an OS as supported from compilation alone.
6. Update the relevant spec/architecture/tasks when evidence changes a requirement or platform capability.
7. Run focused tests for changed logic and the target-platform acceptance steps in `docs/SPEC.md`; report exact commands and outcomes. Never claim verification that was not performed.

## Product and privacy rules

- No automatic clipboard-history capture, clipboard polling, network calls, telemetry, account, or backend.
- Capture selected text only after an explicit save shortcut and a verified fresh copy result.
- Never log slot text or clipboard contents. Keep transient captured text in memory only as long as needed.
- JSON contains plain text and is not encrypted in the MVP; document this clearly.
- Preserve the user's clipboard where the platform adapter can do so safely; report limitations rather than claiming universal restoration.
- Cancellation, invalid configuration, and failed persistence must not silently mutate or discard valid slot data.

## Engineering constraints

- Prefer Go standard library for core logic, JSON, filesystem operations, and tests. Add dependencies only for a demonstrated need; explain their maintenance, licensing, binary, and runtime impact.
- Pin GOUI to an explicit release. Avoid floating `latest` in reproducible builds.
- UI code must use documented APIs from the pinned GOUI version. Verify UI-thread rules and popup/window lifecycle rather than inventing methods.
- Keep the popup shared between paste and save modes.
- Use event-driven integration; do not add busy loops or polling for global shortcuts/clipboard.
- Validate JSON version, IDs, shortcut collisions, quick-key collisions, and malformed files. Use safe atomic writes and preserve recovery paths.
- Surface shortcut conflicts, OS permissions, unsupported platform operations, and partial paste failures to the user.
- Treat Wayland as a distinct Linux environment with separate capability validation.
- Resource-use and latency characterization is optional and does not gate implementation or release. If making a concrete performance claim, use measurements for the relevant build and machine, and state the method.

## Review checklist

- Does the change meet an acceptance criterion or a checked task?
- Are OS APIs confined to the adapter and errors returned to the app?
- Can the user cancel without side effects?
- Are stale clipboard data and clipboard restoration handled honestly?
- Is sensitive text excluded from logs and diagnostics?
- Are tests and manual platform checks described accurately?
- Did documentation change when behavior or support boundaries changed?
