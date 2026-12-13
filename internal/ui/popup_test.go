package ui

import (
	"testing"

	"pasteslot/internal/app"
)

func TestPopupCopyByMode(t *testing.T) {
	tests := []struct {
		mode       app.Mode
		wantTitle  string
		wantPrompt string
	}{
		{app.ModePaste, "Paste a slot", "Choose a slot to paste"},
		{app.ModeSave, "Save to a slot", "Choose where to save the selected text"},
	}
	for _, test := range tests {
		t.Run(string(test.mode), func(t *testing.T) {
			title, prompt, err := popupCopy(test.mode)
			if err != nil {
				t.Fatal(err)
			}
			if title != test.wantTitle || prompt != test.wantPrompt {
				t.Fatalf("popupCopy(%q) = (%q, %q), want (%q, %q)", test.mode, title, prompt, test.wantTitle, test.wantPrompt)
			}
		})
	}
}

func TestPopupCopyRejectsUnknownMode(t *testing.T) {
	if _, _, err := popupCopy("unknown"); err == nil {
		t.Fatal("popupCopy accepted an unknown mode")
	}
}

func TestSelectionHandlerEmitsStableSlotID(t *testing.T) {
	var got string
	selectionHandler("slot-stable", func(id string) { got = id })()
	if got != "slot-stable" {
		t.Fatalf("selection handler emitted %q, want %q", got, "slot-stable")
	}
}

func TestSelectionHandlerAllowsNilCallback(t *testing.T) {
	selectionHandler("slot-stable", nil)()
}
