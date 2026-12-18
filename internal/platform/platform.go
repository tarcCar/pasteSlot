// Package platform defines portable contracts for optional operating-system
// capabilities. Native adapters implement only the capabilities they provide.
package platform

import (
	"context"
	"errors"

	"pasteslot/internal/config"
)

// Capability identifies one optional platform operation.
type Capability string

const (
	CapabilityHotkeys    Capability = "hotkeys"
	CapabilityTray       Capability = "tray"
	CapabilityForeground Capability = "foreground"
	CapabilityCapture    Capability = "capture"
	CapabilityPaste      Capability = "paste"
	CapabilityStartup    Capability = "startup"
)

// FailureKind classifies a capability failure without exposing native or user
// data. Callers can inspect the kind instead of parsing Error text.
type FailureKind string

// FailureStage is a content-free step name for a platform operation failure.
// It is intended for acceptance diagnostics and never carries user data.
type FailureStage string

const (
	FailureUnsupported             FailureKind = "unsupported"
	FailurePermissionRequired      FailureKind = "permission_required"
	FailurePermissionDenied        FailureKind = "permission_denied"
	FailureConflict                FailureKind = "conflict"
	FailureCancelled               FailureKind = "cancelled"
	FailureTimeout                 FailureKind = "timeout"
	FailureStale                   FailureKind = "stale"
	FailureClipboardNotPreservable FailureKind = "clipboard_not_preservable"
	FailureClipboardOwnerMismatch  FailureKind = "clipboard_owner_mismatch"
	FailureFailed                  FailureKind = "failed"
)

const (
	FailureStageClipboardListener FailureStage = "clipboard_listener"
	FailureStageClipboardSnapshot FailureStage = "clipboard_snapshot"
	FailureStageClipboardSequence FailureStage = "clipboard_sequence"
	FailureStageTargetResolution  FailureStage = "target_resolution"
	FailureStageShortcutRelease   FailureStage = "shortcut_release"
	FailureStageForegroundCheck   FailureStage = "foreground_check"
	FailureStageCopyInput         FailureStage = "copy_input"
	FailureStagePasteInput        FailureStage = "paste_input"
	FailureStagePasteModifiers    FailureStage = "paste_modifiers"
	FailureStagePasteText         FailureStage = "paste_text"
	FailureStageClipboardWait     FailureStage = "clipboard_wait"
	FailureStageClipboardOwner    FailureStage = "clipboard_owner"
	FailureStageClipboardOpen     FailureStage = "clipboard_open"
	FailureStageClipboardRead     FailureStage = "clipboard_read"
	FailureStageClipboardRestore  FailureStage = "clipboard_restore"
	FailureStageNoSelection       FailureStage = "no_selection"
)

var (
	ErrUnsupported             = errors.New("platform: unsupported capability")
	ErrPermissionRequired      = errors.New("platform: permission required")
	ErrPermissionDenied        = errors.New("platform: permission denied")
	ErrConflict                = errors.New("platform: capability conflict")
	ErrCancelled               = errors.New("platform: operation cancelled")
	ErrTimeout                 = errors.New("platform: operation timed out")
	ErrStale                   = errors.New("platform: result was stale")
	ErrClipboardNotPreservable = errors.New("platform: clipboard cannot be safely preserved")
	ErrClipboardOwnerMismatch  = errors.New("platform: clipboard data did not come from the selected target")
	ErrFailed                  = errors.New("platform: operation failed")
	ErrStartupFailed           = errors.New("platform: startup registration failed")
)

// Failure is a content-free, machine-classifiable capability error.
// Operation should be a fixed operation name, never user text.
type Failure struct {
	Capability              Capability
	Operation               string
	Kind                    FailureKind
	Stage                   FailureStage
	TargetProcessID         uint32
	ClipboardOwnerProcessID uint32
}

func (f *Failure) Error() string {
	if f == nil {
		return "platform: operation failed"
	}
	// Never format the supplied capability or operation strings: adapters may
	// accidentally pass through platform diagnostics or user-controlled data.
	return sentinelFor(f.Kind).Error()
}

// Is supports errors.Is checks against the package's category sentinels.
func (f *Failure) Is(target error) bool {
	if f == nil {
		return false
	}
	return target == sentinelFor(f.Kind)
}

