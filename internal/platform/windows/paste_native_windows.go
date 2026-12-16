//go:build windows

package windows

import (
	"errors"
	"fmt"
	"syscall"
	"unicode/utf16"
	"unsafe"

	winapi "golang.org/x/sys/windows"
)

const (
	cfUnicodeText  = 13
	gmMoveable     = 0x0002
	inputKeyboard  = 1
	keyUp          = 0x0002
	virtualKeyV    = 0x56
	virtualKeyCtrl = 0x11
)

var (
	user32Paste              = syscall.NewLazyDLL("user32.dll")
	kernel32Paste            = syscall.NewLazyDLL("kernel32.dll")
	createWindowExProc       = user32Paste.NewProc("CreateWindowExW")
	destroyWindowProc        = user32Paste.NewProc("DestroyWindow")
	openClipboardProc        = user32Paste.NewProc("OpenClipboard")
	closeClipboardProc       = user32Paste.NewProc("CloseClipboard")
	enumClipboardProc        = user32Paste.NewProc("EnumClipboardFormats")
	emptyClipboardProc       = user32Paste.NewProc("EmptyClipboard")
	isClipboardFormatProc    = user32Paste.NewProc("IsClipboardFormatAvailable")
	getClipboardDataProc     = user32Paste.NewProc("GetClipboardData")
	setClipboardDataProc     = user32Paste.NewProc("SetClipboardData")
	setForegroundProc        = user32Paste.NewProc("SetForegroundWindow")
	sendInputProc            = user32Paste.NewProc("SendInput")
	globalAllocProc          = kernel32Paste.NewProc("GlobalAlloc")
	globalFreeProc           = kernel32Paste.NewProc("GlobalFree")
	globalLockProc           = kernel32Paste.NewProc("GlobalLock")
	globalUnlockProc         = kernel32Paste.NewProc("GlobalUnlock")
	globalSizeProc           = kernel32Paste.NewProc("GlobalSize")
	getClipboardSequenceProc = user32Paste.NewProc("GetClipboardSequenceNumber")
)

type nativePasteOps struct{}

func (nativePasteOps) createClipboardOwner() (uintptr, func(), error) {
	className, _ := winapi.UTF16PtrFromString("STATIC")
	window, _, callErr := createWindowExProc.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		0,
		0,
		0, 0, 0, 0,
		0, 0, 0, 0,
	)
	if window == 0 {
		return 0, nil, nativeCallError("CreateWindowExW", callErr)
	}
	return window, func() { destroyWindowProc.Call(window) }, nil
}

func (nativePasteOps) snapshotAndWrite(owner uintptr, text string) (clipboardSnapshot, error) {
	if err := openClipboard(owner); err != nil {
		return clipboardSnapshot{}, err
	}
	defer closeClipboard()
	previous, present, err := readUnicodeClipboardState()
	if err != nil {
		return clipboardSnapshot{}, err
	}
	if err := writeUnicodeClipboard(text); err != nil {
		restoreErr := restoreUnicodeClipboard(previous, present)
		if restoreErr != nil {
			return clipboardSnapshot{}, errors.Join(fmt.Errorf("write temporary paste text: %w", err), fmt.Errorf("roll back clipboard snapshot: %w", restoreErr))
		}
		return clipboardSnapshot{}, fmt.Errorf("write temporary paste text: %w", err)
	}
	sequence, _, _ := getClipboardSequenceProc.Call()
	return clipboardSnapshot{text: previous, present: present, sequence: uint32(sequence)}, nil
}

func (nativePasteOps) restore(owner uintptr, snapshot clipboardSnapshot) (bool, error) {
	if err := openClipboard(owner); err != nil {
		return false, err
	}
	defer closeClipboard()
	sequence, _, _ := getClipboardSequenceProc.Call()
	currentOwner, _, _ := getClipboardOwnerProc.Call()
	if uint32(sequence) != snapshot.sequence || currentOwner != owner {
		return false, nil
	}
	return true, restoreUnicodeClipboard(snapshot.text, snapshot.present)
}

func (nativePasteOps) focus(target uintptr) error {
	r, _, callErr := setForegroundProc.Call(target)
	if r == 0 {
		return nativeCallError("SetForegroundWindow", callErr)
	}
	return nil
}

func (nativePasteOps) sendCtrlV() (inputDelivery, error) {
	return sendCtrlVWith(sendNativeInputs, ctrlVInputs())
}

func ctrlVInputs() [4]input {
	inputs := [4]input{{Type: inputKeyboard}, {Type: inputKeyboard}, {Type: inputKeyboard}, {Type: inputKeyboard}}
	inputs[0].setKey(virtualKeyCtrl, 0)
	inputs[1].setKey(virtualKeyV, 0)
	inputs[2].setKey(virtualKeyV, keyUp)
	inputs[3].setKey(virtualKeyCtrl, keyUp)
	return inputs
}

type inputSendFunc func([]input) (uintptr, error)

func sendNativeInputs(inputs []input) (uintptr, error) {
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
		callErr = errors.New("injected input was incomplete")
	}
	return r, fmt.Errorf("SendInput inserted an incomplete event sequence: %w", callErr)
}

