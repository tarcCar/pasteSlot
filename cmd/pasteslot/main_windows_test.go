//go:build windows

package main

import (
	"errors"
	"testing"

	platform "pasteslot/internal/platform/windows"
)

func TestRouteHotkeyToMenu(t *testing.T) {
	tests := []struct {
		action platform.Action
		wantID string
	}{
		{action: platform.Paste, wantID: pasteMenuWidgetID},
		{action: platform.Save, wantID: saveMenuWidgetID},
	}
	for _, tt := range tests {
		t.Run(string(tt.action), func(t *testing.T) {
			var gotID string
			err := routeHotkeyToMenu(tt.action, func(id string) error {
				gotID = id
				return nil
			})
			if err != nil {
				t.Fatalf("routeHotkeyToMenu() error = %v", err)
			}
			if gotID != tt.wantID {
				t.Fatalf("menu widget ID = %q, want %q", gotID, tt.wantID)
			}
		})
	}
}

func TestRouteHotkeyToMenuReturnsOpenError(t *testing.T) {
	wantErr := errors.New("menu could not open")
	err := routeHotkeyToMenu(platform.Save, func(id string) error {
		if id != saveMenuWidgetID {
			t.Fatalf("menu widget ID = %q, want %q", id, saveMenuWidgetID)
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("routeHotkeyToMenu() error = %v, want wrapped %v", err, wantErr)
	}
}

func TestRouteHotkeyToMenuRejectsUnknownAction(t *testing.T) {
	err := routeHotkeyToMenu(platform.Action("unknown"), func(string) error {
		t.Fatal("opener called for unknown action")
		return nil
	})
	if err == nil {
		t.Fatal("routeHotkeyToMenu() unexpectedly succeeded")
	}
}
