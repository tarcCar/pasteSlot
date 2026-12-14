package platform_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"pasteslot/internal/config"
	"pasteslot/internal/platform"
)

type hotkeysFake struct{}

func (hotkeysFake) Register(context.Context, platform.ShortcutBinding) error { return nil }
func (hotkeysFake) Events() <-chan platform.HotkeyEvent                      { return nil }
func (hotkeysFake) Close() error                                             { return nil }

type trayFake struct{}

func (trayFake) Start(context.Context, []platform.TrayAction) (<-chan platform.TrayEvent, error) {
	return nil, nil
}
func (trayFake) Close() error { return nil }

type foregroundFake struct{}

func (foregroundFake) Capture(context.Context) (platform.TargetToken, error) { return "target-id", nil }
func (foregroundFake) Restore(context.Context, platform.TargetToken) error   { return nil }

type captureFake struct{}

func (captureFake) CaptureSelectedText(context.Context, platform.TargetToken, platform.CaptureOptions) (platform.CaptureResult, error) {
	return platform.CaptureResult{Text: "fresh sample", ClipboardRestored: true}, nil
}

type pasterFake struct{}

func (pasterFake) PasteText(context.Context, platform.TargetToken, string) (platform.PasteResult, error) {
	return platform.PasteResult{TextDelivered: true, ClipboardRestored: false}, nil
}

var (
	_ platform.Hotkeys     = hotkeysFake{}
	_ platform.Tray        = trayFake{}
	_ platform.Foreground  = foregroundFake{}
	_ platform.TextCapture = captureFake{}
	_ platform.TextPaster  = pasterFake{}
)

func TestFailureCategoriesAreInspectableWithoutParsing(t *testing.T) {
	tests := []struct {
		name string
		kind platform.FailureKind
		want error
	}{
		{"unsupported", platform.FailureUnsupported, platform.ErrUnsupported},
		{"permission required", platform.FailurePermissionRequired, platform.ErrPermissionRequired},
		{"permission denied", platform.FailurePermissionDenied, platform.ErrPermissionDenied},
		{"shortcut conflict", platform.FailureConflict, platform.ErrConflict},
		{"cancelled", platform.FailureCancelled, platform.ErrCancelled},
		{"timeout", platform.FailureTimeout, platform.ErrTimeout},
		{"stale capture", platform.FailureStale, platform.ErrStale},
		{"clipboard not preservable", platform.FailureClipboardNotPreservable, platform.ErrClipboardNotPreservable},
		{"clipboard owner mismatch", platform.FailureClipboardOwnerMismatch, platform.ErrClipboardOwnerMismatch},
		{"ordinary failure", platform.FailureFailed, platform.ErrFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := &platform.Failure{Capability: platform.CapabilityHotkeys, Operation: "register", Kind: tt.kind}
			if !errors.Is(err, tt.want) {
				t.Fatalf("errors.Is(%v, %v) = false", err, tt.want)
			}
		})
	}
}

func TestFailureDiagnosticsNeverIncludeSuppliedText(t *testing.T) {
	secret := "clipboard-or-slot-secret"
	err := &platform.Failure{
		Capability: platform.Capability(secret),
		Operation:  secret,
		Kind:       platform.FailureConflict,
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("failure diagnostic contains supplied text: %q", err.Error())
	}
	if !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("errors.Is(%v, ErrConflict) = false", err)
	}
}

func TestPasteResultRepresentsPartialSuccess(t *testing.T) {
	result := platform.PasteResult{TextDelivered: true, ClipboardRestored: false}
	if !result.TextDelivered || result.ClipboardRestored {
		t.Fatalf("partial paste result = %+v", result)
	}
}

func TestPortableShortcutAndTargetValues(t *testing.T) {
	binding := platform.ShortcutBinding{
		Action:   platform.HotkeySave,
		Shortcut: config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierShift}, Key: "C"},
	}
	event := platform.HotkeyEvent{Action: binding.Action, Target: platform.TargetToken("opaque-target")}
	if event.Action != platform.HotkeySave || event.Target == "" {
		t.Fatalf("hotkey event = %+v", event)
	}
}
