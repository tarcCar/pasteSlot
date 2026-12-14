//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"
)

type fakeCopyCaptureOps struct {
	calls                   []string
	target                  uintptr
	foreground              uintptr
	previous                string
	previousPresent         bool
	captured                string
	current                 uint32
	targetPID               uint32
	ownerPID                uint32
	changed                 bool
	advanceSequence         bool
	changeDuringSnapshot    bool
	changeSequenceAfterRead bool
	changeOwnerAfterRead    bool
	fail                    string
	releaseError            error
	foregroundError         error
	waitError               error
	onWait                  func(context.Context)
}

func (f *fakeCopyCaptureOps) createListener() (uintptr, func(), error) {
	f.calls = append(f.calls, "listener")
	return 99, func() { f.calls = append(f.calls, "close-listener") }, nil
}
func (f *fakeCopyCaptureOps) snapshotClipboard(owner uintptr) (string, bool, error) {
	f.calls = append(f.calls, "snapshot")
	if owner != 99 {
		return "", false, errors.New("bad owner")
	}
	if f.fail == "snapshot" {
		return "", false, errClipboardNotPreservable
	}
	if f.changeDuringSnapshot {
		f.current++
	}
	return f.previous, f.previousPresent, nil
}
func (f *fakeCopyCaptureOps) sequence() uint32 {
	f.calls = append(f.calls, "sequence")
	return f.current
}
func (f *fakeCopyCaptureOps) targetProcessID(target uintptr) (uint32, error) {
	f.calls = append(f.calls, "target-pid")
	if target == 0 || f.targetPID == 0 {
		return 0, errors.New("target unavailable")
	}
	return f.targetPID, nil
}
func (f *fakeCopyCaptureOps) clipboardOwnerProcessID() uint32 {
	f.calls = append(f.calls, "owner-pid")
	return f.ownerPID
}
func (f *fakeCopyCaptureOps) releaseTrigger(binding Binding) error {
	f.calls = append(f.calls, fmt.Sprintf("release:%d:%d", binding.Modifiers, binding.Key))
	if f.releaseError != nil {
		return f.releaseError
	}
	return nil
}
func (f *fakeCopyCaptureOps) verifyForeground(target uintptr) error {
	f.calls = append(f.calls, "verify-foreground")
	if f.foregroundError != nil {
		return f.foregroundError
	}
	if f.foreground != target {
		return errors.New("foreground target changed")
	}
	return nil
}
func (f *fakeCopyCaptureOps) sendCopy(target uintptr) error {
	f.calls = append(f.calls, "copy")
	f.target = target
	if f.fail == "copy" {
		return errors.New("input blocked")
	}
	return nil
}
func (f *fakeCopyCaptureOps) waitForChange(ctx context.Context, before uint32, timeout time.Duration) (bool, error) {
	f.calls = append(f.calls, "wait")
	if f.onWait != nil {
		f.onWait(ctx)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if timeout != 2*time.Second {
		return false, errors.New("unexpected timeout")
	}
	if f.waitError != nil {
		return false, f.waitError
	}
	if f.advanceSequence {
		f.current = before + 1
	}
	return f.changed, nil
}
func (f *fakeCopyCaptureOps) readClipboard(owner uintptr, sequence, processID uint32) (string, error) {
	f.calls = append(f.calls, "read")
	if f.current != sequence {
		return "", errCaptureStale
	}
	if f.ownerPID != processID {
		return "", errCaptureOwnerMismatch
	}
	if owner != 99 {
		return "", errors.New("bad owner")
	}
	if f.fail == "read" {
		return "", errors.New("unavailable")
	}
	text := f.captured
	if f.changeSequenceAfterRead {
		f.current++
	}
	if f.changeOwnerAfterRead {
		f.ownerPID = processID + 1
	}
	return text, nil
}
func (f *fakeCopyCaptureOps) restoreClipboard(owner uintptr, text string, present bool, sequence, processID uint32) (bool, error) {
	f.calls = append(f.calls, "restore")
	if owner != 99 || text != f.previous || present != f.previousPresent {
		return false, errors.New("bad snapshot")
	}
	if f.current != sequence || f.ownerPID != processID {
		return false, nil
	}
	if f.fail == "restore" {
		return false, errors.New("unavailable")
	}
	return true, nil
}

func freshCopyOps() *fakeCopyCaptureOps {
	return &fakeCopyCaptureOps{previous: "old clipboard", previousPresent: true, captured: "selected text", current: 41, targetPID: 12, ownerPID: 12, changed: true, advanceSequence: true, foreground: 7}
}

var defaultSaveBinding = Binding{Modifiers: modControl | modShift | modNoRepeat, Key: 'C'}

func TestCopySelectedTextAcceptsFreshTextAndRestoresClipboard(t *testing.T) {
	ops := freshCopyOps()
	got, restored, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
	if err != nil {
		t.Fatal(err)
	}
	if got != "selected text" {
		t.Fatalf("captured text = %q", got)
	}
	if !restored {
		t.Fatal("clipboard restoration was not reported")
	}
	if ops.target != 7 {
		t.Fatalf("copy target = %d, want 7", ops.target)
	}
	want := []string{"listener", "sequence", "snapshot", "sequence", "target-pid", "sequence", "release:16390:67", "verify-foreground", "copy", "wait", "sequence", "owner-pid", "sequence", "read", "restore", "close-listener"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
}

func TestCopySelectedTextRequiresConsentBeforeReplacingUnsupportedClipboard(t *testing.T) {
	ops := freshCopyOps()
	ops.fail = "snapshot"
	_, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
	if !errors.Is(err, errClipboardNotPreservable) {
		t.Fatalf("capture error = %v, want clipboard preservation consent", err)
	}
	if containsString(ops.calls, "copy") || containsString(ops.calls, "restore") {
		t.Fatalf("unsupported clipboard was changed before consent: %v", ops.calls)
	}
}

func TestCopySelectedTextWithConsentSkipsSnapshotAndReportsUnrestored(t *testing.T) {
	ops := freshCopyOps()
	got, restored, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	if got != "selected text" || restored {
		t.Fatalf("capture = %q, restored = %v; want fresh text with no restoration", got, restored)
	}
	if containsString(ops.calls, "snapshot") || containsString(ops.calls, "restore") {
		t.Fatalf("consented replacement attempted preservation: %v", ops.calls)
	}
	if !containsString(ops.calls, "copy") {
		t.Fatalf("consented replacement did not request exactly one copy: %v", ops.calls)
	}
}

func TestCopySelectedTextConsentStillRejectsUnrelatedClipboardWriter(t *testing.T) {
	ops := freshCopyOps()
	ops.ownerPID = 77
	_, restored, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, true)
	if !errors.Is(err, errCaptureOwnerMismatch) || restored {
		t.Fatalf("capture error = %v, restored = %v; want owner-mismatch failure and no restoration", err, restored)
	}
	targetPID, ownerPID, ok := captureClipboardOwnerMismatch(err)
	if !ok || targetPID != ops.targetPID || ownerPID != ops.ownerPID {
		t.Fatalf("owner mismatch details = (%d, %d, %v); want (%d, %d, true)", targetPID, ownerPID, ok, ops.targetPID, ops.ownerPID)
	}
	if containsString(ops.calls, "read") || containsString(ops.calls, "restore") {
		t.Fatalf("unrelated clipboard value was consumed: %v", ops.calls)
	}
}

func TestCaptureFailuresReportClipboardChangeWithoutReturningText(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		allowReplacement        bool
		prepare                 func(*fakeCopyCaptureOps)
		wantClipboardMayChanged bool
	}{
		{name: "release failure before copy", prepare: func(ops *fakeCopyCaptureOps) { ops.releaseError = errors.New("release failed") }},
		{name: "owner mismatch after copy", allowReplacement: true, prepare: func(ops *fakeCopyCaptureOps) { ops.ownerPID = 77 }, wantClipboardMayChanged: true},
		{name: "read failure after successful restoration", prepare: func(ops *fakeCopyCaptureOps) { ops.fail = "read" }},
		{name: "read failure without restoration", allowReplacement: true, prepare: func(ops *fakeCopyCaptureOps) { ops.fail = "read" }, wantClipboardMayChanged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := freshCopyOps()
			tc.prepare(ops)
			text, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, tc.allowReplacement)
			if err == nil || text != "" {
				t.Fatalf("capture = (%q, %v); want empty text and failure", text, err)
			}
			if got := captureClipboardMayHaveChanged(err); got != tc.wantClipboardMayChanged {
				t.Fatalf("clipboard may have changed = %v; want %v", got, tc.wantClipboardMayChanged)
			}
		})
	}
}

