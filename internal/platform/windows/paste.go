//go:build windows

package windows

import (
	"context"
	"errors"
	"runtime"
	"time"

	"pasteslot/internal/platform"
)

type clipboardSnapshot struct {
	text     string
	present  bool
	sequence uint32
}

type pasteOps interface {
	createClipboardOwner() (uintptr, func(), error)
	snapshotAndWrite(owner uintptr, text string) (clipboardSnapshot, error)
	restore(owner uintptr, snapshot clipboardSnapshot) (bool, error)
	focus(target uintptr) error
	sendCtrlV() (inputDelivery, error)
}

type inputDelivery uint8

const (
	inputNotDelivered inputDelivery = iota
	inputDeliveryAmbiguous
	inputDelivered
)

func (f *ForegroundAdapter) PasteText(ctx context.Context, token platform.TargetToken, text string) (platform.PasteResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return platform.PasteResult{}, err
	}
	target, err := f.registry.resolve(token)
	if err != nil {
		return platform.PasteResult{}, platformFailure(platform.CapabilityPaste, "paste", platform.FailureStale)
	}
	if text == "" {
		return platform.PasteResult{}, platformFailure(platform.CapabilityPaste, "paste", platform.FailureFailed)
	}
	return pasteWithContext(ctx, f.paste, target, text, waitForClipboardConsumer, func() bool {
		_, err := f.registry.resolve(token)
		return err == nil
	})
}

func waitForClipboardConsumer(ctx context.Context) error {
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func pasteWithContext(ctx context.Context, ops pasteOps, target uintptr, text string, wait func(context.Context) error, targetStillValid func() bool) (platform.PasteResult, error) {
	result := platform.PasteResult{}
	if target == 0 || text == "" {
		return result, platformFailure(platform.CapabilityPaste, "paste", platform.FailureFailed)
	}
	if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	var runErr error
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	owner, closeOwner, err := ops.createClipboardOwner()
	if err != nil {
		return result, platformFailure(platform.CapabilityPaste, "clipboard", platform.FailureFailed)
	}
	defer closeOwner()
	if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	snapshot, err := ops.snapshotAndWrite(owner, text)
	if err != nil {
		return result, platformFailure(platform.CapabilityPaste, "clipboard", platform.FailureFailed)
	}
	restore := func() error {
		restored, restoreErr := ops.restore(owner, snapshot)
		result.ClipboardRestored = restored
		if restoreErr != nil || !restored {
			return platformFailure(platform.CapabilityPaste, "clipboard_restore", platform.FailureFailed)
		}
		return nil
	}
	if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, errors.Join(err, restore())
	}
	if targetStillValid != nil && !targetStillValid() {
		return result, errors.Join(platformFailure(platform.CapabilityPaste, "target", platform.FailureStale), restore())
	}
	if err := ops.focus(target); err != nil {
		return result, errors.Join(platformFailure(platform.CapabilityPaste, "focus", platform.FailureFailed), restore())
	}
	if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, errors.Join(err, restore())
	}
	if targetStillValid != nil && !targetStillValid() {
		return result, errors.Join(platformFailure(platform.CapabilityPaste, "target", platform.FailureStale), restore())
	}
	delivery, sendErr := ops.sendCtrlV()
	switch delivery {
	case inputDelivered:
		result.TextDelivered = true
	case inputDeliveryAmbiguous:
		result.TextDeliveryAmbiguous = true
	}
	if sendErr != nil || delivery != inputDelivered {
		return result, errors.Join(platformFailure(platform.CapabilityPaste, "input", platform.FailureFailed), restore())
	}
	if wait != nil {
		runErr = wait(ctx)
	} else if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		runErr = err
	}
	restoreErr := restore()
	if runErr != nil {
		return result, errors.Join(platformFailure(platform.CapabilityPaste, "paste", platform.FailureCancelled), restoreErr)
	}
	if restoreErr != nil {
		return result, restoreErr
	}
	return result, nil
}

var _ platform.TextPaster = (*ForegroundAdapter)(nil)
