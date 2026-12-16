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
	errClipboardNotPreservable   = errors.New("clipboard cannot be safely preserved")
	errCaptureOwnerMismatch      = errors.New("clipboard owner does not match the selected target")
)

type captureOperationError struct {
	cause                   error
	clipboardMayHaveChanged bool
	stage                   platform.FailureStage
	targetProcessID         uint32
	clipboardOwnerProcessID uint32
}

func (e *captureOperationError) Error() string { return e.cause.Error() }
func (e *captureOperationError) Unwrap() error { return e.cause }

func markClipboardMayHaveChanged(err error, changed bool) error {
	if err == nil {
		return nil
	}
	var captureErr *captureOperationError
	if errors.As(err, &captureErr) {
		captureErr.clipboardMayHaveChanged = captureErr.clipboardMayHaveChanged || changed
		return captureErr
	}
	return &captureOperationError{cause: err, clipboardMayHaveChanged: changed}
}

func markCaptureStage(err error, stage platform.FailureStage) error {
	if err == nil {
		return nil
	}
	var captureErr *captureOperationError
	if errors.As(err, &captureErr) {
		if captureErr.stage == "" {
			captureErr.stage = stage
		}
		return captureErr
	}
	return &captureOperationError{cause: err, stage: stage}
}

func captureFailureStage(err error) platform.FailureStage {
	var captureErr *captureOperationError
	if !errors.As(err, &captureErr) {
		return ""
	}
	return captureErr.stage
}

func markClipboardOwnerMismatch(targetProcessID, clipboardOwnerProcessID uint32) error {
	return &captureOperationError{
		cause:                   errCaptureOwnerMismatch,
		clipboardMayHaveChanged: true,
		stage:                   platform.FailureStageClipboardOwner,
		targetProcessID:         targetProcessID,
		clipboardOwnerProcessID: clipboardOwnerProcessID,
	}
}

func captureClipboardMayHaveChanged(err error) bool {
	var captureErr *captureOperationError
	return errors.As(err, &captureErr) && captureErr.clipboardMayHaveChanged
}

func captureClipboardOwnerMismatch(err error) (targetProcessID, clipboardOwnerProcessID uint32, ok bool) {
	var captureErr *captureOperationError
	if !errors.As(err, &captureErr) || !errors.Is(err, errCaptureOwnerMismatch) {
		return 0, 0, false
	}
	return captureErr.targetProcessID, captureErr.clipboardOwnerProcessID, true
}

type copyCaptureOps interface {
	createListener() (uintptr, func(), error)
	snapshotClipboard(owner uintptr) (string, bool, error)
	sequence() uint32
	targetProcessID(target uintptr) (uint32, error)
	clipboardOwnerProcessID() uint32
	releaseTrigger(binding Binding) error
	verifyForeground(target uintptr) error
	sendCopy(target uintptr) error
	waitForChange(ctx context.Context, before uint32, timeout time.Duration) (bool, error)
	readClipboard(owner uintptr, sequence, processID uint32) (string, error)
	restoreClipboard(owner uintptr, text string, present bool, sequence, processID uint32) (bool, error)
}

