//go:build windows

package windows

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	winapi "golang.org/x/sys/windows"
)

const (
	wmClipboardUpdate = 0x031D
	wmTimer           = 0x0113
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
)

type copyCaptureOps interface {
	createListener() (uintptr, func(), error)
	snapshotClipboard(owner uintptr) (string, bool, error)
	sequence() uint32
	targetProcessID(target uintptr) (uint32, error)
	clipboardOwnerProcessID() uint32
	sendCopy(target uintptr) error
	waitForChange(before uint32, timeout time.Duration) (bool, error)
	readClipboard(owner uintptr) (string, error)
	restoreClipboard(owner uintptr, text string, present bool) error
}

// CopySelectedText requests one explicit Ctrl+C from target and returns only
// text observed after a clipboard sequence change. The prior plain-text value
// is restored when it can be represented safely by this prototype.
func CopySelectedText(target uintptr) (string, error) {
	return copySelectedText(&nativeCopyCaptureOps{}, target, defaultCopyWait)
}

func copySelectedText(ops copyCaptureOps, target uintptr, timeout time.Duration) (string, error) {
	if target == 0 {
		return "", errors.New("copy target is no longer available")
	}
	if timeout <= 0 {
		return "", errors.New("copy capture timeout must be positive")
	}
	owner, closeListener, err := ops.createListener()
	if err != nil {
		return "", fmt.Errorf("prepare clipboard listener: %w", err)
	}
	defer closeListener()

	previous, previousPresent, err := ops.snapshotClipboard(owner)
	if err != nil {
		return "", fmt.Errorf("clipboard cannot be safely preserved: %w", err)
	}
	targetPID, err := ops.targetProcessID(target)
	if err != nil {
		return "", fmt.Errorf("copy target is no longer available: %w", err)
	}
	before := ops.sequence()
	if err := ops.sendCopy(target); err != nil {
		return "", fmt.Errorf("request copy from target: %w", err)
	}
	changed, err := ops.waitForChange(before, timeout)
	if err != nil {
		return "", fmt.Errorf("wait for copied text: %w", err)
	}
	if !changed || ops.sequence() == before {
		return "", errors.New("copy timed out without a fresh clipboard value")
	}
	if ownerPID := ops.clipboardOwnerProcessID(); ownerPID == 0 || ownerPID != targetPID {
		return "", errors.New("clipboard changed outside the selected target; no text was saved")
	}
	captured, readErr := ops.readClipboard(owner)
	restoreErr := ops.restoreClipboard(owner, previous, previousPresent)
	if readErr != nil && restoreErr != nil {
		return "", errors.Join(fmt.Errorf("read freshly copied text: %w", readErr), fmt.Errorf("restore prior clipboard contents: %w", restoreErr))
	}
	if readErr != nil {
		return "", fmt.Errorf("read freshly copied text: %w", readErr)
	}
	if restoreErr != nil {
		return "", fmt.Errorf("text was captured, but prior clipboard contents could not be restored: %w", restoreErr)
	}
	if captured == "" {
		return "", errors.New("copy produced no selected text")
	}
	return captured, nil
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
			return "", false, errors.New("clipboard contains unsupported formats; it was left unchanged")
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

func (o *nativeCopyCaptureOps) waitForChange(before uint32, timeout time.Duration) (bool, error) {
	milliseconds := timeout.Milliseconds()
	if milliseconds < 1 {
		milliseconds = 1
	}
	timer, _, callErr := setTimerProc.Call(o.window, copyTimerID, uintptr(milliseconds), 0)
	if timer == 0 {
		return false, nativeCallError("SetTimer clipboard timeout", callErr)
	}
	defer killTimerProc.Call(o.window, timer)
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
		if msg.message == wmClipboardUpdate && o.sequence() != before {
			return true, nil
		}
	}
}

func (*nativeCopyCaptureOps) readClipboard(owner uintptr) (string, error) {
	if err := openClipboard(owner); err != nil {
		return "", err
	}
	defer closeClipboard()
	return readUnicodeClipboard()
}

func (*nativeCopyCaptureOps) restoreClipboard(owner uintptr, text string, present bool) error {
	if err := openClipboard(owner); err != nil {
		return err
	}
	defer closeClipboard()
	if present {
		return writeUnicodeClipboard(text)
	}
	r, _, callErr := emptyClipboardProc.Call()
	if r == 0 {
		return nativeCallError("EmptyClipboard prior empty state", callErr)
	}
	return nil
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
