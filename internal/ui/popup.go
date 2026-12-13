// Package ui contains shared declarative GOUI views.
package ui

import (
	"fmt"

	"github.com/golang-gui/goui/ui"

	"pasteslot/internal/app"
	"pasteslot/internal/config"
)

// Popup builds the shared slot-selection view for paste and save workflows.
// Slot text is intentionally omitted; the caller owns workflow state and acts
// on the stable ID delivered by onSelect.
func Popup(mode app.Mode, slots []config.Slot, onSelect func(slotID string)) (ui.View, error) {
	title, instruction, err := popupCopy(mode)
	if err != nil {
		return nil, err
	}

	rows := make([]ui.View, 0, len(slots)+2)
	rows = append(rows, ui.Label(title), ui.Label(instruction))
	for _, slot := range slots {
		id := slot.ID
		label := slot.Name
		if slot.QuickKey != "" {
			label = fmt.Sprintf("%s  [%s]", label, slot.QuickKey)
		}
		rows = append(rows, ui.Button(label).OnClick(selectionHandler(id, onSelect)))
	}
	return ui.VBox(rows...).Spacing(8).Padding(16), nil
}

func selectionHandler(slotID string, onSelect func(string)) func() {
	return func() {
		if onSelect != nil {
			onSelect(slotID)
		}
	}
}

func popupCopy(mode app.Mode) (title, instruction string, err error) {
	switch mode {
	case app.ModePaste:
		return "Paste a slot", "Choose a slot to paste", nil
	case app.ModeSave:
		return "Save to a slot", "Choose where to save the selected text", nil
	default:
		return "", "", fmt.Errorf("ui: unsupported popup mode %q", mode)
	}
}