func copySelectedText(ctx context.Context, ops copyCaptureOps, target uintptr, binding Binding, timeout time.Duration, allowClipboardReplacement bool) (capturedText string, clipboardRestored bool, err error) {
	stage := platform.FailureStageTargetResolution
	defer func() {
		if err != nil {
			err = markCaptureStage(err, stage)
		}
	}()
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
	stage = platform.FailureStageClipboardListener
	owner, closeListener, err := ops.createListener()
	if err != nil {
		return "", false, fmt.Errorf("prepare clipboard listener: %w", err)
	}
	defer closeListener()

	stage = platform.FailureStageClipboardSequence
	beforeSnapshot := ops.sequence()
	if beforeSnapshot == 0 {
		return "", false, errCaptureUnsupported
	}
	var previous string
	var previousPresent bool
	snapshotSequence := beforeSnapshot
	if !allowClipboardReplacement {
		stage = platform.FailureStageClipboardSnapshot
		previous, previousPresent, err = ops.snapshotClipboard(owner)
		if err != nil {
			if errors.Is(err, errClipboardNotPreservable) {
				return "", false, fmt.Errorf("clipboard cannot be safely preserved: %w", err)
			}
			return "", false, fmt.Errorf("snapshot clipboard: %w", err)
		}
		stage = platform.FailureStageClipboardSequence
		snapshotSequence = ops.sequence()
		if snapshotSequence == 0 || snapshotSequence != beforeSnapshot {
			return "", false, errCaptureStale
		}
	}
	stage = platform.FailureStageTargetResolution
	targetPID, err := ops.targetProcessID(target)
	if err != nil {
		return "", false, fmt.Errorf("copy target is no longer available: %w", err)
	}
	stage = platform.FailureStageClipboardSequence
	before := ops.sequence()
	if before == 0 || before != snapshotSequence {
		return "", false, errCaptureStale
	}
	stage = platform.FailureStageShortcutRelease
	if err := ops.releaseTrigger(binding); err != nil {
		return "", false, fmt.Errorf("release save shortcut keys: %w", err)
	}
	stage = platform.FailureStageForegroundCheck
	if err := ops.verifyForeground(target); err != nil {
		return "", false, fmt.Errorf("copy target is no longer foreground: %w", err)
	}
	stage = platform.FailureStageCopyInput
	if err := ops.sendCopy(target); err != nil {
		return "", false, markClipboardMayHaveChanged(fmt.Errorf("request copy from target: %w", err), true)
	}
	stage = platform.FailureStageClipboardWait
	changed, err := ops.waitForChange(ctx, before, timeout)
	if err != nil {
		return "", false, markClipboardMayHaveChanged(fmt.Errorf("wait for copied text: %w", err), true)
	}
	if !changed {
		return "", false, markClipboardMayHaveChanged(context.DeadlineExceeded, true)
	}
	stage = platform.FailureStageClipboardSequence
	if ops.sequence() == before {
		return "", false, markClipboardMayHaveChanged(errCaptureStale, true)
	}
	stage = platform.FailureStageClipboardOwner
	if ownerPID := ops.clipboardOwnerProcessID(); ownerPID == 0 || ownerPID != targetPID {
		return "", false, markClipboardOwnerMismatch(targetPID, ownerPID)
	}
	stage = platform.FailureStageClipboardSequence
	capturedSequence := ops.sequence()
	if capturedSequence == 0 || capturedSequence == before {
		return "", false, markClipboardMayHaveChanged(errCaptureStale, true)
	}
	stage = platform.FailureStageClipboardRead
	captured, readErr := ops.readClipboard(owner, capturedSequence, targetPID)
	if errors.Is(readErr, errCaptureStale) {
		return "", false, markClipboardMayHaveChanged(errCaptureStale, true)
	}
	if errors.Is(readErr, errCaptureOwnerMismatch) {
		return "", false, markClipboardMayHaveChanged(readErr, true)
	}
	var restored bool
	var restoreErr error
	if !allowClipboardReplacement {
		stage = platform.FailureStageClipboardRestore
		restored, restoreErr = ops.restoreClipboard(owner, previous, previousPresent, capturedSequence, targetPID)
	}
	if readErr != nil && restoreErr != nil {
		return "", false, markClipboardMayHaveChanged(errors.Join(fmt.Errorf("read freshly copied text: %w", readErr), fmt.Errorf("restore prior clipboard contents: %w", restoreErr)), true)
	}
	if readErr != nil {
		return "", false, markClipboardMayHaveChanged(fmt.Errorf("read freshly copied text: %w", readErr), allowClipboardReplacement || !restored)
	}
	if restoreErr != nil {
		return "", false, markClipboardMayHaveChanged(fmt.Errorf("text was captured, but prior clipboard contents could not be restored: %w", restoreErr), true)
	}
	if captured == "" {
		stage = platform.FailureStageNoSelection
		return "", restored, markClipboardMayHaveChanged(errors.New("copy produced no selected text"), !restored)
	}
	return captured, restored, nil
}

