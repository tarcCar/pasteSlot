//go:build windows

package windows

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	winapi "golang.org/x/sys/windows"

	"pasteslot/internal/platform"
)

const (
	cfText             = 1
	cfOEMText          = 7
	cfUnicodeText      = 13
	cfLocale           = 16
	gmMoveable         = 0x0002
	inputKeyboard      = 1
	keyUp              = 0x0002
	keyUnicode         = 0x0004
	virtualKeyV        = 0x56
	virtualKeyCtrl     = 0x11
	notepadKeyInterval = 35 * time.Millisecond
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
	sendMessageTimeoutProc   = user32Paste.NewProc("SendMessageTimeoutW")
	getClassNameProc         = user32Paste.NewProc("GetClassNameW")
	getAsyncKeyStateProc     = user32Paste.NewProc("GetAsyncKeyState")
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

func (o nativePasteOps) snapshotAndWrite(owner uintptr, text string) (clipboardSnapshot, error) {
	if err := openClipboard(owner); err != nil {
		return clipboardSnapshot{}, pasteFailure(platform.FailureStageClipboardOpen, platform.FailureFailed)
	}
	previous, err := readTextClipboardContents()
	if err != nil {
		closeClipboard()
		if errors.Is(err, errClipboardNotPreservable) {
			return clipboardSnapshot{}, pasteFailure(platform.FailureStageClipboardSnapshot, platform.FailureClipboardNotPreservable)
		}
		return clipboardSnapshot{}, pasteFailure(platform.FailureStageClipboardSnapshot, platform.FailureFailed)
	}
	temporary := clipboardContents{pasteClipboardPayload(text)}
	changed, err := temporary.replace()
	if err != nil {
		writeErr := pasteFailure(platform.FailureStageClipboardSnapshot, platform.FailureFailed)
		var rollbackErr error
		if changed {
			rollbackErr = previous.restore()
		}
		if closeErr := closePasteClipboard(); changed && (rollbackErr != nil || closeErr != nil) {
			return clipboardSnapshot{}, errors.Join(writeErr, pasteFailure(platform.FailureStageClipboardRestore, platform.FailureFailed))
		}
		return clipboardSnapshot{}, writeErr
	}
	snapshot := clipboardSnapshot{contents: previous, sequence: clipboardSequence()}
	if err := closePasteClipboard(); err != nil {
		restored, restoreErr := o.restore(owner, snapshot)
		closeErr := pasteFailure(platform.FailureStageClipboardSnapshot, platform.FailureFailed)
		if !restored || restoreErr != nil {
			return clipboardSnapshot{}, errors.Join(closeErr, pasteFailure(platform.FailureStageClipboardRestore, platform.FailureFailed))
		}
		return clipboardSnapshot{}, closeErr
	}
	// Windows can add synthesized text formats and advance the sequence on close.
	snapshot.sequence = clipboardSequence()
	if !o.clipboardMatches(owner, snapshot) {
		return clipboardSnapshot{}, pasteFailure(platform.FailureStageClipboardSequence, platform.FailureStale)
	}
	return snapshot, nil
}

func (nativePasteOps) clipboardMatches(owner uintptr, snapshot clipboardSnapshot) bool {
	currentOwner, _, _ := getClipboardOwnerProc.Call()
	return snapshot.sequence != 0 && currentOwner == owner && clipboardSequence() == snapshot.sequence
}

func (o nativePasteOps) restore(owner uintptr, snapshot clipboardSnapshot) (bool, error) {
	if err := openClipboard(owner); err != nil {
		return false, err
	}
	if !o.clipboardMatches(owner, snapshot) {
		return false, closePasteClipboard()
	}
	err := errors.Join(snapshot.contents.restore(), closePasteClipboard())
	return err == nil, err
}

func clipboardSequence() uint32 {
	sequence, _, _ := getClipboardSequenceProc.Call()
	return uint32(sequence)
}

func closePasteClipboard() error {
	if ok, _, err := closeClipboardProc.Call(); ok == 0 {
		return nativeCallError("CloseClipboard", err)
	}
	return nil
}

func pasteClipboardPayload(text string) clipboardPayload {
	// CF_UNICODETEXT uses CRLF. Keep the slot and captured clipboard bytes intact.
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.ReplaceAll(text, "\n", "\r\n")
	words := utf16.Encode([]rune(text))
	data := make([]byte, (len(words)+1)*2)
	for i, word := range words {
		binary.LittleEndian.PutUint16(data[i*2:], word)
	}
	return clipboardPayload{format: cfUnicodeText, data: data}
}

func (nativePasteOps) focus(target uintptr) error {
	r, _, callErr := setForegroundProc.Call(target)
	if r == 0 {
		return nativeCallError("SetForegroundWindow", callErr)
	}
	return nil
}

func (o nativePasteOps) activatePasteTarget(target uintptr) error {
	if uintptr(winapi.GetForegroundWindow()) == target {
		return nil
	}
	if err := o.focus(target); err != nil {
		return err
	}
	if uintptr(winapi.GetForegroundWindow()) == target {
		return nil
	}
	// SetForegroundWindow may activate a different thread asynchronously.
	const abortIfHungAndBlock = 0x0002 | 0x0001
	var messageResult uintptr
	if ok, _, err := sendMessageTimeoutProc.Call(target, 0, 0, 0, abortIfHungAndBlock, 250, uintptr(unsafe.Pointer(&messageResult))); ok == 0 {
		return nativeCallError("SendMessageTimeoutW", err)
	}
	if uintptr(winapi.GetForegroundWindow()) != target {
		return errors.New("paste target is not foreground")
	}
	return nil
}

func (nativePasteOps) checkPasteInput(target uintptr) error {
	for _, key := range [...]uintptr{virtualKeyCtrl, 0x10, 0x12, 0x5B, 0x5C} {
		state, _, _ := getAsyncKeyStateProc.Call(key)
		if state&0x8000 != 0 {
			return pasteFailure(platform.FailureStagePasteModifiers, platform.FailureFailed)
		}
	}
	if uintptr(winapi.GetForegroundWindow()) != target {
		return pasteFailure(platform.FailureStageForegroundCheck, platform.FailureStale)
	}
	return nil
}

func (o nativePasteOps) sendUnicodeText(ctx context.Context, target uintptr, text string, targetStillValid func() bool) (inputDelivery, error) {
	check := func() error {
		if err := verifyPasteTarget(ctx, targetStillValid); err != nil {
			return err
		}
		return o.checkPasteInput(target)
	}
	if !isNotepadWindow(target) {
		events := unicodeInputs(text)
		if err := check(); err != nil {
			return inputNotDelivered, err
		}
		return sendUnicodeWith(sendNativeInputs, events)
	}
	// Notepad can substitute characters while processing bursts of VK_PACKET
	// events. Submit each character separately and recheck focus between them.
	return sendPacedUnicode(text, sendNativeInputs, check, func() error {
		timer := time.NewTimer(notepadKeyInterval)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return contextFailure(ctx, platform.CapabilityPaste, "paste")
		case <-timer.C:
			return nil
		}
	})
}

