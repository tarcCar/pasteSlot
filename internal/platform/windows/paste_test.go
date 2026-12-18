//go:build windows

package windows

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"pasteslot/internal/platform"
)

type fakePasteOps struct {
	calls          []string
	target         uintptr
	fail           string
	clipboardOwned bool
	delivery       inputDelivery
}

func (f *fakePasteOps) createClipboardOwner() (uintptr, func(), error) {
	f.calls = append(f.calls, "owner")
	return 99, func() { f.calls = append(f.calls, "close-owner") }, nil
}

func (f *fakePasteOps) snapshotAndWrite(owner uintptr, text string) (clipboardSnapshot, error) {
	f.calls = append(f.calls, "snapshot-write")
	if owner != 99 || text != "sample text" {
		return clipboardSnapshot{}, errors.New("unexpected clipboard arguments")
	}
	if f.fail == "snapshot-write" {
		return clipboardSnapshot{}, errors.New("unsupported clipboard formats and private payload")
	}
	f.clipboardOwned = true
	return clipboardSnapshot{sequence: 10}, nil
}

func (f *fakePasteOps) restore(owner uintptr, snapshot clipboardSnapshot) (bool, error) {
	f.calls = append(f.calls, "restore")
	if owner != 99 || snapshot.sequence != 10 {
		return false, errors.New("unexpected clipboard restore arguments")
	}
	if f.fail == "restore" {
		return false, errors.New("restore failed")
	}
	if !f.clipboardOwned {
		return false, nil
	}
	f.clipboardOwned = false
	return true, nil
}

func (f *fakePasteOps) activatePasteTarget(target uintptr) error {
	f.calls = append(f.calls, "focus")
	f.target = target
	if f.fail == "focus" {
		return errors.New("focus failed")
	}
	return nil
}

func (f *fakePasteOps) clipboardMatches(uintptr, clipboardSnapshot) bool {
	f.calls = append(f.calls, "verify-clipboard")
	return f.clipboardOwned && f.fail != "verify-clipboard"
}

func (f *fakePasteOps) checkPasteInput(uintptr) error {
	f.calls = append(f.calls, "verify-input")
	switch f.fail {
	case "modifiers":
		return pasteFailure(platform.FailureStagePasteModifiers, platform.FailureFailed)
	case "foreground":
		return pasteFailure(platform.FailureStageForegroundCheck, platform.FailureStale)
	}
	return nil
}

func (f *fakePasteOps) sendUnicodeText(ctx context.Context, target uintptr, _ string, targetStillValid func() bool) (inputDelivery, error) {
	if err := verifyPasteTarget(ctx, targetStillValid); err != nil {
		return inputNotDelivered, err
	}
	if err := f.checkPasteInput(target); err != nil {
		return inputNotDelivered, err
	}
	f.calls = append(f.calls, "type")
	if f.fail == "send" {
		return inputNotDelivered, errors.New("input not delivered")
	}
	if f.delivery != inputNotDelivered {
		return f.delivery, nil
	}
	return inputSubmitted, nil
}

func (f *fakePasteOps) sendCtrlV() (inputDelivery, error) {
	f.calls = append(f.calls, "send")
	if f.fail == "send" {
		return inputNotDelivered, errors.New("input not delivered")
	}
	if f.delivery != inputNotDelivered {
		return f.delivery, nil
	}
	return inputSubmitted, nil
}

type fakeForegroundOps struct {
	currentTarget uintptr
	identities    map[uintptr]targetIdentity
	failMarker    bool
	focused       uintptr
	focusCalls    int
	failFocus     bool
	removedMarks  []targetRecord
}

