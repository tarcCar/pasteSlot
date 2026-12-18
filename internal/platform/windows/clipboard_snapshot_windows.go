//go:build windows

package windows

import (
	"bytes"
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

type clipboardPayload struct {
	format uintptr
	data   []byte
}

// clipboardContents is in Windows enumeration order. Keeping each standard
// text representation also preserves formats that were explicitly published.
type clipboardContents []clipboardPayload

// readTextClipboardContents requires an open clipboard. Classify every format
// before reading any payload, since reading can trigger clipboard rendering.
func readTextClipboardContents() (clipboardContents, error) {
	var contents clipboardContents
	var format uintptr
	hasUnicode := false
	for {
		next, _, err := enumClipboardProc.Call(format)
		if next == 0 {
			if err != syscall.Errno(0) {
				return nil, nativeCallError("EnumClipboardFormats", err)
			}
			break
		}
		format = next
		switch format {
		case cfUnicodeText:
			hasUnicode = true
		case cfText, cfOEMText, cfLocale:
		default:
			return nil, errClipboardNotPreservable
		}
		contents = append(contents, clipboardPayload{format: format})
	}
	if len(contents) != 0 && !hasUnicode {
		return nil, errClipboardNotPreservable
	}
	for i := range contents {
		data, err := readClipboardPayload(contents[i].format)
		if err != nil {
			return nil, err
		}
		contents[i].data = data
	}
	return contents, nil
}

func readClipboardPayload(format uintptr) ([]byte, error) {
	handle, _, err := getClipboardDataProc.Call(format)
	if handle == 0 {
		return nil, nativeCallError("GetClipboardData for snapshot", err)
	}
	size, _, err := globalSizeProc.Call(handle)
	if size == 0 || size > uintptr(^uint(0)>>1) {
		return nil, nativeCallError("GlobalSize for snapshot", err)
	}
	ptr, _, err := globalLockProc.Call(handle)
	if ptr == 0 {
		return nil, nativeCallError("GlobalLock for snapshot", err)
	}
	defer globalUnlockProc.Call(handle)
	data := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), size)
	length := clipboardPayloadLength(format, data)
	if length == 0 {
		return nil, fmt.Errorf("clipboard text format %d has no complete payload", format)
	}
	return bytes.Clone(data[:length]), nil
}

// GlobalSize can include allocator padding. Copy only the documented value.
func clipboardPayloadLength(format uintptr, data []byte) int {
	switch format {
	case cfLocale:
		if len(data) >= 4 {
			return 4
		}
	case cfText, cfOEMText:
		if end := bytes.IndexByte(data, 0); end >= 0 {
			return end + 1
		}
	case cfUnicodeText:
		for i := 0; i+1 < len(data); i += 2 {
			if data[i] == 0 && data[i+1] == 0 {
				return i + 2
			}
		}
	}
	return 0
}

func (contents clipboardContents) restore() error {
	_, err := contents.replace()
	return err
}

// replace requires an open clipboard with the intended owner. It reports
// whether the clipboard was emptied, even if publishing a format later fails.
func (contents clipboardContents) replace() (bool, error) {
	handles := make([]uintptr, len(contents))
	defer func() {
		for _, handle := range handles {
			if handle != 0 {
				globalFreeProc.Call(handle)
			}
		}
	}()
	for i, entry := range contents {
		if len(entry.data) == 0 {
			return false, errors.New("empty clipboard snapshot payload")
		}
		handle, _, err := globalAllocProc.Call(gmMoveable, uintptr(len(entry.data)))
		if handle == 0 {
			return false, nativeCallError("GlobalAlloc for clipboard write", err)
		}
		handles[i] = handle
		ptr, _, err := globalLockProc.Call(handle)
		if ptr == 0 {
			return false, nativeCallError("GlobalLock for clipboard write", err)
		}
		copy(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(entry.data)), entry.data)
		globalUnlockProc.Call(handle)
	}
	if ok, _, err := emptyClipboardProc.Call(); ok == 0 {
		return false, nativeCallError("EmptyClipboard", err)
	}
	for i, entry := range contents {
		if ok, _, err := setClipboardDataProc.Call(entry.format, handles[i]); ok == 0 {
			return true, nativeCallError("SetClipboardData", err)
		}
		handles[i] = 0 // Windows owns this allocation now.
	}
	return true, nil
}