func sendCtrlVWith(send inputSendFunc, inputs [4]input) (inputDelivery, error) {
	inserted, sendErr := send(inputs[:])
	if inserted > uintptr(len(inputs)) {
		inserted = uintptr(len(inputs))
	}
	if inserted == uintptr(len(inputs)) {
		return inputDelivered, sendErr
	}

	delivery := inputNotDelivered
	if inserted >= 2 {
		delivery = inputDeliveryAmbiguous
	}
	var release [2]input
	releaseCount := 0
	if inserted == 1 {
		release[releaseCount].Type = inputKeyboard
		release[releaseCount].setKey(virtualKeyCtrl, keyUp)
		releaseCount++
	} else if inserted == 2 {
		release[releaseCount].Type = inputKeyboard
		release[releaseCount].setKey(virtualKeyV, keyUp)
		releaseCount++
		release[releaseCount].Type = inputKeyboard
		release[releaseCount].setKey(virtualKeyCtrl, keyUp)
		releaseCount++
	} else if inserted == 3 {
		release[releaseCount].Type = inputKeyboard
		release[releaseCount].setKey(virtualKeyCtrl, keyUp)
		releaseCount++
	}
	if releaseCount != 0 {
		cleaned, cleanupErr := send(release[:releaseCount])
		if cleaned != uintptr(releaseCount) && cleanupErr == nil {
			cleanupErr = errors.New("input key release was incomplete")
		}
		sendErr = errors.Join(sendErr, cleanupErr)
	}
	if sendErr == nil {
		sendErr = errors.New("input event sequence was incomplete")
	}
	return delivery, sendErr
}

type input struct {
	Type    uint32
	Padding uint32
	Data    [32]byte
}

type keyboardInput struct {
	VirtualKey uint16
	ScanCode   uint16
	Flags      uint32
	Time       uint32
	ExtraInfo  uintptr
}

func (i *input) setKey(key uint16, flags uint32) {
	*(*keyboardInput)(unsafe.Pointer(&i.Data[0])) = keyboardInput{VirtualKey: key, Flags: flags}
}

func openClipboard(owner uintptr) error {
	r, _, callErr := openClipboardProc.Call(owner)
	if r == 0 {
		return nativeCallError("OpenClipboard", callErr)
	}
	return nil
}

func closeClipboard() {
	closeClipboardProc.Call()
}

func readUnicodeClipboardState() (string, bool, error) {
	var format uintptr
	present := false
	for {
		format, _, _ = enumClipboardProc.Call(format)
		if format == 0 {
			break
		}
		if format != cfUnicodeText {
			return "", false, errors.New("clipboard contains formats this adapter cannot preserve; it was left unchanged")
		}
		present = true
	}
	if !present {
		return "", false, nil
	}
	text, err := readUnicodeClipboard()
	return text, err == nil, err
}

// readUnicodeClipboard reads the Unicode representation of an open clipboard.
// Callers taking a snapshot must first check whether they can preserve every format.
func readUnicodeClipboard() (string, error) {
	r, _, callErr := isClipboardFormatProc.Call(cfUnicodeText)
	if r == 0 {
		return "", errors.New("clipboard does not contain plain Unicode text")
	}
	handle, _, callErr := getClipboardDataProc.Call(cfUnicodeText)
	if handle == 0 {
		return "", nativeCallError("GetClipboardData", callErr)
	}
	size, _, callErr := globalSizeProc.Call(handle)
	if size < 2 {
		return "", nativeCallError("GlobalSize clipboard text", callErr)
	}
	ptr, _, callErr := globalLockProc.Call(handle)
	if ptr == 0 {
		return "", nativeCallError("GlobalLock clipboard text", callErr)
	}
	defer globalUnlockProc.Call(handle)
	data := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), size/2)
	return string(utf16.Decode(data[:utf16Length(data)])), nil
}

func restoreUnicodeClipboard(text string, present bool) error {
	if present {
		return writeUnicodeClipboard(text)
	}
	r, _, callErr := emptyClipboardProc.Call()
	if r == 0 {
		return nativeCallError("EmptyClipboard prior empty state", callErr)
	}
	return nil
}

func utf16Length(data []uint16) int {
	for i, char := range data {
		if char == 0 {
			return i
		}
	}
	return len(data)
}

func writeUnicodeClipboard(text string) error {
	words := utf16.Encode([]rune(text))
	words = append(words, 0)
	handle, _, callErr := globalAllocProc.Call(gmMoveable, uintptr(len(words)*2))
	if handle == 0 {
		return nativeCallError("GlobalAlloc clipboard text", callErr)
	}
	ptr, _, callErr := globalLockProc.Call(handle)
	if ptr == 0 {
		globalFreeProc.Call(handle)
		return nativeCallError("GlobalLock sample text", callErr)
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(words)), words)
	globalUnlockProc.Call(handle)
	r, _, callErr := emptyClipboardProc.Call()
	if r == 0 {
		globalFreeProc.Call(handle)
		return nativeCallError("EmptyClipboard", callErr)
	}
	r, _, callErr = setClipboardDataProc.Call(cfUnicodeText, handle)
	if r == 0 {
		globalFreeProc.Call(handle)
		return nativeCallError("SetClipboardData", callErr)
	}
	return nil // Windows owns the movable memory after SetClipboardData succeeds.
}

func nativeCallError(name string, callErr error) error {
	if callErr == syscall.Errno(0) {
		callErr = winapi.GetLastError()
	}
	if callErr == syscall.Errno(0) {
		return fmt.Errorf("%s failed", name)
	}
	return fmt.Errorf("%s failed: %w", name, callErr)
}
