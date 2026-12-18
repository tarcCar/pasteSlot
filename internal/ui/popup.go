// Package ui contains shared declarative GOUI views.
package ui

import (
	"fmt"
	"strings"

	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"

	"pasteslot/internal/app"
	"pasteslot/internal/config"
)

const emptyPasteMessage = "Empty slots cannot be pasted. Choose a slot with saved text."

// Popup builds the shared slot-selection view for paste and save workflows.
// Slot text is intentionally omitted; the caller owns workflow state and acts
// on the stable ID delivered by onSelect. The optional cancel callback is
// invoked by Escape and remains owned by the caller.
func Popup(mode app.Mode, slots []config.Slot, onSelect func(slotID string), onCancel ...func()) (ui.View, error) {
	return PopupWithCapture(mode, slots, "", onSelect, onCancel...)
}

// PopupWithCapture displays a bounded preview of an explicitly verified capture in save mode.
func PopupWithCapture(mode app.Mode, slots []config.Slot, captured string, onSelect func(slotID string), onCancel ...func()) (ui.View, error) {
	return popupWithSelection(mode, slots, captured, onSelect, firstCallback(onCancel), nil, nil)
}

// PopupWithDeferredSelection lets a caller commit keyboard selections after
// key release. Mouse selection still commits from the row's click handler.
func PopupWithDeferredSelection(slots []config.Slot, onSelect func(string), onCancel func(), arm func(ui.Key, string), clearArm func()) (ui.View, error) {
	return popupWithSelection(app.ModePaste, slots, "", onSelect, onCancel, arm, clearArm)
}

func popupWithSelection(mode app.Mode, slots []config.Slot, captured string, onSelect func(string), cancel func(), arm func(ui.Key, string), clearArm func()) (ui.View, error) {
	title, instruction, err := popupCopy(mode)
	if err != nil {
		return nil, err
	}
	copySlots := append([]config.Slot(nil), slots...)
	active := ui.MakeState(initialSelection(len(copySlots)))

	return ui.Build(func() ui.View {
		activeIndex := active.Get()
		rows := make([]ui.View, 0, len(copySlots)+1)
		for i, slot := range copySlots {
			name := slot.Name
			if name == "" {
				name = "Empty slot"
			}
			state := "Paste"
			if slot.Text == "" {
				state = "Empty slot"
			}
			if mode == app.ModeSave {
				state = "Replace"
				if slot.Text == "" {
					state = "Save"
				}
			}
			rowStyle := "row"
			if i == activeIndex {
				rowStyle = "selected-row"
			}
			marker := " "
			if i == activeIndex {
				marker = "▌"
			}
			content := ui.HBox(ui.Label(marker).Style("accent").MinWidth(8), badge(slot.QuickKey), ui.Label(name).MainWeight(1), secondary(state)).
				Spacing(10).MinWidth(470).CrossAlign(layout.CrossCenter)
			id := slot.ID
			button := ui.Button().Content(content).Style(rowStyle).Padding(8).Focusable(false).OnClick(selectionHandlerFor(mode, copySlots, id, onSelect))
			if mode == app.ModePaste && slot.Text == "" {
				button.Enabled(false)
			}
			rows = append(rows, button)
		}

		move := func(delta int) {
			if clearArm != nil {
				clearArm()
			}
			active.Update(func(i int) int { return moveSelection(i, delta, len(copySlots)) })
		}
		keySelect := func(key ui.Key, index int) {
			if clearArm != nil {
				clearArm()
			}
			selectIndex(index, copySlots, mode, func(slotID string) {
				if arm != nil {
					arm(key, slotID)
				} else if onSelect != nil {
					onSelect(slotID)
				}
			})
		}
		bindings := make([]*ui.ShortcutView, 0, len(copySlots)+4)
		bindings = append(bindings,
			ui.Shortcut(ui.KeyArrowUp).OnActivate(func() { move(-1) }),
			ui.Shortcut(ui.KeyArrowDown).OnActivate(func() { move(1) }),
			ui.Shortcut(ui.KeyEnter).OnActivate(func() { keySelect(ui.KeyEnter, active.Peek()) }),
			ui.Shortcut(ui.KeyEscape).OnActivate(cancelHandler(cancel)),
		)
		for _, quickKey := range quickKeyBindings(copySlots) {
			bindings = append(bindings, ui.Shortcut(quickKey.key).OnActivate(func() {
				keySelect(quickKey.key, quickKey.index)
			}))
		}
		header := ui.HBox(heading(title), badge("Esc")).Spacing(12).MainAlign(layout.MainSpaceBetween)
		children := []ui.View{secondary("PasteSlot"), header, secondary(instruction)}
		if mode == app.ModePaste && hasEmptySlots(copySlots) {
			children = append(children, secondary(emptyPasteMessage))
		}
		if mode == app.ModeSave {
			children = append(children, privacyNotice())
		}
		if mode == app.ModeSave && captured != "" {
			children = append(children, ui.VBox(secondary("Captured text"), ui.Label(Preview(captured)).WrapMode(gui.WrapWordChar)).
				Spacing(4).Padding(12).Style("inset").CrossAlign(layout.CrossStretch))
		}
		children = append(children, scrollRows(ui.VBox(rows...).Spacing(6).CrossAlign(layout.CrossStretch), activeIndex).MainWeight(1),
			secondary("↑ ↓ Navigate    Enter Select    Esc Close"))
		return ui.VBox(children...).ID("picker-focus").Spacing(12).Padding(20).CrossAlign(layout.CrossStretch).Focusable(true).Shortcuts(bindings...)
	}), nil
}