func TestCopySelectedTextReleasesConfiguredDefaultAndAlternateChords(t *testing.T) {
	for _, tc := range []struct {
		name    string
		binding Binding
		want    string
	}{
		{name: "default", binding: defaultSaveBinding, want: "release:16390:67"},
		{name: "alternate", binding: Binding{Modifiers: modAlt | modNoRepeat, Key: 0x77}, want: "release:16385:119"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := freshCopyOps()
			if _, _, err := copySelectedText(context.Background(), ops, 7, tc.binding, 2*time.Second, false); err != nil {
				t.Fatal(err)
			}
			if len(ops.calls) < 9 || ops.calls[6] != tc.want || ops.calls[7] != "verify-foreground" || ops.calls[8] != "copy" {
				t.Fatalf("save sequence = %v, want release, focus verification, then Ctrl+C", ops.calls)
			}
		})
	}
}

func TestCopySelectedTextFailsClosedBeforeCopyWhenReleaseOrFocusFails(t *testing.T) {
	for _, tc := range []struct {
		name       string
		release    error
		foreground error
		wantCheck  string
	}{
		{name: "release failure", release: errors.New("release denied"), wantCheck: "release:16390:67"},
		{name: "focus changed after release", foreground: errors.New("focus changed"), wantCheck: "verify-foreground"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := freshCopyOps()
			ops.releaseError = tc.release
			ops.foregroundError = tc.foreground
			_, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
			if err == nil {
				t.Fatal("expected capture to fail closed")
			}
			if !containsString(ops.calls, tc.wantCheck) || containsString(ops.calls, "copy") || containsString(ops.calls, "wait") || containsString(ops.calls, "restore") {
				t.Fatalf("unsafe copy sequence after %s failure: %v", tc.wantCheck, ops.calls)
			}
			if ops.calls[len(ops.calls)-1] != "close-listener" {
				t.Fatalf("listener was not closed: %v", ops.calls)
			}
		})
	}
}