func (f *fakeForegroundOps) current() uintptr { return f.currentTarget }
func (f *fakeForegroundOps) identify(target uintptr, installMarker bool) (targetIdentity, platform.FailureKind) {
	if installMarker && f.failMarker {
		return targetIdentity{}, platform.FailurePermissionDenied
	}
	identity, ok := f.identities[target]
	if !ok {
		return targetIdentity{}, platform.FailureStale
	}
	return identity, ""
}
func (f *fakeForegroundOps) removeInstanceMarker(target, instance uintptr) {
	f.removedMarks = append(f.removedMarks, targetRecord{hwnd: target, identity: targetIdentity{instance: instance}})
	if current, ok := f.identities[target]; ok && current.instance == instance {
		delete(f.identities, target)
	}
}
func (f *fakeForegroundOps) focus(target uintptr) error {
	f.focusCalls++
	if f.failFocus {
		return errors.New("native diagnostic private-value")
	}
	f.focused = target
	return nil
}

func newTestForeground(paste pasteOps) (*ForegroundAdapter, *fakeForegroundOps) {
	ops := &fakeForegroundOps{currentTarget: 42, identities: map[uintptr]targetIdentity{42: {threadID: 10, processID: 20, instance: 100}}}
	return newForegroundAdapterWithOps(ops, paste), ops
}

func TestSaveTargetTokenRetainsConfiguredBindingForAsyncCapture(t *testing.T) {
	foreground, _ := newTestForeground(&fakePasteOps{})
	oldBinding := Binding{Modifiers: modControl | modShift | modNoRepeat, Key: 'C'}
	token, err := foreground.saveTokenFor(42, oldBinding)
	if err != nil {
		t.Fatal(err)
	}
	// A settings rebind after the hotkey event must not change the chord whose
	// keys the asynchronous capture releases.
	newBinding := Binding{Modifiers: modAlt | modNoRepeat, Key: 0x77}
	if got, ok := foreground.takeSaveBinding(token); !ok || got != oldBinding {
		t.Fatalf("captured binding = %+v, %v; want event-time binding %+v", got, ok, oldBinding)
	}
	if _, ok := foreground.takeSaveBinding(token); ok {
		t.Fatal("save binding was not consumed after one capture attempt")
	}
	if got, ok := foreground.takeSaveBinding(platform.TargetToken("another-token")); ok || got == newBinding {
		t.Fatalf("unrelated token unexpectedly carried binding %+v", got)
	}
}

func runPaste(ctx context.Context, ops pasteOps, target uintptr, wait func(context.Context) error) (platform.PasteResult, error) {
	return pasteWithContext(ctx, ops, target, "sample text", wait, nil)
}

