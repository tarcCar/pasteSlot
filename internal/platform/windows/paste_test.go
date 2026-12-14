//go:build windows

package windows

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"pasteslot/internal/platform"
)

type fakePasteOps struct {
	calls          []string
	target         uintptr
	previous       string
	present        bool
	fail           string
	clipboardOwned bool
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
	return clipboardSnapshot{text: f.previous, present: f.present, sequence: 10}, nil
}

func (f *fakePasteOps) restore(owner uintptr, snapshot clipboardSnapshot) (bool, error) {
	f.calls = append(f.calls, "restore")
	if owner != 99 || snapshot.text != f.previous || snapshot.present != f.present {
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

func (f *fakePasteOps) focus(target uintptr) error {
	f.calls = append(f.calls, "focus")
	f.target = target
	if f.fail == "focus" {
		return errors.New("focus failed")
	}
	return nil
}

func (f *fakePasteOps) sendCtrlV() (bool, error) {
	f.calls = append(f.calls, "send")
	if f.fail == "send" {
		return false, errors.New("partial send")
	}
	return true, nil
}

type fakeForegroundOps struct {
	currentTarget uintptr
	identities    map[uintptr]targetIdentity
	focused       uintptr
	focusCalls    int
	failFocus     bool
}

func (f *fakeForegroundOps) current() uintptr { return f.currentTarget }
func (f *fakeForegroundOps) identify(target uintptr) (targetIdentity, bool) {
	identity, ok := f.identities[target]
	return identity, ok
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
	ops := &fakeForegroundOps{currentTarget: 42, identities: map[uintptr]targetIdentity{42: {threadID: 10, processID: 20}}}
	return newForegroundAdapterWithOps(ops, paste), ops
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
	ops.identities[42] = targetIdentity{threadID: 11, processID: 21}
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
	event := captureHotkeyTarget(Paste, func() platform.TargetToken {
		calls++
		return "opaque-target-token"
	})
	if calls != 1 || event.Action != Paste || event.Target != "opaque-target-token" {
		t.Fatalf("event = %+v, capture calls = %d", event, calls)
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
	ops := &fakePasteOps{previous: "previous clipboard", present: true}
	var waited bool
	result, err := runPaste(context.Background(), ops, 42, func(context.Context) error { waited = true; return nil })
	if err != nil || result != (platform.PasteResult{TextDelivered: true, ClipboardRestored: true}) {
		t.Fatalf("paste = %+v, %v", result, err)
	}
	if !waited {
		t.Fatal("target consumption delay was not observed")
	}
	want := []string{"owner", "snapshot-write", "focus", "send", "restore", "close-owner"}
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
		{name: "input failure", fail: "send", wantCalls: []string{"owner", "snapshot-write", "focus", "send", "restore", "close-owner"}, wantResult: platform.PasteResult{ClipboardRestored: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakePasteOps{previous: "private text", present: true, fail: tc.fail}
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
	ops := &fakePasteOps{previous: "previous clipboard", present: true}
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
	ops := &fakePasteOps{previous: "private clipboard", present: true}
	result, err := runPaste(context.Background(), ops, 42, func(context.Context) error {
		ops.clipboardOwned = false // Another process changed the clipboard during the wait.
		return nil
	})
	if err == nil || result != (platform.PasteResult{TextDelivered: true}) {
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
	ops := &fakePasteOps{previous: "private clipboard", present: true, fail: "restore"}
	result, err := runPaste(context.Background(), ops, 42, nil)
	if err == nil || result != (platform.PasteResult{TextDelivered: true}) {
		t.Fatalf("paste = %+v, %v; want delivered with restore failure", result, err)
	}
	if strings.Contains(err.Error(), "private clipboard") || strings.Contains(err.Error(), "sample text") {
		t.Fatalf("error leaked clipboard or slot data: %v", err)
	}
}

func TestPasteWithContextCancellationDuringWaitRestoresAfterDelivery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := &fakePasteOps{previous: "previous clipboard", present: true}
	result, err := pasteWithContext(ctx, ops, 42, "sample text", func(context.Context) error {
		cancel()
		return ctx.Err()
	}, nil)
	if !errors.Is(err, platform.ErrCancelled) || result != (platform.PasteResult{TextDelivered: true, ClipboardRestored: true}) {
		t.Fatalf("cancelled paste = %+v, %v", result, err)
	}
	want := []string{"owner", "snapshot-write", "focus", "send", "restore", "close-owner"}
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