func TestCopySelectedTextRejectsForegroundChangedAfterHotkey(t *testing.T) {
	ops := freshCopyOps()
	ops.foreground = 88
	_, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "foreground") {
		t.Fatalf("error = %v, want foreground failure", err)
	}
	if containsString(ops.calls, "copy") || containsString(ops.calls, "restore") {
		t.Fatalf("copy continued after target focus changed: %v", ops.calls)
	}
}

func TestTriggerKeyReleasesIncludeTriggerAndConfiguredModifiers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		binding Binding
		want    []uint16
	}{
		{name: "default", binding: defaultSaveBinding, want: []uint16{'C', 0xA2, 0xA3, 0xA0, 0xA1}},
		{name: "alternate", binding: Binding{Modifiers: modAlt | modWin | modNoRepeat, Key: 0x77}, want: []uint16{0x77, 0xA4, 0xA5, 0x5B, 0x5C}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputs, err := triggerKeyReleases(tc.binding)
			if err != nil {
				t.Fatal(err)
			}
			if len(inputs) != len(tc.want) {
				t.Fatalf("release count = %d, want %d", len(inputs), len(tc.want))
			}
			for i, event := range inputs {
				key := (*keyboardInput)(unsafe.Pointer(&event.Data[0]))
				wantFlags := uint32(keyUp)
				if requiresExtendedKey(tc.want[i]) {
					wantFlags |= 0x0001
				}
				if key.VirtualKey != tc.want[i] || key.Flags != wantFlags {
					t.Fatalf("release %d = key %x flags %x, want key %x flags %x", i, key.VirtualKey, key.Flags, tc.want[i], wantFlags)
				}
			}
		})
	}
}

func TestReleaseTriggerInputsRetriesPartialKeyUpAndFailsClosedOnRepeatedPartialDelivery(t *testing.T) {
	inputs, err := triggerKeyReleases(defaultSaveBinding)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = releaseTriggerInputs(func(got []input) (uintptr, error) {
		calls++
		if len(got) != len(inputs) {
			t.Fatalf("cleanup release count = %d, want %d", len(got), len(inputs))
		}
		if calls == 1 {
			return 1, errors.New("partial")
		}
		return uintptr(len(got)), nil
	}, inputs)
	if err != nil {
		t.Fatalf("complete idempotent key-up retry failed: %v", err)
	}
	if calls != 2 {
		t.Fatalf("send calls = %d, want 2", calls)
	}

	calls = 0
	err = releaseTriggerInputs(func(got []input) (uintptr, error) {
		calls++
		return 1, errors.New("partial")
	}, inputs)
	if err == nil || calls != 2 {
		t.Fatalf("repeated partial release err=%v calls=%d, want error after cleanup retry", err, calls)
	}
}

