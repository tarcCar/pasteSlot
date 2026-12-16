//go:build !darwin || !cgo

package darwin

import (
	"errors"
	"pasteslot/internal/platform"
	"testing"
)

func TestUnavailableBackendReportsUnsupported(t *testing.T) {
	a := New()
	defer a.Close()
	if _, err := a.Capture(nil); !errors.Is(err, platform.ErrUnsupported) {
		t.Fatal(err)
	}
	if _, err := a.PermissionState(nil); !errors.Is(err, platform.ErrUnsupported) {
		t.Fatal(err)
	}
	if _, err := a.RequestPermissions(nil); !errors.Is(err, platform.ErrUnsupported) {
		t.Fatal(err)
	}
	if _, err := a.Tray().Start(nil, []platform.TrayAction{platform.TrayQuit}); !errors.Is(err, platform.ErrUnsupported) {
		t.Fatal(err)
	}
}
