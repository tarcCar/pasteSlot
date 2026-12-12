package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

func TestDefaults(t *testing.T) {
	got := Defaults()
	if CurrentVersion != 1 {
		t.Fatalf("CurrentVersion = %d, want 1", CurrentVersion)
	}
	if got.Version != CurrentVersion {
		t.Fatalf("version = %d, want %d", got.Version, CurrentVersion)
	}
	if len(got.Slots) != 10 {
		t.Fatalf("slot count = %d, want 10", len(got.Slots))
	}

	keys := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "0"}
	seen := make(map[string]bool, len(keys))
	for i, slot := range got.Slots {
		wantID := fmt.Sprintf("slot-%d", i+1)
		wantName := fmt.Sprintf("Slot %d", i+1)
		if i == 9 {
			wantID = "slot-10"
			wantName = "Slot 10"
		}
		if slot.ID != wantID || slot.Name != wantName || slot.QuickKey != keys[i] {
			t.Errorf("slot[%d] = %#v, want ID %q, name %q, quick key %q", i, slot, wantID, wantName, keys[i])
		}
		if slot.Text != "" {
			t.Errorf("slot[%d] default text = %q, want empty", i, slot.Text)
		}
		if seen[slot.QuickKey] {
			t.Errorf("duplicate default quick key %q", slot.QuickKey)
		}
		seen[slot.QuickKey] = true
	}

	wantChord := func(key string) Shortcut {
		return Shortcut{Modifiers: []Modifier{ModifierControl, ModifierShift}, Key: key}
	}
	if !reflect.DeepEqual(got.Shortcuts.Paste, wantChord("V")) {
		t.Errorf("paste shortcut = %#v, want Ctrl+Shift+V", got.Shortcuts.Paste)
	}
	if !reflect.DeepEqual(got.Shortcuts.Save, wantChord("C")) {
		t.Errorf("save shortcut = %#v, want Ctrl+Shift+C", got.Shortcuts.Save)
	}
	if !got.Settings.ConfirmOverwrite {
		t.Error("overwrite confirmation default = false, want true")
	}
	if got.Settings.Theme != ThemeSystem {
		t.Errorf("theme default = %q, want %q", got.Settings.Theme, ThemeSystem)
	}
	if got.Settings.StartOnLogin {
		t.Error("start-on-login default = true, want false")
	}
}

func TestDefaultsReturnsIndependentValues(t *testing.T) {
	first := Defaults()
	second := Defaults()
	first.Slots[0].Name = "changed"
	first.Shortcuts.Paste.Modifiers[0] = ModifierMeta
	if second.Slots[0].Name != "Slot 1" {
		t.Errorf("second default slot name = %q, want independent default", second.Slots[0].Name)
	}
	if second.Shortcuts.Paste.Modifiers[0] != ModifierControl {
		t.Errorf("second default modifier = %q, want independent default", second.Shortcuts.Paste.Modifiers[0])
	}
}

func TestDefaultJSONShape(t *testing.T) {
	data, err := json.Marshal(Defaults())
	if err != nil {
		t.Fatalf("marshal defaults: %v", err)
	}

	var got map[string]json.RawMessage
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal JSON shape: %v", err)
	}
	for _, key := range []string{"version", "slots", "shortcuts", "settings"} {
		if _, ok := got[key]; !ok {
			t.Errorf("top-level JSON is missing %q: %s", key, data)
		}
	}
	var slots []map[string]json.RawMessage
	if err := json.Unmarshal(got["slots"], &slots); err != nil {
		t.Fatalf("unmarshal slots shape: %v", err)
	}
	for _, key := range []string{"id", "name", "text", "quick_key"} {
		if _, ok := slots[0][key]; !ok {
			t.Errorf("slot JSON is missing %q: %s", key, got["slots"])
		}
	}
	var text string
	if err := json.Unmarshal(slots[0]["text"], &text); err != nil {
		t.Fatalf("unmarshal default slot text: %v", err)
	}
	if text != "" {
		t.Errorf("default slot text JSON = %q, want empty", text)
	}

	var shortcuts map[string]json.RawMessage
	if err := json.Unmarshal(got["shortcuts"], &shortcuts); err != nil {
		t.Fatalf("unmarshal shortcuts shape: %v", err)
	}
	for _, action := range []string{"paste", "save"} {
		var chord map[string]json.RawMessage
		if err := json.Unmarshal(shortcuts[action], &chord); err != nil {
			t.Fatalf("unmarshal %s shortcut: %v", action, err)
		}
		for _, key := range []string{"modifiers", "key"} {
			if _, ok := chord[key]; !ok {
				t.Errorf("%s shortcut JSON is missing %q", action, key)
			}
		}
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(got["settings"], &settings); err != nil {
		t.Fatalf("unmarshal settings shape: %v", err)
	}
	for _, key := range []string{"confirm_overwrite", "theme", "start_on_login"} {
		if _, ok := settings[key]; !ok {
			t.Errorf("settings JSON is missing %q", key)
		}
	}
}