func TestSendCtrlCWithBalancesKeysAfterPartialSendInput(t *testing.T) {
	for _, tc := range []struct {
		inserted uintptr
		wantUp   []uint16
	}{
		{inserted: 0},
		{inserted: 1, wantUp: []uint16{virtualKeyCtrl}},
		{inserted: 2, wantUp: []uint16{'C', virtualKeyCtrl}},
		{inserted: 3, wantUp: []uint16{virtualKeyCtrl}},
	} {
		t.Run(fmt.Sprintf("inserted-%d", tc.inserted), func(t *testing.T) {
			calls := 0
			err := sendCtrlCWith(func(inputs []input) (uintptr, error) {
				calls++
				if calls == 1 {
					if len(inputs) != 4 {
						t.Fatalf("Ctrl+C sequence length = %d", len(inputs))
					}
					return tc.inserted, errors.New("partial")
				}
				if len(inputs) != len(tc.wantUp) {
					t.Fatalf("cleanup sequence length = %d, want %d", len(inputs), len(tc.wantUp))
				}
				for i, event := range inputs {
					key := (*keyboardInput)(unsafe.Pointer(&event.Data[0]))
					if key.VirtualKey != tc.wantUp[i] || key.Flags&keyUp == 0 {
						t.Fatalf("cleanup event %d = key %x flags %x, want key-up %x", i, key.VirtualKey, key.Flags, tc.wantUp[i])
					}
				}
				return uintptr(len(inputs)), nil
			})
			if err == nil {
				t.Fatal("partial Ctrl+C send unexpectedly succeeded")
			}
			wantCalls := 1
			if len(tc.wantUp) > 0 {
				wantCalls = 2
			}
			if calls != wantCalls {
				t.Fatalf("SendInput calls = %d, want %d", calls, wantCalls)
			}
		})
	}
}

func TestCopySelectedTextRejectsClipboardChangeDuringSnapshot(t *testing.T) {
	ops := freshCopyOps()
	ops.changeDuringSnapshot = true
	_, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
	if !errors.Is(err, errCaptureStale) {
		t.Fatalf("error = %v, want stale clipboard", err)
	}
	if containsString(ops.calls, "copy") || containsString(ops.calls, "restore") {
		t.Fatalf("clipboard changed during snapshot but copy/restore continued: %v", ops.calls)
	}
	if ops.calls[len(ops.calls)-1] != "close-listener" {
		t.Fatalf("listener not cleaned up: %v", ops.calls)
	}
}

func TestCopySelectedTextRejectsUnverifiableClipboardSequence(t *testing.T) {
	ops := freshCopyOps()
	ops.current = 0
	_, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
	if !errors.Is(err, errCaptureUnsupported) {
		t.Fatalf("error = %v, want unsupported clipboard state", err)
	}
	if containsString(ops.calls, "snapshot") || containsString(ops.calls, "copy") || containsString(ops.calls, "restore") {
		t.Fatalf("capture continued without a verifiable sequence: %v", ops.calls)
	}
}

func TestCopySelectedTextSkipsRestoreAfterNewClipboardWrite(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		changeSequence, changeOwner bool
	}{
		{name: "new sequence, same owner", changeSequence: true},
		{name: "new owner", changeOwner: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := freshCopyOps()
			ops.changeSequenceAfterRead = tc.changeSequence
			ops.changeOwnerAfterRead = tc.changeOwner
			got, restored, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
			if err != nil {
				t.Fatal(err)
			}
			if got != "selected text" {
				t.Fatalf("captured text = %q", got)
			}
			if restored {
				t.Fatal("newer clipboard write was reported as restored")
			}
			if tc.changeSequence && (ops.current != 43 || ops.ownerPID != ops.targetPID) {
				t.Fatalf("new sequence was changed during skipped restore: sequence=%d owner=%d", ops.current, ops.ownerPID)
			}
			if tc.changeOwner && (ops.current != 42 || ops.ownerPID != ops.targetPID+1) {
				t.Fatalf("new owner was changed during skipped restore: sequence=%d owner=%d", ops.current, ops.ownerPID)
			}
			if !containsString(ops.calls, "restore") {
				t.Fatalf("conditional restore was not attempted: %v", ops.calls)
			}
			if ops.calls[len(ops.calls)-1] != "close-listener" {
				t.Fatalf("listener not cleaned up: %v", ops.calls)
			}
		})
	}
}