func TestForegroundCaptureReturnsOpaqueTokenAndRestoreUsesMappedWindow(t *testing.T) {
	foreground, ops := newTestForeground(&fakePasteOps{})
	token, err := foreground.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if token == "" || string(token) == "42" || string(token) == "0x2a" {
		t.Fatalf("token = %q, want nonempty opaque value", token)
	}
	if err := foreground.Restore(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	if ops.focused != 42 || ops.focusCalls != 1 {
		t.Fatalf("restored target = %d, calls = %d, want 42 and one call", ops.focused, ops.focusCalls)
	}
}

func TestForegroundRejectsInvalidStaleAndZeroTargets(t *testing.T) {
	foreground, ops := newTestForeground(&fakePasteOps{})
	oldToken, err := foreground.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := foreground.registry.add(0); err == nil {
		t.Fatal("zero target unexpectedly produced a token")
	}
	for _, token := range []platform.TargetToken{"malformed", "unknown-token"} {
		if err := foreground.Restore(context.Background(), token); !errors.Is(err, platform.ErrStale) {
			t.Errorf("Restore(%q) error = %v, want stale target", token, err)
		}
	}
	ops.identities[42] = targetIdentity{threadID: 11, processID: 21, instance: 101}
	if err := foreground.Restore(context.Background(), oldToken); !errors.Is(err, platform.ErrStale) {
		t.Errorf("Restore(stale HWND) error = %v, want stale target", err)
	}
	delete(ops.identities, 42)
	token, err := foreground.registry.add(42)
	if err == nil || token != "" {
		t.Fatalf("stale token = %q, error = %v; want no token and error", token, err)
	}
	if ops.focusCalls != 0 {
		t.Fatalf("focus calls = %d, want none", ops.focusCalls)
	}
}

func TestTargetRegistryBoundsRememberedTokens(t *testing.T) {
	foreground, _ := newTestForeground(&fakePasteOps{})
	first, err := foreground.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var last platform.TargetToken
	for i := 0; i < maxRememberedTargets; i++ {
		last, err = foreground.Capture(context.Background())
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := foreground.registry.resolve(first); !errors.Is(err, platform.ErrStale) {
		t.Fatalf("old token error = %v, want evicted token", err)
	}
	if _, err := foreground.registry.resolve(last); err != nil {
		t.Fatalf("newest token error = %v, want valid token", err)
	}
}

func TestHotkeyEventCarriesOpaqueTargetToken(t *testing.T) {
	calls := 0
	event := captureHotkeyTarget(Paste, func() (platform.TargetToken, error) {
		calls++
		return "opaque-target-token", nil
	})
	if calls != 1 || event.Action != Paste || event.Target != "opaque-target-token" {
		t.Fatalf("event = %+v, capture calls = %d", event, calls)
	}
}

func TestHotkeyEventPreservesContentFreeTargetCaptureFailure(t *testing.T) {
	event := captureHotkeyTarget(Paste, func() (platform.TargetToken, error) {
		return "", platformFailure(platform.CapabilityForeground, "capture", platform.FailurePermissionDenied)
	})
	if event.Target != "" || event.TargetFailure != platform.FailurePermissionDenied {
		t.Fatalf("event = %+v, want permission-denied target status", event)
	}
}

func TestForegroundRejectsRecycledWindowWithSameProcessAndThread(t *testing.T) {
	ops := &fakeForegroundOps{
		currentTarget: 42,
		identities: map[uintptr]targetIdentity{
			42: {threadID: 10, processID: 20, instance: 100},
		},
	}
	paste := &fakePasteOps{}
	foreground := newForegroundAdapterWithOps(ops, paste)
	token, err := foreground.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The original HWND has been destroyed and the same numeric handle reused
	// by a window on the same process/thread. Its instance marker differs.
	ops.identities[42] = targetIdentity{threadID: 10, processID: 20, instance: 101}
	result, err := foreground.PasteText(context.Background(), token, "sample text")
	if !errors.Is(err, platform.ErrStale) || result != (platform.PasteResult{}) {
		t.Fatalf("PasteText(recycled HWND) = %+v, %v; want stale token before mutation", result, err)
	}
	if ops.focusCalls != 0 || len(paste.calls) != 0 {
		t.Fatalf("focus calls = %d, paste calls = %v; want no focus or clipboard/input operations", ops.focusCalls, paste.calls)
	}
}

func TestForegroundCaptureFailsClosedWhenWindowMarkerIsDenied(t *testing.T) {
	foreground, ops := newTestForeground(&fakePasteOps{})
	ops.failMarker = true
	token, err := foreground.Capture(context.Background())
	if token != "" || !errors.Is(err, platform.ErrPermissionDenied) {
		t.Fatalf("Capture() = %q, %v; want permission denied with no token", token, err)
	}
}

func TestTargetRegistryRemovesMarkersOnEvictionAndClose(t *testing.T) {
	ops := &fakeForegroundOps{identities: make(map[uintptr]targetIdentity)}
	registry := newTargetRegistry(ops.identify, ops.removeInstanceMarker)
	ops.identities[1] = targetIdentity{threadID: 1, processID: 1, instance: 11}
	if _, err := registry.add(1); err != nil {
		t.Fatal(err)
	}
	for hwnd := uintptr(2); hwnd <= maxRememberedTargets+1; hwnd++ {
		ops.identities[hwnd] = targetIdentity{threadID: 1, processID: 1, instance: hwnd + 10}
		if _, err := registry.add(hwnd); err != nil {
			t.Fatal(err)
		}
	}
	if len(ops.removedMarks) != 1 || ops.removedMarks[0].hwnd != 1 || ops.removedMarks[0].identity.instance != 11 {
		t.Fatalf("eviction removals = %+v, want marker for evicted HWND 1", ops.removedMarks)
	}
	registry.close()
	if !registry.closed || len(registry.targets) != 0 || len(ops.removedMarks) != maxRememberedTargets+1 {
		t.Fatalf("closed=%v targets=%d removed=%d; want closed, empty registry, and one removal per tracked window", registry.closed, len(registry.targets), len(ops.removedMarks))
	}
	if _, err := registry.add(2); !errors.Is(err, platform.ErrStale) {
		t.Fatalf("add after close error = %v, want stale failure", err)
	}
}

func TestForegroundCancellationAndNativeFailureAreContentFree(t *testing.T) {
	foreground, ops := newTestForeground(&fakePasteOps{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := foreground.Capture(ctx); !errors.Is(err, platform.ErrCancelled) {
		t.Fatalf("Capture error = %v, want cancelled", err)
	}
	token, err := foreground.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	restoreCtx, cancelRestore := context.WithCancel(context.Background())
	cancelRestore()
	if err := foreground.Restore(restoreCtx, token); !errors.Is(err, platform.ErrCancelled) || ops.focusCalls != 0 {
		t.Fatalf("cancelled Restore error = %v, focus calls = %d", err, ops.focusCalls)
	}
	ops.failFocus = true
	err = foreground.Restore(context.Background(), token)
	if err == nil || strings.Contains(err.Error(), "private-value") || !errors.Is(err, platform.ErrFailed) {
		t.Fatalf("Restore error = %v, want content-free failure", err)
	}
	if ops.focusCalls != 1 {
		t.Fatalf("focus calls = %d, want one native attempt", ops.focusCalls)
	}
}

func TestPasteWithContextOrdersClipboardFocusInputAndRestore(t *testing.T) {
	ops := &fakePasteOps{}
	var waited bool
	result, err := runPaste(context.Background(), ops, 42, func(context.Context) error { waited = true; return nil })
	if err != nil || result != (platform.PasteResult{InputSubmitted: true, ClipboardRestored: true}) {
		t.Fatalf("paste = %+v, %v", result, err)
	}
	if !waited {
		t.Fatal("target consumption delay was not observed")
	}
	want := []string{"owner", "snapshot-write", "focus", "verify-clipboard", "verify-input", "send", "restore", "close-owner"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
	if ops.target != 42 {
		t.Fatalf("focus target = %d, want 42", ops.target)
	}
}

func TestPasteWithContextFailuresRestoreAfterClipboardMutation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fail       string
		wantCalls  []string
		wantResult platform.PasteResult
	}{
		{name: "snapshot failure", fail: "snapshot-write", wantCalls: []string{"owner", "snapshot-write", "close-owner"}},
		{name: "focus failure", fail: "focus", wantCalls: []string{"owner", "snapshot-write", "focus", "restore", "close-owner"}, wantResult: platform.PasteResult{ClipboardRestored: true}},
		{name: "clipboard replaced", fail: "verify-clipboard", wantCalls: []string{"owner", "snapshot-write", "focus", "verify-clipboard", "close-owner"}},
		{name: "modifiers held", fail: "modifiers", wantCalls: []string{"owner", "snapshot-write", "focus", "verify-clipboard", "verify-input", "restore", "close-owner"}, wantResult: platform.PasteResult{ClipboardRestored: true}},
		{name: "input failure", fail: "send", wantCalls: []string{"owner", "snapshot-write", "focus", "verify-clipboard", "verify-input", "send", "restore", "close-owner"}, wantResult: platform.PasteResult{ClipboardRestored: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakePasteOps{fail: tc.fail}
			result, err := runPaste(context.Background(), ops, 42, nil)
			if err == nil || result != tc.wantResult {
				t.Fatalf("paste = %+v, %v; want result %+v and error", result, err, tc.wantResult)
			}
			if strings.Contains(err.Error(), "private text") || strings.Contains(err.Error(), "sample text") || strings.Contains(err.Error(), "unsupported clipboard formats") {
				t.Fatalf("error leaked clipboard or slot data: %v", err)
			}
			if !reflect.DeepEqual(ops.calls, tc.wantCalls) {
				t.Fatalf("calls = %v, want %v", ops.calls, tc.wantCalls)
			}
		})
	}
}

func TestPasteWithContextRevalidatesTargetBeforeFocusing(t *testing.T) {
	ops := &fakePasteOps{}
	result, err := pasteWithContext(context.Background(), ops, 42, "sample text", nil, func() bool { return false })
	if !errors.Is(err, platform.ErrStale) || result != (platform.PasteResult{ClipboardRestored: true}) {
		t.Fatalf("paste = %+v, %v; want stale target and restored clipboard", result, err)
	}
	want := []string{"owner", "snapshot-write", "restore", "close-owner"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
}

func TestPasteWithContextReportsLostClipboardOwnershipWithoutOverwriting(t *testing.T) {
	ops := &fakePasteOps{}
	result, err := runPaste(context.Background(), ops, 42, func(context.Context) error {
		ops.clipboardOwned = false // Another process changed the clipboard during the wait.
		return nil
	})
	if err == nil || result != (platform.PasteResult{InputSubmitted: true}) {
		t.Fatalf("paste = %+v, %v; want delivered with restoration unavailable", result, err)
	}
	if ops.clipboardOwned {
		t.Fatal("restore overwrote newer clipboard contents")
	}
	if strings.Contains(err.Error(), "private clipboard") || strings.Contains(err.Error(), "sample text") {
		t.Fatalf("error leaked clipboard or slot data: %v", err)
	}
}

func TestPasteWithContextReportsRestoreFailureAfterDelivery(t *testing.T) {
	ops := &fakePasteOps{fail: "restore"}
	result, err := runPaste(context.Background(), ops, 42, nil)
	if err == nil || result != (platform.PasteResult{InputSubmitted: true}) {
		t.Fatalf("paste = %+v, %v; want delivered with restore failure", result, err)
	}
	if strings.Contains(err.Error(), "private clipboard") || strings.Contains(err.Error(), "sample text") {
		t.Fatalf("error leaked clipboard or slot data: %v", err)
	}
}

func TestPasteWithContextReportsAmbiguousInputDelivery(t *testing.T) {
	ops := &fakePasteOps{delivery: inputDeliveryAmbiguous}
	result, err := runPaste(context.Background(), ops, 42, nil)
	if err == nil || result != (platform.PasteResult{TextDeliveryAmbiguous: true, ClipboardRestored: true}) {
		t.Fatalf("paste = %+v, %v; want ambiguous delivery with restored clipboard", result, err)
	}
	want := []string{"owner", "snapshot-write", "focus", "verify-clipboard", "verify-input", "send", "restore", "close-owner"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
}

type fakeInputSender struct {
	counts  []uintptr
	errors  []error
	batches [][]input
	index   int
}

func (f *fakeInputSender) send(inputs []input) (uintptr, error) {
	batch := append([]input(nil), inputs...)
	f.batches = append(f.batches, batch)
	index := f.index
	f.index++
	if index >= len(f.counts) {
		return 0, errors.New("unexpected input batch")
	}
	var err error
	if index < len(f.errors) {
		err = f.errors[index]
	}
	return f.counts[index], err
}

func TestSendCtrlVReportsPartialPrefixesAndReleasesPressedKeys(t *testing.T) {
	tests := []struct {
		inserted     uintptr
		wantDelivery inputDelivery
		wantRelease  []keyboardInput
	}{
		{inserted: 0, wantDelivery: inputNotDelivered},
		{inserted: 1, wantDelivery: inputNotDelivered, wantRelease: []keyboardInput{{VirtualKey: virtualKeyCtrl, Flags: keyUp}}},
		{inserted: 2, wantDelivery: inputDeliveryAmbiguous, wantRelease: []keyboardInput{{VirtualKey: virtualKeyV, Flags: keyUp}, {VirtualKey: virtualKeyCtrl, Flags: keyUp}}},
		{inserted: 3, wantDelivery: inputDeliveryAmbiguous, wantRelease: []keyboardInput{{VirtualKey: virtualKeyCtrl, Flags: keyUp}}},
		{inserted: 4, wantDelivery: inputSubmitted},
	}
	for _, tc := range tests {
		t.Run(string(rune('0'+tc.inserted)), func(t *testing.T) {
			counts := []uintptr{tc.inserted}
			if len(tc.wantRelease) != 0 {
				counts = append(counts, uintptr(len(tc.wantRelease)))
			}
			sender := &fakeInputSender{counts: counts}
			got, err := sendCtrlVWith(sender.send, ctrlVInputs())
			if got != tc.wantDelivery {
				t.Fatalf("delivery = %v, want %v", got, tc.wantDelivery)
			}
			if (tc.inserted < 4) != (err != nil) {
				t.Fatalf("error = %v; want error when inserted count is %d", err, tc.inserted)
			}
			if len(sender.batches) != 1+btoi(len(tc.wantRelease) != 0) {
				t.Fatalf("input batches = %d, want initial batch plus required cleanup", len(sender.batches))
			}
			if len(sender.batches[0]) != 4 {
				t.Fatalf("initial event count = %d, want 4", len(sender.batches[0]))
			}
			if len(tc.wantRelease) == 0 {
				return
			}
			release := sender.batches[1]
			if len(release) != len(tc.wantRelease) {
				t.Fatalf("release events = %d, want %d", len(release), len(tc.wantRelease))
			}
			for i, event := range release {
				gotKey := *(*keyboardInput)(unsafe.Pointer(&event.Data[0]))
				if gotKey.VirtualKey != tc.wantRelease[i].VirtualKey || gotKey.Flags != tc.wantRelease[i].Flags {
					t.Errorf("release event %d = %+v, want %+v", i, gotKey, tc.wantRelease[i])
				}
			}
		})
	}
}

func btoi(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestPasteWithContextCancellationDuringWaitRestoresAfterDelivery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := &fakePasteOps{}
	result, err := pasteWithContext(ctx, ops, 42, "sample text", func(context.Context) error {
		cancel()
		return ctx.Err()
	}, nil)
	if !errors.Is(err, platform.ErrCancelled) || result != (platform.PasteResult{InputSubmitted: true, ClipboardRestored: true}) {
		t.Fatalf("cancelled paste = %+v, %v", result, err)
	}
	want := []string{"owner", "snapshot-write", "focus", "verify-clipboard", "verify-input", "send", "restore", "close-owner"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
}

func TestPasteAdapterRejectsInvalidTargetAndEmptyTextBeforeNativeCalls(t *testing.T) {
	ops := &fakePasteOps{}
	foreground, _ := newTestForeground(ops)
	for _, tc := range []struct {
		token platform.TargetToken
		text  string
	}{
		{token: "invalid", text: "sample text"},
		{token: "", text: "sample text"},
	} {
		if result, err := foreground.PasteText(context.Background(), tc.token, tc.text); err == nil || result != (platform.PasteResult{}) {
			t.Errorf("PasteText(%q) = %+v, %v; want empty result and error", tc.token, result, err)
		}
	}
	token, err := foreground.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result, err := foreground.PasteText(context.Background(), token, ""); err == nil || result != (platform.PasteResult{}) {
		t.Errorf("PasteText(empty) = %+v, %v; want empty result and error", result, err)
	}
	if len(ops.calls) != 0 {
		t.Fatalf("native calls = %v, want none", ops.calls)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	token, err = foreground.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result, err := foreground.PasteText(ctx, token, "sample text"); !errors.Is(err, platform.ErrCancelled) || result != (platform.PasteResult{}) {
		t.Fatalf("cancelled paste = %+v, %v; want cancelled before native calls", result, err)
	}
	if len(ops.calls) != 0 {
		t.Fatalf("native calls after cancellation = %v, want none", ops.calls)
	}
}
