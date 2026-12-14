//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	winapi "golang.org/x/sys/windows"
	"pasteslot/internal/platform"
)

const (
	wmClipboardUpdate = 0x031D
	wmTimer           = 0x0113
	wmCaptureCancel   = 0x8001
	copyTimerID       = 1
	defaultCopyWait   = 3 * time.Second
)

var (
	addClipboardListenerProc     = user32Paste.NewProc("AddClipboardFormatListener")
	removeClipboardListenerProc  = user32Paste.NewProc("RemoveClipboardFormatListener")
	clipboardSequenceProc        = user32Paste.NewProc("GetClipboardSequenceNumber")
	setTimerProc                 = user32Paste.NewProc("SetTimer")
	killTimerProc                = user32Paste.NewProc("KillTimer")
	getClipboardOwnerProc        = user32Paste.NewProc("GetClipboardOwner")
	getWindowThreadProcessIDProc = user32Paste.NewProc("GetWindowThreadProcessId")
	postCopyMessageProc          = user32Paste.NewProc("PostMessageW")
	errCaptureStale              = errors.New("capture result is stale")
	errCaptureUnsupported        = errors.New("clipboard format is unsupported")
)

type copyCaptureOps interface {
	createListener() (uintptr, func(), error)
	snapshotClipboard(owner uintptr) (string, bool, error)
	sequence() uint32
	targetProcessID(target uintptr) (uint32, error)
	clipboardOwnerProcessID() uint32
	sendCopy(target uintptr) error
	waitForChange(ctx context.Context, before uint32, timeout time.Duration) (bool, error)
	readClipboard(owner uintptr, sequence, processID uint32) (string, error)
	restoreClipboard(owner uintptr, text string, present bool, sequence, processID uint32) (bool, error)
}

func copySelectedText(ctx context.Context, ops copyCaptureOps, target uintptr, timeout time.Duration) (string, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if target == 0 {
		return "", false, errors.New("copy target is no longer available")
	}
	if timeout <= 0 {
		return "", false, errors.New("copy capture timeout must be positive")
	}
	owner, closeListener, err := ops.createListener()
	if err != nil {
		return "", false, fmt.Errorf("prepare clipboard listener: %w", err)
	}
	defer closeListener()

	beforeSnapshot := ops.sequence()
	if beforeSnapshot == 0 {
		return "", false, errCaptureUnsupported
	}
	previous, previousPresent, err := ops.snapshotClipboard(owner)
	if err != nil {
		return "", false, fmt.Errorf("clipboard cannot be safely preserved: %w", err)
	}
	snapshotSequence := ops.sequence()
	if snapshotSequence == 0 || snapshotSequence != beforeSnapshot {
		return "", false, errCaptureStale
	}
	targetPID, err := ops.targetProcessID(target)
	if err != nil {
		return "", false, fmt.Errorf("copy target is no longer available: %w", err)
	}
	before := ops.sequence()
	if before == 0 || before != snapshotSequence {
		return "", false, errCaptureStale
	}
	if err := ops.sendCopy(target); err != nil {
		return "", false, fmt.Errorf("request copy from target: %w", err)
	}
	changed, err := ops.waitForChange(ctx, before, timeout)
	if err != nil {
		return "", false, fmt.Errorf("wait for copied text: %w", err)
	}
	if !changed {
		return "", false, context.DeadlineExceeded
	}
	if ops.sequence() == before {
		return "", false, errCaptureStale
	}
	if ownerPID := ops.clipboardOwnerProcessID(); ownerPID == 0 || ownerPID != targetPID {
		return "", false, errCaptureStale
	}
	capturedSequence := ops.sequence()
	if capturedSequence == 0 || capturedSequence == before {
		return "", false, errCaptureStale
	}
	captured, readErr := ops.readClipboard(owner, capturedSequence, targetPID)
	if errors.Is(readErr, errCaptureStale) {
		return "", false, errCaptureStale
	}
	restored, restoreErr := ops.restoreClipboard(owner, previous, previousPresent, capturedSequence, targetPID)
	if readErr != nil && restoreErr != nil {
		return "", false, errors.Join(fmt.Errorf("read freshly copied text: %w", readErr), fmt.Errorf("restore prior clipboard contents: %w", restoreErr))
	}
	if readErr != nil {
		return "", false, fmt.Errorf("read freshly copied text: %w", readErr)
	}
	if restoreErr != nil {
		return "", false, fmt.Errorf("text was captured, but prior clipboard contents could not be restored: %w", restoreErr)
	}
	if captured == "" {
		return "", restored, errors.New("copy produced no selected text")
	}
	return captured, restored, nil
}