func sentinelFor(kind FailureKind) error {
	switch kind {
	case FailureUnsupported:
		return ErrUnsupported
	case FailurePermissionRequired:
		return ErrPermissionRequired
	case FailurePermissionDenied:
		return ErrPermissionDenied
	case FailureConflict:
		return ErrConflict
	case FailureCancelled:
		return ErrCancelled
	case FailureTimeout:
		return ErrTimeout
	case FailureStale:
		return ErrStale
	case FailureClipboardNotPreservable:
		return ErrClipboardNotPreservable
	case FailureClipboardOwnerMismatch:
		return ErrClipboardOwnerMismatch
	default:
		return ErrFailed
	}
}

// HotkeyAction names an application action triggered by a global shortcut.
type HotkeyAction string

const (
	HotkeyPaste HotkeyAction = "paste"
	HotkeySave  HotkeyAction = "save"
)

// ShortcutBinding associates one action with its portable configured chord.
type ShortcutBinding struct {
	Action   HotkeyAction
	Shortcut config.Shortcut
}

// TargetToken is an opaque identifier for a foreground target captured by an
// adapter. It is not a native handle and must not encode text or diagnostics.
type TargetToken string

// HotkeyEvent reports a registered global shortcut activation. Target is
// captured at event time when the adapter can provide it.
type HotkeyEvent struct {
	Action HotkeyAction
	Target TargetToken
}

// Hotkeys registers shortcuts and emits later activations. Registration
// conflicts are returned separately from events as ErrConflict failures.
type Hotkeys interface {
	Register(context.Context, ShortcutBinding) error
	Events() <-chan HotkeyEvent
	Close() error
}

// TrayAction identifies an action requested from the system tray.
type TrayAction string

const (
	TrayOpenSettings  TrayAction = "open_settings"
	TrayOpenPaste     TrayAction = "open_paste"
	TrayOpenSave      TrayAction = "open_save"
	TrayToggleStartup TrayAction = "toggle_startup"
	TrayQuit          TrayAction = "quit"
)

// TrayEvent reports a selected tray action.
type TrayEvent struct{ Action TrayAction }

// Tray owns the optional system tray integration and its event stream.
type Tray interface {
	Start(context.Context, []TrayAction) (<-chan TrayEvent, error)
	Close() error
}

// StartupState describes the observed per-user startup registration. Enabled
// is true only when the entry targets this executable. Registered distinguishes
// a missing entry from one that points at a different (possibly stale) path.
type StartupState struct {
	Enabled    bool
	Registered bool
}

// StartupChange is an applied and verified startup registration change. The
// adapter keeps its rollback snapshot opaque and restores it only if the current
// value still matches the change it made.
type StartupChange interface {
	State() StartupState
	Rollback(context.Context) error
}

// Startup reads, changes, and restores the platform's per-user logon
// registration. State is observed from the OS, not inferred from config.
type Startup interface {
	State(context.Context) (StartupState, error)
	SetEnabled(context.Context, bool) (StartupChange, error)
}

// Foreground captures and restores the user's foreground target where the
// operating system permits it.
type Foreground interface {
	Capture(context.Context) (TargetToken, error)
	Restore(context.Context, TargetToken) error
}

// CaptureResult contains text only after the adapter has verified a fresh
// explicit copy result. On error Text remains empty; ClipboardMayHaveChanged
// may report that a copy or partial input altered the clipboard.
type CaptureResult struct {
	Text                    string
	ClipboardRestored       bool
	ClipboardMayHaveChanged bool
}

// CaptureOptions are scoped to one explicit save operation. Clipboard
// replacement consent is never persisted as a preference.
type CaptureOptions struct {
	AllowClipboardReplacement bool
}

// TextCapture performs one explicit copy request for a previously captured
// target. It must not watch or poll the clipboard in the background. On error,
// implementations must not expose clipboard text and may return change status.
type TextCapture interface {
	CaptureSelectedText(context.Context, TargetToken, CaptureOptions) (CaptureResult, error)
}

// PasteResult separates input submission, observed delivery, and clipboard state.
type PasteResult struct {
	InputSubmitted        bool // The OS queued the complete input sequence.
	TextDelivered         bool
	TextDeliveryAmbiguous bool // Part of the sequence was queued and may have inserted text.
	ClipboardRestored     bool
	ClipboardUntouched    bool // The adapter did not write to the clipboard.
}

// TextPaster pastes text into a captured target and reports delivery and
// clipboard restoration independently.
type TextPaster interface {
	PasteText(context.Context, TargetToken, string) (PasteResult, error)
}