func isNotepadWindow(target uintptr) bool {
	var name [32]uint16
	length, _, _ := getClassNameProc.Call(target, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	return length != 0 && strings.EqualFold(winapi.UTF16ToString(name[:]), "Notepad")
}

func sendPacedUnicode(text string, send inputSendFunc, check func() error, wait func() error) (inputDelivery, error) {
	events := unicodeInputs(text)
	next := 0
	for _, char := range text {
		if next != 0 {
			if err := wait(); err != nil {
				return inputDeliveryAmbiguous, err
			}
		}
		if err := check(); err != nil {
			if next != 0 {
				return inputDeliveryAmbiguous, err
			}
			return inputNotDelivered, err
		}
		// Keep both UTF-16 units of a supplementary character in the same call.
		end := next + 2*utf16.RuneLen(char)
		delivery, err := sendUnicodeWith(send, events[next:end])
		if delivery != inputSubmitted || err != nil {
			if next != 0 {
				return inputDeliveryAmbiguous, err
			}
			return delivery, err
		}
		next = end
	}
	return inputSubmitted, nil
}

func unicodeInputs(text string) []input {
	units := utf16.Encode([]rune(text))
	inputs := make([]input, 2*len(units))
	for i, unit := range units {
		inputs[2*i].setUnicodeKey(unit, keyUnicode)
		inputs[2*i+1].setUnicodeKey(unit, keyUnicode|keyUp)
	}
	return inputs
}

func sendUnicodeWith(send inputSendFunc, inputs []input) (inputDelivery, error) {
	inserted, err := send(inputs)
	if inserted == uintptr(len(inputs)) {
		return inputSubmitted, err
	}
	if inserted == 0 {
		return inputNotDelivered, err
	}
	if inserted%2 != 0 {
		// Submit only the release of the last accepted key-down.
		count, cleanupErr := send(inputs[inserted : inserted+1])
		if count != 1 && cleanupErr == nil {
			cleanupErr = errors.New("Unicode key release was incomplete")
		}
		err = errors.Join(err, cleanupErr)
	}
	return inputDeliveryAmbiguous, err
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
		return inputSubmitted, sendErr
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

func (i *input) setUnicodeKey(unit uint16, flags uint32) {
	i.Type = inputKeyboard
	*(*keyboardInput)(unsafe.Pointer(&i.Data[0])) = keyboardInput{ScanCode: unit, Flags: flags}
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