func (f *ForegroundAdapter) CaptureSelectedText(ctx context.Context, token platform.TargetToken) (platform.CaptureResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := contextFailure(ctx, platform.CapabilityCapture, "capture"); err != nil {
		return platform.CaptureResult{}, err
	}
	target, err := f.registry.resolve(token)
	if err != nil {
		return platform.CaptureResult{}, platformFailure(platform.CapabilityCapture, "capture", platform.FailureStale)
	}
	text, restored, err := copySelectedText(ctx, &nativeCopyCaptureOps{}, target, defaultCopyWait)
	if err != nil {
		kind := platform.FailureFailed
		if errors.Is(err, context.DeadlineExceeded) {
			kind = platform.FailureTimeout
		}
		if errors.Is(err, context.Canceled) {
			kind = platform.FailureCancelled
		}
		if errors.Is(err, errCaptureStale) {
			kind = platform.FailureStale
		}
		if errors.Is(err, errCaptureUnsupported) {
			kind = platform.FailureUnsupported
		}
		return platform.CaptureResult{}, platformFailure(platform.CapabilityCapture, "capture", kind)
	}
	return platform.CaptureResult{Text: text, ClipboardRestored: restored}, nil
}

type nativeCopyCaptureOps struct {
	window uintptr
}

func (o *nativeCopyCaptureOps) createListener() (uintptr, func(), error) {
	runtime.LockOSThread()
	className, _ := winapi.UTF16PtrFromString("STATIC")
	// CreateWindowExW takes hWndParent as argument 9; HWND_MESSAGE is -3.
	window, _, callErr := createWindowExProc.Call(
		0, uintptr(unsafe.Pointer(className)), 0, 0,
		0, 0, 0, 0,
		^uintptr(2), 0, 0, 0,
	)
	if window == 0 {
		runtime.UnlockOSThread()
		return 0, nil, nativeCallError("CreateWindowExW clipboard listener", callErr)
	}
	o.window = window
	r, _, callErr := addClipboardListenerProc.Call(window)
	if r == 0 {
		destroyWindowProc.Call(window)
		runtime.UnlockOSThread()
		return 0, nil, nativeCallError("AddClipboardFormatListener", callErr)
	}
	return window, func() {
		removeClipboardListenerProc.Call(window)
		destroyWindowProc.Call(window)
		runtime.UnlockOSThread()
	}, nil
}

func (*nativeCopyCaptureOps) snapshotClipboard(owner uintptr) (string, bool, error) {
	if err := openClipboard(owner); err != nil {
		return "", false, err
	}
	defer closeClipboard()
	format, _, _ := enumClipboardProc.Call(0)
	if format == 0 {
		return "", false, nil
	}
	for format != 0 {
		if format != cfUnicodeText {
			return "", false, errCaptureUnsupported
		}
		format, _, _ = enumClipboardProc.Call(format)
	}
	text, err := readUnicodeClipboard()
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}

func (*nativeCopyCaptureOps) sequence() uint32 {
	value, _, _ := clipboardSequenceProc.Call()
	return uint32(value)
}

func (*nativeCopyCaptureOps) targetProcessID(target uintptr) (uint32, error) {
	var processID uint32
	threadID, _, callErr := getWindowThreadProcessIDProc.Call(target, uintptr(unsafe.Pointer(&processID)))
	if threadID == 0 || processID == 0 {
		return 0, nativeCallError("GetWindowThreadProcessId target", callErr)
	}
	return processID, nil
}

func (*nativeCopyCaptureOps) clipboardOwnerProcessID() uint32 {
	owner, _, _ := getClipboardOwnerProc.Call()
	if owner == 0 {
		return 0
	}
	var processID uint32
	if threadID, _, _ := getWindowThreadProcessIDProc.Call(owner, uintptr(unsafe.Pointer(&processID))); threadID == 0 {
		return 0
	}
	return processID
}

