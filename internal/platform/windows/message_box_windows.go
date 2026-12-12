//go:build windows

package windows

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

const mbIconInformation = 0x00000040

var messageBoxProc = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")

// ShowMessageBox displays a native information dialog and reports API failures.
func ShowMessageBox(title, message string) error {
	titleUTF16, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return fmt.Errorf("encode message box title: %w", err)
	}
	messageUTF16, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return fmt.Errorf("encode message box text: %w", err)
	}

	result, _, callErr := messageBoxProc.Call(
		0,
		uintptr(unsafe.Pointer(messageUTF16)),
		uintptr(unsafe.Pointer(titleUTF16)),
		mbIconInformation,
	)
	runtime.KeepAlive(titleUTF16)
	runtime.KeepAlive(messageUTF16)
	if result == 0 {
		if callErr != syscall.Errno(0) {
			return fmt.Errorf("show message box: %w", callErr)
		}
		return errors.New("show message box failed")
	}
	return nil
}
