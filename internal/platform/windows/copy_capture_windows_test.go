//go:build windows

package windows

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeCopyCaptureOps struct {
	calls           []string
	target          uintptr
	previous        string
	previousPresent bool
	captured        string
	current         uint32
	targetPID       uint32
	ownerPID        uint32
	changed         bool
	advanceSequence bool
	fail            string
	waitError       error
	onWait          func(context.Context)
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
		return "", false, errors.New("unsupported clipboard")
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
func (f *fakeCopyCaptureOps) readClipboard(owner uintptr) (string, error) {
	f.calls = append(f.calls, "read")
	if owner != 99 {
		return "", errors.New("bad owner")
	}
	if f.fail == "read" {
		return "", errors.New("unavailable")
	}
	return f.captured, nil
}
func (f *fakeCopyCaptureOps) restoreClipboard(owner uintptr, text string, present bool) error {
	f.calls = append(f.calls, "restore")
	if owner != 99 || text != f.previous || present != f.previousPresent {
		return errors.New("bad snapshot")
	}
	if f.fail == "restore" {
		return errors.New("unavailable")
	}
	return nil
}

func freshCopyOps() *fakeCopyCaptureOps {
	return &fakeCopyCaptureOps{previous: "old clipboard", previousPresent: true, captured: "selected text", current: 41, targetPID: 12, ownerPID: 12, changed: true, advanceSequence: true}
}

func TestCopySelectedTextAcceptsFreshTextAndRestoresClipboard(t *testing.T) {
	ops := freshCopyOps()
	got, restored, err := copySelectedText(context.Background(), ops, 7, 2*time.Second)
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
	want := []string{"listener", "snapshot", "target-pid", "sequence", "copy", "wait", "sequence", "owner-pid", "read", "restore", "close-listener"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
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
			_, _, err := copySelectedText(context.Background(), ops, 7, 2*time.Second)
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
	_, _, err := copySelectedText(ctx, ops, 7, time.Second)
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
	_, _, err := copySelectedText(ctx, ops, 7, time.Second)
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
	_, _, err := copySelectedText(context.Background(), ops, 7, 2*time.Second)
	if !errors.Is(err, errCaptureStale) {
		t.Fatalf("error = %v, want stale capture", err)
	}
	if containsString(ops.calls, "read") || containsString(ops.calls, "restore") {
		t.Fatalf("unrelated clipboard value was read/restored: %v", ops.calls)
	}
}

func TestCopySelectedTextRestoresClipboardForEmptyStateAndEmptyCapture(t *testing.T) {
	ops := freshCopyOps()
	ops.previous, ops.previousPresent, ops.captured = "", false, ""
	_, _, err := copySelectedText(context.Background(), ops, 7, 2*time.Second)
	if err == nil || !strings.Contains(err.Error(), "no selected text") {
		t.Fatalf("error = %v", err)
	}
	if !containsString(ops.calls, "restore") {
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
			_, _, err := copySelectedText(context.Background(), ops, 7, 2*time.Second)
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
	if _, _, err := copySelectedText(context.Background(), ops, 0, time.Second); err == nil {
		t.Fatal("zero target accepted")
	}
	if _, _, err := copySelectedText(context.Background(), ops, 7, 0); err == nil {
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