func (o *nativeCopyCaptureOps) sendCopy(target uintptr) error {
	if o.window == 0 || target == 0 {
		return errors.New("copy target or listener is unavailable")
	}
	if uintptr(winapi.GetForegroundWindow()) != target {
		return errors.New("copy target is no longer foreground")
	}
	return sendCtrlC()
}

func (o *nativeCopyCaptureOps) waitForChange(ctx context.Context, before uint32, timeout time.Duration) (bool, error) {
	milliseconds := timeout.Milliseconds()
	if milliseconds < 1 {
		milliseconds = 1
	}
	timer, _, callErr := setTimerProc.Call(o.window, copyTimerID, uintptr(milliseconds), 0)
	if timer == 0 {
		return false, nativeCallError("SetTimer clipboard timeout", callErr)
	}
	defer killTimerProc.Call(o.window, timer)
	stopCancel := context.AfterFunc(ctx, func() { postCopyMessageProc.Call(o.window, wmCaptureCancel, 0, 0) })
	defer stopCancel()
	for {
		var msg message
		result, _, callErr := getMessageProc.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		signed := int32(uint32(result))
		if signed == -1 {
			return false, nativeCallError("GetMessageW clipboard update", callErr)
		}
		if signed == 0 {
			return false, errors.New("clipboard listener was closed")
		}
		if msg.message == wmTimer && msg.wParam == timer {
			return false, nil
		}
		if msg.message == wmCaptureCancel {
			return false, ctx.Err()
		}
		if msg.message == wmClipboardUpdate && o.sequence() != before {
			return true, nil
		}
	}
}

func (o *nativeCopyCaptureOps) readClipboard(owner uintptr, sequence, processID uint32) (string, error) {
	if err := openClipboard(owner); err != nil {
		return "", err
	}
	defer closeClipboard()
	if o.sequence() != sequence || o.clipboardOwnerProcessID() != processID {
		return "", errCaptureStale
	}
	text, err := readUnicodeClipboard()
	if err != nil {
		return "", err
	}
	if o.sequence() != sequence || o.clipboardOwnerProcessID() != processID {
		return "", errCaptureStale
	}
	return text, nil
}

func (o *nativeCopyCaptureOps) restoreClipboard(owner uintptr, text string, present bool, sequence, processID uint32) (bool, error) {
	if err := openClipboard(owner); err != nil {
		return false, err
	}
	defer closeClipboard()
	// OpenClipboard excludes other writers. Check while holding it so a newer
	// clipboard value cannot be overwritten between validation and restoration.
	if sequence == 0 || o.sequence() != sequence || o.clipboardOwnerProcessID() != processID {
		return false, nil
	}
	if present {
		if err := writeUnicodeClipboard(text); err != nil {
			return false, err
		}
		return true, nil
	}
	r, _, callErr := emptyClipboardProc.Call()
	if r == 0 {
		return false, nativeCallError("EmptyClipboard prior empty state", callErr)
	}
	return true, nil
}

func sendCtrlC() error {
	inputs := [4]input{{Type: inputKeyboard}, {Type: inputKeyboard}, {Type: inputKeyboard}, {Type: inputKeyboard}}
	inputs[0].setKey(virtualKeyCtrl, 0)
	inputs[1].setKey(0x43, 0)
	inputs[2].setKey(0x43, keyUp)
	inputs[3].setKey(virtualKeyCtrl, keyUp)
	r, _, callErr := sendInputProc.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	if r == uintptr(len(inputs)) {
		return nil
	}
	release := [2]input{{Type: inputKeyboard}, {Type: inputKeyboard}}
	release[0].setKey(0x43, keyUp)
	release[1].setKey(virtualKeyCtrl, keyUp)
	sendInputProc.Call(uintptr(len(release)), uintptr(unsafe.Pointer(&release[0])), unsafe.Sizeof(release[0]))
	if callErr == syscall.Errno(0) {
		callErr = winapi.GetLastError()
	}
	if callErr == syscall.Errno(0) {
		callErr = errors.New("injected copy input was incomplete")
	}
	return fmt.Errorf("SendInput inserted %d of %d copy events: %w", r, len(inputs), callErr)
}