func (f *ForegroundAdapter) CaptureSelectedText(ctx context.Context, token platform.TargetToken, options platform.CaptureOptions) (platform.CaptureResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := contextFailure(ctx, platform.CapabilityCapture, "capture"); err != nil {
		return platform.CaptureResult{}, err
	}
	target, err := f.registry.resolve(token)
	if err != nil {
		return platform.CaptureResult{}, &platform.Failure{Capability: platform.CapabilityCapture, Operation: "capture", Kind: platform.FailureStale, Stage: platform.FailureStageTargetResolution}
	}
	binding, ok := f.lookupSaveBinding(token)
	if !ok {
		return platform.CaptureResult{}, &platform.Failure{Capability: platform.CapabilityCapture, Operation: "capture", Kind: platform.FailureStale, Stage: platform.FailureStageTargetResolution}
	}
	text, restored, err := copySelectedText(ctx, &nativeCopyCaptureOps{}, target, binding, defaultCopyWait, options.AllowClipboardReplacement)
	if !errors.Is(err, errClipboardNotPreservable) {
		f.takeSaveBinding(token)
	}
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
		if errors.Is(err, errCaptureOwnerMismatch) {
			kind = platform.FailureClipboardOwnerMismatch
		}
		if errors.Is(err, errCaptureUnsupported) {
			kind = platform.FailureUnsupported
		}
		if errors.Is(err, errClipboardNotPreservable) {
			kind = platform.FailureClipboardNotPreservable
		}
		result := platform.CaptureResult{ClipboardMayHaveChanged: captureClipboardMayHaveChanged(err)}
		failure := &platform.Failure{Capability: platform.CapabilityCapture, Operation: "capture", Kind: kind, Stage: captureFailureStage(err)}
		if targetPID, ownerPID, ok := captureClipboardOwnerMismatch(err); ok {
			failure.TargetProcessID = targetPID
			failure.ClipboardOwnerProcessID = ownerPID
		}
		return result, failure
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
			return "", false, errClipboardNotPreservable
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
	return sendCtrlC()
}

func (*nativeCopyCaptureOps) verifyForeground(target uintptr) error {
	if target == 0 || uintptr(winapi.GetForegroundWindow()) != target {
		return errors.New("copy target is no longer foreground")
	}
	return nil
}

