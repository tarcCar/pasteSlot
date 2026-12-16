# macOS feasibility prototype

Task 5.1 explores native integration without enabling macOS in the product.
The pinned GOUI v0.8.2 documents Apple Silicon UI support. Its in-window
shortcuts do not establish global registration or a status item. No macOS
version is approved for PasteSlot support yet.

## Candidate APIs

- Carbon `RegisterEventHotKey`, an application event handler and
  `UnregisterEventHotKey` provide the candidate event-driven registration
  lifecycle. The probe uses physical ANSI key codes for Ctrl+Shift+V/C.
  Registration may fail or conflict; layouts and reserved shortcuts need
  testing. The [historical Carbon reference](https://leopard-adc.pepas.com/documentation/Carbon/Reference/Carbon_Event_Manager_Ref/index.html)
  describes the API. Verify declarations and behavior with the target SDK.
- [NSStatusBar](https://developer.apple.com/documentation/appkit/nsstatusbar)
  and [NSStatusItem](https://developer.apple.com/documentation/appkit/nsstatusitem)
  supply a menu bar item. Visibility is not guaranteed when menu bar space is
  limited. The probe creates and removes the item on the AppKit thread.
- [NSWorkspace](https://developer.apple.com/documentation/appkit/nsworkspace)
  identifies the frontmost application. [NSRunningApplication activation](https://developer.apple.com/documentation/appkit/nsrunningapplication/activate(options:))
  requests activation, which may be refused. The probe rechecks the process
  before posting input; it cannot identify a particular window or control.
- [Core Graphics event posting](https://developer.apple.com/documentation/coregraphics/cgevent/post(tap:))
  can submit keyboard events. Posting is not proof of delivery. The probe
  checks [posting access](https://developer.apple.com/documentation/coregraphics/cgpreflightposteventaccess())
  and offers an explicit [permission request](https://developer.apple.com/documentation/coregraphics/cgrequestposteventaccess()).
  [Accessibility trust](https://developer.apple.com/documentation/applicationservices/1460720-axisprocesstrusted)
  is a separate state to validate on a Mac. App identity, signing, permission
  prompts and OS-version differences remain open for the production adapter.
- [NSPasteboard](https://developer.apple.com/documentation/appkit/nspasteboard)
  supports multiple items and representations. The probe accepts only an
  empty board or one readable plain-text representation. A
  [change count](https://developer.apple.com/documentation/appkit/nspasteboard/changecount)
  establishes a change of ownership, without identifying the writer. A fresh
  copy cannot be attributed to the target, so the probe never saves it and
  asks before issuing copy. Copy can replace the prior clipboard without
  restoration. Paste uses synthetic text and lets the user request restoration
  after inspecting the target. Restoration is skipped if the count changed.
  The check and write are not atomic, and delayed reads and concurrent writers
  require native testing. Unsupported formats are rejected before input.

## Running the experiment

On an Apple Silicon Mac with Go 1.24 or newer and Xcode command-line tools,
build with `CGO_ENABLED=1 go build -o /tmp/pasteslot-macos-prototype ./cmd/macos-prototype`
and run `/tmp/pasteslot-macos-prototype`. This standalone command uses system
frameworks through cgo and Objective-C. The production GOUI build does not
require cgo for this prototype. Use only synthetic text and a disposable
clipboard. The status menu reports outcomes and provides permission request,
clipboard restoration and quit actions. Press Ctrl+Shift+V or Ctrl+Shift+C
in an external application. Copy requires confirmation and reports only
whether fresh text appeared, with its source unverified.

Record OS version and build, architecture, Go and Xcode versions, registration
and conflict results, menu and quit behavior, focus and paste in TextEdit,
a browser field and a terminal, copy with and without selection, permission
denial/grant, unsupported formats and intervening clipboard changes. Test
multiple OS versions before proposing a supported range.

## Evidence and limits

The portable decision tests run without a desktop. The Windows host cannot
build or run the native bridge without a macOS SDK and compiler. Native
compilation, hotkeys, status item, permission behavior, target activation,
copy/paste and restoration remain unverified. The owner closed task 5.1 on
2026-12-16 with these gaps accepted because no Mac is available. Tasks 5.2–5.4
cover the product adapter, distribution and platform acceptance. No macOS
product support is claimed.

## Adapter implementation, task 5.2

The experimental adapter in [internal/platform/darwin](../internal/platform/darwin)
implements Carbon shortcut registration, an AppKit status item and process-level
foreground activation. The caller owns the AppKit main event loop. Invoke
blocking operations from a background goroutine and close the adapter before
stopping the loop. The bridge requires cgo and Xcode command-line tools.
Non-Darwin and non-cgo builds return unsupported for native operations.

The adapter reports Accessibility trust and Core Graphics posting access
separately. Call the permission request only after an explicit user action.
A false result means access is not granted and does not distinguish denial
from a request not yet made. Keyboard codes refer to physical ANSI positions.
Layouts, function-key settings and system shortcut conflicts require testing.
Exclusive Carbon registration can report conflicts with other Carbon hotkeys.
It does not reliably detect system shortcuts or another application's menu
shortcuts. A successful registration does not establish that the chord is free.

The adapter snapshots only stable empty or single plain-text pasteboards.
It restores only while the recorded change count still matches. Checking the
count and writing are not atomic, and a target can read after the bounded
restoration delay. The delay remains in effect after cancellation once input
has been posted. Paste resolves the Command-V key from the current keyboard
layout and refuses an unavailable or ambiguous mapping. It checks the mapping
again before posting. Layout behavior still requires native testing.
Posted paste events cannot prove delivery, so the result
reports ambiguous delivery. Selected-text capture fails before issuing a copy
because the pasteboard cannot verify the writer. Replacement consent does not
change that limitation.

No product macOS entry point or startup registration is supplied here. Native
compilation, runtime behavior, permissions and application compatibility remain
unverified on the Windows host. Task 5.3 covers distribution and startup, and
task 5.4 covers platform acceptance. No macOS support is declared.

Owner closure (2026-12-16) marks task 5.2 complete because no Mac is available. Native compilation and runtime checks remain unverified and are retained for task 5.4. This closure does not establish macOS support.

## Task 5.3 distribution work

Experimental bundle assembly and a ServiceManagement login adapter are described
in [macOS distribution](../packaging/macos/README.md). The candidate minimum is
macOS 13. Native signing, notarization, installation and login behavior require
a Mac and credentials. These checks remain unverified. The product Darwin
entry point is still absent. No macOS support is declared.

## Task 5.4 acceptance record

The 2026-12-16 attempt ran on Windows, without a Mac or Apple SDK. A cgo
cross-build attempt using `GOOS=darwin`, `GOARCH=arm64` and
`CGO_ENABLED=1` with `go build ./internal/platform/darwin` failed with
`cgo: C compiler "clang" not found`. No native build or runtime checks were
verified in this attempt. The product has no Darwin entry point, and signed distribution
and login checks also need an appropriate Mac and signing identity.

On Windows/amd64 with Go 1.26.5, `go test -count=1 ./internal/platform/darwin
./internal/macosprobe`, `go test -count=1 ./...`, `go build ./...` and
`git diff --check` passed. With `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0`,
`go build ./internal/platform/darwin` passed for the unsupported fallback only.
These results do not exercise the native bridge.

LLVM clang 23.1.7 was subsequently found in the Windows LLVM installation
directory, outside the process PATH. Adding it to PATH exposed a Windows-target
error. Setting CC=clang --target=arm64-apple-darwin then failed on missing
errno.h, stdlib.h and pthread.h. No Apple SDK or Xcode tools were found. The
compiler alone does not provide macOS frameworks or a native runtime.

Use an Apple Silicon Mac with Xcode command-line tools and Go 1.24 or newer.
From the repository root, record the revision and environment before running
the native checks.

```sh
git rev-parse HEAD
sw_vers
uname -m
go version
xcodebuild -version
CGO_ENABLED=1 go test -count=1 ./internal/platform/darwin ./internal/macosprobe
CGO_ENABLED=1 go build ./internal/platform/darwin
CGO_ENABLED=1 go build -o /tmp/pasteslot-macos-prototype ./cmd/macos-prototype
CGO_ENABLED=1 go test -count=1 ./...
CGO_ENABLED=1 go build ./...
```

The standalone probe can be run with `/tmp/pasteslot-macos-prototype`.
It exercises its own bridge, so record its results separately from adapter or
product results. Use a disposable user session and synthetic text and clipboard
data. The probe can replace the general clipboard. Record outcomes and
limitations without recording clipboard or slot contents.

| Check | Current result | Native procedure |
| --- | --- | --- |
| Native compilation | Not verified | Run the commands above and record failures verbatim after removing personal paths. |
| Shortcuts and menu | Not tested | Check default and alternate registrations, a conflicting registration, menu actions, quit and re-registration. Record keyboard layout and system shortcut conflicts separately. |
| Permissions | Not tested | Observe Accessibility trust and input-posting access separately. Exercise denial and an explicit request and grant in a disposable session. |
| Focus and paste | Not tested | In TextEdit, a browser field and a terminal, check the actual target and delivered synthetic text. Record focus, layout and delayed reads; posting alone is not delivery evidence. |
| Clipboard | Not tested | Exercise empty, plain-text and unsupported formats and an intervening clipboard write. Check conditional restoration and its timing. Record whether the probe or adapter was used. |
| Selected-text capture | Unsupported by adapter | Verify the adapter returns unsupported before requesting copy, including with replacement consent. The probe's copy experiment cannot verify the writer. |
| Distribution and login | Not tested | Follow the [distribution instructions](../packaging/macos/README.md) with a product executable and authorized credentials. Verify signing, notarization, installation, login approval, sign-in, relocation and removal. |
| Integrated product | Blocked | A Darwin product entry point is absent. Once available, verify the shared popup, keyboard and click selection, cancel, settings, persistence and paste on the target OS. |

The adapter needs an AppKit main event loop and background calls for native
operations. A native adapter harness or integrated product is needed for
adapter-specific cases that the standalone probe cannot exercise. Record each
case's OS build, revision, target application and outcome. No supported macOS range is established.

The owner requested closure of task 5.4 on 2026-12-16 with the native
verification gaps accepted. This is an administrative closure. Native build,
permissions, shortcuts, focus, paste, clipboard restoration, distribution,
login and integrated product acceptance remain unverified. No macOS version
is declared supported. The matrix above remains available for a future run.
