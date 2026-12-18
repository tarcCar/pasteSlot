//go:build windows

package windows

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"pasteslot/internal/platform"
)

const maxDirectTypingUnits = 4096

type clipboardSnapshot struct {
	contents clipboardContents
	sequence uint32
}

type pasteOps interface {
	createClipboardOwner() (uintptr, func(), error)
	snapshotAndWrite(owner uintptr, text string) (clipboardSnapshot, error)
	restore(owner uintptr, snapshot clipboardSnapshot) (bool, error)
	clipboardMatches(owner uintptr, snapshot clipboardSnapshot) bool
	activatePasteTarget(target uintptr) error
	checkPasteInput(target uintptr) error
	sendUnicodeText(ctx context.Context, target uintptr, text string, targetStillValid func() bool) (inputDelivery, error)
	sendCtrlV() (inputDelivery, error)
}

type inputDelivery uint8

const (
	inputNotDelivered inputDelivery = iota
	inputDeliveryAmbiguous
	inputSubmitted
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
		return platform.PasteResult{}, pasteFailure(platform.FailureStageTargetResolution, platform.FailureStale)
	}
	if text == "" || !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return platform.PasteResult{}, pasteFailure(platform.FailureStagePasteText, platform.FailureFailed)
	}
	targetStillValid := func() bool {
		_, err := f.registry.resolve(token)
		return err == nil
	}
	if canTypeDirectly(text) {
		return typeWithContext(ctx, f.paste, target, text, targetStillValid)
	}
	return pasteWithContext(ctx, f.paste, target, text, waitForClipboardConsumer, targetStillValid)
}

func canTypeDirectly(text string) bool {
	units := 0
	for _, char := range text {
		if unicode.IsControl(char) || char == '\u2028' || char == '\u2029' {
			return false
		}
		units += utf16.RuneLen(char)
		if units > maxDirectTypingUnits {
			return false
		}
	}
	return true
}

func typeWithContext(ctx context.Context, ops pasteOps, target uintptr, text string, targetStillValid func() bool) (platform.PasteResult, error) {
	result := platform.PasteResult{ClipboardUntouched: true}
	if err := activatePasteTarget(ctx, ops, target, targetStillValid); err != nil {
		return result, err
	}
	delivery, err := ops.sendUnicodeText(ctx, target, text, targetStillValid)
	resultErr := pasteInputResult(&result, delivery, err)
	return result, resultErr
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
		return result, pasteFailure(platform.FailureStagePasteText, platform.FailureFailed)
	}
	if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	owner, closeOwner, err := ops.createClipboardOwner()
	if err != nil {
		return result, pasteFailure(platform.FailureStageClipboardOpen, platform.FailureFailed)
	}
	defer closeOwner()
	if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	snapshot, err := ops.snapshotAndWrite(owner, text)
	if err != nil {
		var failure *platform.Failure
		if errors.As(err, &failure) {
			return result, err
		}
		return result, pasteFailure(platform.FailureStageClipboardSnapshot, platform.FailureFailed)
	}
	restore := func() error {
		restored, restoreErr := ops.restore(owner, snapshot)
		result.ClipboardRestored = restored && restoreErr == nil
		if !result.ClipboardRestored {
			return pasteFailure(platform.FailureStageClipboardRestore, platform.FailureFailed)
		}
		return nil
	}
	if err := activatePasteTarget(ctx, ops, target, targetStillValid); err != nil {
		restoreErr := restore()
		return result, errors.Join(err, restoreErr)
	}
	if !ops.clipboardMatches(owner, snapshot) {
		return result, pasteFailure(platform.FailureStageClipboardSequence, platform.FailureStale)
	}
	if err := ops.checkPasteInput(target); err != nil {
		restoreErr := restore()
		return result, errors.Join(err, restoreErr)
	}
	delivery, sendErr := ops.sendCtrlV()
	inputErr := pasteInputResult(&result, delivery, sendErr)
	var waitErr error
	if delivery != inputNotDelivered && wait != nil && wait(ctx) != nil {
		waitErr = platformFailure(platform.CapabilityPaste, "paste", platform.FailureCancelled)
	}
	restoreErr := restore()
	return result, errors.Join(inputErr, waitErr, restoreErr)
}

func activatePasteTarget(ctx context.Context, ops pasteOps, target uintptr, targetStillValid func() bool) error {
	if err := verifyPasteTarget(ctx, targetStillValid); err != nil {
		return err
	}
	if err := ops.activatePasteTarget(target); err != nil {
		return pasteFailure(platform.FailureStageForegroundCheck, platform.FailureFailed)
	}
	return verifyPasteTarget(ctx, targetStillValid)
}

func verifyPasteTarget(ctx context.Context, targetStillValid func() bool) error {
	if err := contextFailure(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return err
	}
	if targetStillValid != nil && !targetStillValid() {
		return pasteFailure(platform.FailureStageTargetResolution, platform.FailureStale)
	}
	return nil
}

func pasteInputResult(result *platform.PasteResult, delivery inputDelivery, err error) error {
	result.InputSubmitted = delivery == inputSubmitted
	result.TextDeliveryAmbiguous = delivery == inputDeliveryAmbiguous
	var failure *platform.Failure
	if errors.As(err, &failure) {
		return err
	}
	if err != nil || !result.InputSubmitted {
		return pasteFailure(platform.FailureStagePasteInput, platform.FailureFailed)
	}
	return nil
}

func pasteFailure(stage platform.FailureStage, kind platform.FailureKind) *platform.Failure {
	return &platform.Failure{Capability: platform.CapabilityPaste, Operation: "paste", Stage: stage, Kind: kind}
}

var _ platform.TextPaster = (*ForegroundAdapter)(nil)
