//go:build windows

package main

import (
	"testing"

	"github.com/golang-gui/goui/gui"
)

func TestPickerSelectionCommitsOnceOnMatchingRelease(t *testing.T) {
	var selection pickerSelection
	selection.arm(gui.KeyEnter, "slot-1")
	if got := selection.release(gui.Key1); got != "" {
		t.Fatalf("unrelated release selected %q", got)
	}
	if got := selection.release(gui.KeyEnter); got != "slot-1" {
		t.Fatalf("matching release selected %q", got)
	}
	if got := selection.release(gui.KeyEnter); got != "" {
		t.Fatalf("duplicate release selected %q", got)
	}
}

func TestPickerSelectionCancelsPendingKey(t *testing.T) {
	var selection pickerSelection
	selection.arm(gui.KeyEnter, "slot-1")
	selection.arm(gui.Key2, "slot-2")
	if got := selection.release(gui.KeyEnter); got != "" {
		t.Fatalf("competing key left an earlier selection armed: %q", got)
	}
	selection.clear()
	if got := selection.release(gui.Key2); got != "" {
		t.Fatalf("cancelled selection fired on release: %q", got)
	}
}
