//go:build windows

package windows

import "testing"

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
		want    TrayAction
	}{
		{menuSample, TraySampleAction},
		{menuQuit, TrayQuitAction},
		{0, 0},
		{9999, 0},
	}
	for _, test := range tests {
		if got := trayActionForCommand(test.command); got != test.want {
			t.Errorf("trayActionForCommand(%d) = %d, want %d", test.command, got, test.want)
		}
	}
}
