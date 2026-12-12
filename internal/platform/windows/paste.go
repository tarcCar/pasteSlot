//go:build windows

package windows

import (
	"errors"
	"fmt"
	"runtime"
	"time"
)

type pasteOps interface {
	createClipboardOwner() (uintptr, func(), error)
	snapshotAndWrite(owner uintptr, text string) (string, error)
	restore(owner uintptr, text string) error
	focus(target uintptr) error
	sendCtrlV() error
}

// Paste replaces plain Unicode clipboard text, focuses the captured target,
// sends Ctrl+V, then attempts to restore the previous plain text.
func PasteText(target uintptr, text string) error {
	return runOnLockedThread(func() error {
		return pasteWith(nativePasteOps{}, target, text, func() { time.Sleep(200 * time.Millisecond) })
	})
}

func pasteWith(ops pasteOps, target uintptr, text string, afterInput func()) error {
	if target == 0 {
		return errors.New("paste target is no longer available")
	}
	if text == "" {
		return errors.New("empty sample slots cannot be pasted")
	}
	owner, closeOwner, err := ops.createClipboardOwner()
	if err != nil {
		return fmt.Errorf("create clipboard owner: %w", err)
	}
	defer closeOwner()

	previous, err := ops.snapshotAndWrite(owner, text)
	if err != nil {
		return fmt.Errorf("clipboard snapshot or write failed: %w", err)
	}
	restore := func() error { return ops.restore(owner, previous) }
	if err := ops.focus(target); err != nil {
		if restoreErr := restore(); restoreErr != nil {
			return errors.Join(fmt.Errorf("restore target focus: %w", err), fmt.Errorf("restore previous clipboard text: %w", restoreErr))
		}
		return fmt.Errorf("restore target focus: %w", err)
	}
	if err := ops.sendCtrlV(); err != nil {
		if restoreErr := restore(); restoreErr != nil {
			return errors.Join(fmt.Errorf("send paste input: %w", err), fmt.Errorf("restore previous clipboard text: %w", restoreErr))
		}
		return fmt.Errorf("send paste input: %w", err)
	}
	afterInput()
	if err := restore(); err != nil {
		return fmt.Errorf("text was pasted, but previous clipboard text could not be restored: %w", err)
	}
	return nil
}

func runOnLockedThread(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return fn()
}