func TestCopySelectedTextRejectsStaleClipboardAndTimeout(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		changed, advanceSequence bool
		wantErr                  error
	}{
		{name: "timeout", wantErr: context.DeadlineExceeded},
		{name: "unchanged notification", changed: true, wantErr: errCaptureStale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := freshCopyOps()
			ops.changed, ops.advanceSequence = tc.changed, tc.advanceSequence
			_, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), "old clipboard") || strings.Contains(err.Error(), "selected text") {
				t.Fatalf("error exposes clipboard text: %v", err)
			}
			if containsString(ops.calls, "read") || containsString(ops.calls, "restore") {
				t.Fatalf("stale value was read or clipboard restored: %v", ops.calls)
			}
		})
	}
}

func TestCopySelectedTextHonorsCancellationBeforeNativeWork(t *testing.T) {
	ops := freshCopyOps()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := copySelectedText(ctx, ops, 7, defaultSaveBinding, time.Second, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want cancellation", err)
	}
	if len(ops.calls) != 0 {
		t.Fatalf("native work ran after cancellation: %v", ops.calls)
	}
}

func TestCopySelectedTextCleansUpWhenCancelledDuringWait(t *testing.T) {
	ops := freshCopyOps()
	ctx, cancel := context.WithCancel(context.Background())
	ops.onWait = func(context.Context) { cancel() }
	_, _, err := copySelectedText(ctx, ops, 7, defaultSaveBinding, time.Second, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want cancellation", err)
	}
	if ops.calls[len(ops.calls)-1] != "close-listener" {
		t.Fatalf("listener not cleaned up after cancellation: %v", ops.calls)
	}
	if containsString(ops.calls, "read") || containsString(ops.calls, "restore") {
		t.Fatalf("clipboard was read or changed after cancellation: %v", ops.calls)
	}
}

func TestCopySelectedTextRejectsUnrelatedClipboardWriter(t *testing.T) {
	ops := freshCopyOps()
	ops.ownerPID = 77
	_, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
	if !errors.Is(err, errCaptureOwnerMismatch) {
		t.Fatalf("error = %v, want clipboard-owner mismatch", err)
	}
	if containsString(ops.calls, "read") || containsString(ops.calls, "restore") {
		t.Fatalf("unrelated clipboard value was read/restored: %v", ops.calls)
	}
}

func TestCopySelectedTextRestoresClipboardForEmptyStateAndEmptyCapture(t *testing.T) {
	ops := freshCopyOps()
	ops.previous, ops.previousPresent, ops.captured = "", false, ""
	_, restored, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "no selected text") {
		t.Fatalf("error = %v", err)
	}
	if !containsString(ops.calls, "restore") || !restored {
		t.Fatalf("empty clipboard/capture state was not restored: %v", ops.calls)
	}
}

func TestCopySelectedTextFailurePathsCleanUpAndDoNotExposeText(t *testing.T) {
	for _, stage := range []string{"snapshot", "copy", "read", "restore", "wait"} {
		t.Run(stage, func(t *testing.T) {
			ops := freshCopyOps()
			ops.fail = stage
			if stage == "wait" {
				ops.waitError = errors.New("listener failed")
			}
			_, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 2*time.Second, false)
			if err == nil {
				t.Fatal("expected error")
			}
			if strings.Contains(err.Error(), "old clipboard") || strings.Contains(err.Error(), "selected text") {
				t.Fatalf("error exposes sensitive text: %v", err)
			}
			if ops.calls[len(ops.calls)-1] != "close-listener" {
				t.Fatalf("listener not cleaned up: %v", ops.calls)
			}
			if stage == "read" && !containsString(ops.calls, "restore") {
				t.Fatalf("prior clipboard was not restored after a failed read: %v", ops.calls)
			}
		})
	}
}

func TestCopySelectedTextRejectsInvalidTargetAndTimeout(t *testing.T) {
	ops := freshCopyOps()
	if _, _, err := copySelectedText(context.Background(), ops, 0, defaultSaveBinding, time.Second, false); err == nil {
		t.Fatal("zero target accepted")
	}
	if _, _, err := copySelectedText(context.Background(), ops, 7, defaultSaveBinding, 0, false); err == nil {
		t.Fatal("zero timeout accepted")
	}
	if len(ops.calls) != 0 {
		t.Fatalf("native operations ran before validation: %v", ops.calls)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