func firstCallback(callbacks []func()) func() {
	if len(callbacks) == 0 {
		return nil
	}
	return callbacks[0]
}

func activeLabel(label string, focused bool) string {
	if focused {
		return "▶ " + label
	}
	return "› " + label
}

func slotLabel(slot config.Slot) string {
	if slot.QuickKey == "" {
		return slot.Name
	}
	return fmt.Sprintf("%s  [%s]", slot.Name, slot.QuickKey)
}

func hasEmptySlots(slots []config.Slot) bool {
	for _, slot := range slots {
		if slot.Text == "" {
			return true
		}
	}
	return false
}

func selectionHandlerFor(mode app.Mode, slots []config.Slot, slotID string, onSelect func(string)) func() {
	return func() {
		if mode == app.ModePaste && slotIsEmpty(slots, slotID) {
			return
		}
		if onSelect != nil {
			onSelect(slotID)
		}
	}
}

func slotIsEmpty(slots []config.Slot, slotID string) bool {
	for _, slot := range slots {
		if slot.ID == slotID {
			return slot.Text == ""
		}
	}
	return true
}

func selectIndex(index int, slots []config.Slot, mode app.Mode, onSelect func(string)) {
	if index < 0 || index >= len(slots) {
		return
	}
	selectionHandlerFor(mode, slots, slots[index].ID, onSelect)()
}

func initialSelection(count int) int {
	if count == 0 {
		return -1
	}
	return 0
}

func moveSelection(index, delta, count int) int {
	if count <= 0 {
		return -1
	}
	if index < 0 || index >= count {
		return 0
	}
	index += delta
	if index < 0 {
		return 0
	}
	if index >= count {
		return count - 1
	}
	return index
}

func quickKeyToUIKey(key string) (ui.Key, bool) {
	key = strings.ToUpper(key)
	switch key {
	case "A":
		return ui.KeyA, true
	case "B":
		return ui.KeyB, true
	case "C":
		return ui.KeyC, true
	case "D":
		return ui.KeyD, true
	case "E":
		return ui.KeyE, true
	case "F":
		return ui.KeyF, true
	case "G":
		return ui.KeyG, true
	case "H":
		return ui.KeyH, true
	case "I":
		return ui.KeyI, true
	case "J":
		return ui.KeyJ, true
	case "K":
		return ui.KeyK, true
	case "L":
		return ui.KeyL, true
	case "M":
		return ui.KeyM, true
	case "N":
		return ui.KeyN, true
	case "O":
		return ui.KeyO, true
	case "P":
		return ui.KeyP, true
	case "Q":
		return ui.KeyQ, true
	case "R":
		return ui.KeyR, true
	case "S":
		return ui.KeyS, true
	case "T":
		return ui.KeyT, true
	case "U":
		return ui.KeyU, true
	case "V":
		return ui.KeyV, true
	case "W":
		return ui.KeyW, true
	case "X":
		return ui.KeyX, true
	case "Y":
		return ui.KeyY, true
	case "Z":
		return ui.KeyZ, true
	case "0":
		return ui.Key0, true
	case "1":
		return ui.Key1, true
	case "2":
		return ui.Key2, true
	case "3":
		return ui.Key3, true
	case "4":
		return ui.Key4, true
	case "5":
		return ui.Key5, true
	case "6":
		return ui.Key6, true
	case "7":
		return ui.Key7, true
	case "8":
		return ui.Key8, true
	case "9":
		return ui.Key9, true
	}
	return ui.KeyUnknown, false
}

type quickKeyBinding struct {
	key   ui.Key
	index int
}

func quickKeyBindings(slots []config.Slot) []quickKeyBinding {
	counts := make(map[ui.Key]int, len(slots))
	keys := make([]ui.Key, len(slots))
	valid := make([]bool, len(slots))
	for i, slot := range slots {
		keys[i], valid[i] = quickKeyToUIKey(slot.QuickKey)
		if valid[i] {
			counts[keys[i]]++
		}
	}
	bindings := make([]quickKeyBinding, 0, len(counts))
	for i, key := range keys {
		if valid[i] && counts[key] == 1 {
			bindings = append(bindings, quickKeyBinding{key: key, index: i})
		}
	}
	return bindings
}

func cancelHandler(onCancel func()) func() {
	return func() {
		if onCancel != nil {
			onCancel()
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
