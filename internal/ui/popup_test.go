package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/golang-gui/goui/ui"

	"pasteslot/internal/app"
	"pasteslot/internal/config"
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

func TestPopupRejectsUnknownMode(t *testing.T) {
	if _, err := Popup("unknown", nil, nil); err == nil {
		t.Fatal("Popup accepted an unknown mode")
	}
}

func TestPopupCreatesSharedPasteAndSaveViews(t *testing.T) {
	for _, mode := range []app.Mode{app.ModePaste, app.ModeSave} {
		view, err := Popup(mode, []config.Slot{{ID: "slot", Name: "Slot", Text: "value", QuickKey: "1"}}, nil, nil)
		if err != nil || view == nil {
			t.Fatalf("Popup(%q) = (%v, %v), want a view without initializing a native window", mode, view, err)
		}
	}
}

func TestSelectionNavigationStartsAndStopsAtBounds(t *testing.T) {
	if got := initialSelection(0); got != -1 {
		t.Fatalf("initialSelection(0) = %d, want -1", got)
	}
	if got := initialSelection(3); got != 0 {
		t.Fatalf("initialSelection(3) = %d, want 0", got)
	}
	for _, test := range []struct {
		name         string
		index, delta int
		count        int
		want         int
	}{
		{"up from first", 0, -1, 3, 0},
		{"down from first", 0, 1, 3, 1},
		{"down from last", 2, 1, 3, 2},
		{"up from last", 2, -1, 3, 1},
		{"empty", -1, 1, 0, -1},
		{"recover invalid", -1, 1, 2, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := moveSelection(test.index, test.delta, test.count); got != test.want {
				t.Fatalf("moveSelection(%d, %d, %d) = %d, want %d", test.index, test.delta, test.count, got, test.want)
			}
		})
	}
}

func TestQuickKeyMapsOnlySupportedSingleCharacters(t *testing.T) {
	for _, test := range []struct {
		key  string
		want ui.Key
	}{
		{"1", ui.Key1}, {"0", ui.Key0}, {"a", ui.KeyA}, {"Z", ui.KeyZ},
	} {
		got, ok := quickKeyToUIKey(test.key)
		if !ok || got != test.want {
			t.Errorf("quickKeyToUIKey(%q) = (%v, %t), want (%v, true)", test.key, got, ok, test.want)
		}
	}
}

func TestEveryConfigValidQuickKeyHasOneUIBinding(t *testing.T) {
	keys := make([]string, 0, 62)
	for key := byte('0'); key <= '9'; key++ {
		keys = append(keys, string(key))
	}
	for key := byte('A'); key <= 'Z'; key++ {
		keys = append(keys, string(key), strings.ToLower(string(key)))
	}
	for _, key := range keys {
		candidate := config.Defaults()
		candidate.Slots = []config.Slot{{ID: "slot", Name: "Slot", QuickKey: key}}
		if err := candidate.Validate(); err != nil {
			t.Fatalf("config rejected supported quick key %q: %v", key, err)
		}
		mapped, ok := quickKeyToUIKey(key)
		bindings := quickKeyBindings(candidate.Slots)
		if !ok || len(bindings) != 1 || bindings[0].key != mapped || bindings[0].index != 0 {
			t.Errorf("config-valid key %q maps to %v/%t and bindings %#v", key, mapped, ok, bindings)
		}
	}
}

func TestUnsupportedQuickKeyIsRejectedBeforePopupBinding(t *testing.T) {
	candidate := config.Defaults()
	candidate.Slots[0].QuickKey = "F1"
	if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), "invalid quick key") {
		t.Fatalf("config validation error = %v, want unsupported quick-key error", err)
	}
	if _, ok := quickKeyToUIKey("F1"); ok {
		t.Fatal("unsupported quick key unexpectedly maps to a GOUI key")
	}
}

func TestQuickKeyBindingsOmitDuplicateDirectInput(t *testing.T) {
	slots := []config.Slot{
		{ID: "one", QuickKey: "1"},
		{ID: "two", QuickKey: "2"},
		{ID: "duplicate", QuickKey: "1"},
	}
	bindings := quickKeyBindings(slots)
	if len(bindings) != 1 || bindings[0].key != ui.Key2 || bindings[0].index != 1 {
		t.Fatalf("quickKeyBindings = %#v, want only key 2 for index 1", bindings)
	}
}

func TestClickSelectsStableSlotID(t *testing.T) {
	slots := []config.Slot{{ID: "clicked", Name: "Clicked", Text: "value"}}
	var got string
	selectionHandlerFor(app.ModePaste, slots, "clicked", func(id string) { got = id })()
	if got != "clicked" {
		t.Fatalf("click selected %q, want stable ID %q", got, "clicked")
	}
}