func (*nativeCopyCaptureOps) releaseTrigger(binding Binding) error {
	inputs, err := triggerKeyReleases(binding)
	if err != nil {
		return err
	}
	return releaseTriggerInputs(sendNativeCopyInputs, inputs)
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
		return "", markCaptureStage(err, platform.FailureStageClipboardOpen)
	}
	defer closeClipboard()
	if o.sequence() != sequence {
		return "", errCaptureStale
	}
	ownerPID := o.clipboardOwnerProcessID()
	if ownerPID != processID {
		return "", markClipboardOwnerMismatch(processID, ownerPID)
	}
	text, err := readUnicodeClipboard()
	if err != nil {
		return "", err
	}
	if o.sequence() != sequence {
		return "", errCaptureStale
	}
	ownerPID = o.clipboardOwnerProcessID()
	if ownerPID != processID {
		return "", markClipboardOwnerMismatch(processID, ownerPID)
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

func sendNativeCopyInputs(inputs []input) (uintptr, error) {
	if len(inputs) == 0 {
		return 0, nil
	}
	r, _, callErr := sendInputProc.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	if r == uintptr(len(inputs)) {
		return r, nil
	}
	if callErr == syscall.Errno(0) {
		callErr = winapi.GetLastError()
	}
	if callErr == syscall.Errno(0) {
		callErr = errors.New("injected key events were incomplete")
	}
	return r, fmt.Errorf("SendInput inserted %d of %d key events: %w", r, len(inputs), callErr)
}

type copyInputSendFunc func([]input) (uintptr, error)

func triggerKeyReleases(binding Binding) ([]input, error) {
	if binding.Key == 0 {
		return nil, errors.New("save shortcut has no trigger key")
	}
	keys := []uint16{uint16(binding.Key)}
	if binding.Modifiers&modControl != 0 {
		keys = append(keys, 0xA2, 0xA3)
	}
	if binding.Modifiers&modShift != 0 {
		keys = append(keys, 0xA0, 0xA1)
	}
	if binding.Modifiers&modAlt != 0 {
		keys = append(keys, 0xA4, 0xA5)
	}
	if binding.Modifiers&modWin != 0 {
		keys = append(keys, 0x5B, 0x5C)
	}
	inputs := make([]input, len(keys))
	for i, key := range keys {
		inputs[i].Type = inputKeyboard
		flags := uint32(keyUp)
		if requiresExtendedKey(key) {
			flags |= 0x0001 // KEYEVENTF_EXTENDEDKEY for right-side and navigation keys.
		}
		inputs[i].setKey(key, flags)
	}
	return inputs, nil
}

func requiresExtendedKey(key uint16) bool {
	switch key {
	case 0x5B, 0x5C, 0xA3, 0xA5, // right Ctrl/Alt and Windows keys
		0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, // navigation cluster
		0x2D, 0x2E: // Insert and Delete
		return true
	default:
		return false
	}
}

func releaseTriggerInputs(send copyInputSendFunc, inputs []input) error {
	inserted, sendErr := send(inputs)
	if inserted == uintptr(len(inputs)) {
		return nil
	}
	if inserted > uintptr(len(inputs)) {
		inserted = uintptr(len(inputs))
	}
	// Reissue all key-up events as idempotent cleanup for any partial delivery.
	cleaned, cleanupErr := send(inputs)
	if cleaned == uintptr(len(inputs)) {
		return nil
	}
	if cleaned > uintptr(len(inputs)) {
		cleaned = uintptr(len(inputs))
	}
	if sendErr == nil {
		sendErr = errors.New("save shortcut key release was incomplete")
	}
	if cleanupErr == nil {
		cleanupErr = errors.New("save shortcut key release cleanup was incomplete")
	}
	return errors.Join(
		fmt.Errorf("SendInput released %d of %d save shortcut keys: %w", inserted, len(inputs), sendErr),
		fmt.Errorf("SendInput cleanup released %d of %d save shortcut keys: %w", cleaned, len(inputs), cleanupErr),
	)
}

func sendCtrlC() error {
	return sendCtrlCWith(sendNativeCopyInputs)
}

func sendCtrlCWith(send copyInputSendFunc) error {
	inputs := [4]input{{Type: inputKeyboard}, {Type: inputKeyboard}, {Type: inputKeyboard}, {Type: inputKeyboard}}
	inputs[0].setKey(virtualKeyCtrl, 0)
	inputs[1].setKey(0x43, 0)
	inputs[2].setKey(0x43, keyUp)
	inputs[3].setKey(virtualKeyCtrl, keyUp)
	r, sendErr := send(inputs[:])
	if r == uintptr(len(inputs)) {
		return nil
	}
	if r > uintptr(len(inputs)) {
		r = uintptr(len(inputs))
	}
	var release [2]input
	releaseCount := 0
	if r == 2 {
		release[releaseCount].Type = inputKeyboard
		release[releaseCount].setKey(0x43, keyUp)
		releaseCount++
	}
	if r >= 1 {
		release[releaseCount].Type = inputKeyboard
		release[releaseCount].setKey(virtualKeyCtrl, keyUp)
		releaseCount++
	}
	var cleanupErr error
	if releaseCount > 0 {
		cleaned, err := send(release[:releaseCount])
		if cleaned != uintptr(releaseCount) && err == nil {
			err = errors.New("copy key release was incomplete")
		}
		cleanupErr = err
	}
	if sendErr == nil {
		sendErr = errors.New("injected copy input was incomplete")
	}
	return errors.Join(fmt.Errorf("SendInput inserted %d of %d copy events: %w", r, len(inputs), sendErr), cleanupErr)
}
