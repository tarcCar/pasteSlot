//go:build windows

package windows

import (
	"testing"

	contract "pasteslot/internal/platform"
)

func TestLoadPasteSlotIcon(t *testing.T) {
	icon, err := loadPasteSlotIcon()
	if err != nil {
		t.Fatal(err)
	}
	if err := releaseTrayIcon(icon); err != nil {
		t.Fatal(err)
	}
}

func TestIsTrayMenuEvent(t *testing.T) {
	for _, event := range []uint32{wmRButtonUp, wmContextMenu, wmLButtonUp, wmLButtonDbl, wmSelect, wmKeySelect} {
		if !isTrayMenuEvent(event) {
			t.Errorf("isTrayMenuEvent(%#x) = false, want true", event)
		}
	}
	for _, event := range []uint32{0, wmClose, wmDestroy, wmAppTray} {
		if isTrayMenuEvent(event) {
			t.Errorf("isTrayMenuEvent(%#x) = true, want false", event)
		}
	}
}

func TestTrayActionForCommand(t *testing.T) {
	tests := []struct {
		command uintptr
		want    contract.TrayAction
	}{
		{menuSettings, contract.TrayOpenSettings},
		{menuPaste, contract.TrayOpenPaste},
		{menuStartup, contract.TrayToggleStartup},
		{menuQuit, contract.TrayQuit},
		{0, ""},
		{9999, ""},
	}
	for _, test := range tests {
		if got := trayActionForCommand(test.command); got != test.want {
			t.Errorf("trayActionForCommand(%d) = %q, want %q", test.command, got, test.want)
		}
	}
}