func TestPopupSelectionDispatchesStableIDToCoordinatorByMode(t *testing.T) {
	cfg := config.Defaults()
	cfg.Slots[1].Text = "paste text"
	coordinator, err := app.NewCoordinator(cfg)
	if err != nil {
		t.Fatal(err)
	}

	if got := coordinator.Dispatch(app.OpenPopup{Mode: app.ModePaste}); got.Err != nil {
		t.Fatal(got.Err)
	}
	var paste app.Transition
	selectionHandlerFor(app.ModePaste, cfg.Slots, "slot-2", func(id string) {
		paste = coordinator.Dispatch(app.SelectSlot{SlotID: id})
	})()
	if paste.Err != nil || paste.Effect == nil || paste.Effect.Kind != app.EffectPaste || paste.Effect.SlotID != "slot-2" || paste.Effect.Text != "paste text" {
		t.Fatalf("paste selection transition: %+v", paste)
	}

	if got := coordinator.Dispatch(app.OperationCompleted{ID: paste.Effect.ID, Succeeded: true}); got.Err != nil {
		t.Fatal(got.Err)
	}
	if got := coordinator.Dispatch(app.OpenPopup{Mode: app.ModeSave}); got.Err != nil {
		t.Fatal(got.Err)
	}
	capture := coordinator.Dispatch(app.BeginCapture{})
	if capture.Err != nil || capture.Effect == nil {
		t.Fatal(capture.Err)
	}
	if got := coordinator.Dispatch(app.CaptureSucceeded{ID: capture.Effect.ID, Text: "captured text", ClipboardRestored: true}); got.Err != nil {
		t.Fatal(got.Err)
	}
	var save app.Transition
	selectionHandlerFor(app.ModeSave, cfg.Slots, "slot-3", func(id string) {
		save = coordinator.Dispatch(app.SelectSlot{SlotID: id})
	})()
	if save.Err != nil || save.Effect == nil || save.Effect.Kind != app.EffectSave || save.Effect.SlotID != "slot-3" || save.Effect.Text != "captured text" {
		t.Fatalf("save selection transition: %+v", save)
	}
}

func TestPopupEscapeCancellationLeavesCoordinatorConfigUnchanged(t *testing.T) {
	cfg := config.Defaults()
	coordinator, err := app.NewCoordinator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := coordinator.Dispatch(app.OpenPopup{Mode: app.ModeSave}); got.Err != nil {
		t.Fatal(got.Err)
	}
	capture := coordinator.Dispatch(app.BeginCapture{})
	if capture.Err != nil || capture.Effect == nil {
		t.Fatal(capture.Err)
	}
	if got := coordinator.Dispatch(app.CaptureSucceeded{ID: capture.Effect.ID, Text: "transient text", ClipboardRestored: true}); got.Err != nil {
		t.Fatal(got.Err)
	}
	var cancelled app.Transition
	cancelHandler(func() { cancelled = coordinator.Dispatch(app.Cancel{}) })()
	if cancelled.Err != nil || cancelled.State.PopupOpen || cancelled.State.Phase != app.PhaseIdle || cancelled.State.CapturedText != "" {
		t.Fatalf("Escape cancellation transition: %+v", cancelled)
	}
	if !reflect.DeepEqual(cancelled.State.Config, cfg) {
		t.Fatal("Escape cancellation changed coordinator config")
	}
}

func TestEnterAndQuickKeySelectStableIDs(t *testing.T) {
	slots := []config.Slot{
		{ID: "slot-one", Name: "One", Text: "content", QuickKey: "1"},
		{ID: "slot-two", Name: "Two", Text: "content", QuickKey: "2"},
	}
	for _, index := range []int{0, 1} {
		var got string
		selectIndex(index, slots, app.ModePaste, func(id string) { got = id })
		if got != slots[index].ID {
			t.Errorf("selectIndex(%d) selected %q, want %q", index, got, slots[index].ID)
		}
	}
	var got string
	for _, binding := range quickKeyBindings(slots) {
		if binding.key == ui.Key2 {
			selectIndex(binding.index, slots, app.ModeSave, func(id string) { got = id })
		}
	}
	if got != "slot-two" {
		t.Fatalf("configured quick key selected %q, want stable ID %q", got, "slot-two")
	}
}

func TestEmptyPasteIsExplainedAndCannotSelect(t *testing.T) {
	slots := []config.Slot{{ID: "empty", Name: "Empty", QuickKey: "1"}}
	if !hasEmptySlots(slots) || !slotIsEmpty(slots, "empty") {
		t.Fatal("empty paste slot was not detected")
	}
	if label := activeLabel(slotLabel(slots[0]), true); label == "" {
		t.Fatal("empty slot has no visible active-row label")
	}
	if emptyPasteMessage != "Empty slots cannot be pasted. Choose a slot with saved text." {
		t.Fatalf("unexpected empty paste message: %q", emptyPasteMessage)
	}
	selected := false
	selectionHandlerFor(app.ModePaste, slots, "empty", func(string) { selected = true })()
	selectIndex(0, slots, app.ModePaste, func(string) { selected = true })
	if selected {
		t.Fatal("empty paste slot triggered selection")
	}
}

func TestEmptySaveSlotRemainsSelectableAndTextIsNotRendered(t *testing.T) {
	secret := "private slot text"
	slots := []config.Slot{{ID: "empty", Name: "Name only", Text: "", QuickKey: "1"}}
	var got string
	selectionHandlerFor(app.ModeSave, slots, "empty", func(id string) { got = id })()
	if got != "empty" {
		t.Fatalf("empty save selected %q, want %q", got, "empty")
	}
	if label := slotLabel(config.Slot{ID: "secret", Name: "Name", Text: secret, QuickKey: "2"}); label == secret {
		t.Fatal("slot text was rendered as the row label")
	}
}

func TestEscapeCancelsWithoutSelecting(t *testing.T) {
	selected, cancelled := false, 0
	cancelHandler(func() { cancelled++ })()
	if selected || cancelled != 1 {
		t.Fatalf("Escape result selected=%t cancelled=%d, want false and 1", selected, cancelled)
	}
	cancelHandler(nil)()
}

func TestSelectionHandlerAllowsNilCallback(t *testing.T) {
	selectionHandlerFor(app.ModeSave, []config.Slot{{ID: "slot-stable"}}, "slot-stable", nil)()
}
