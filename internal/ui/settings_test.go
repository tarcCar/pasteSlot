package ui

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"pasteslot/internal/config"
)

func TestSettingsSessionCopiesConfigAndCommitsOnlyAfterPersistence(t *testing.T) {
	original := config.Defaults()
	original.Slots[0].Text = "first line\nsecond line 日本語"
	calls := 0
	var persisted config.Config
	session, err := NewSettingsSession(original, func(candidate config.Config) error {
		calls++
		persisted = cloneSettingsConfig(candidate)
		candidate.Slots[0].Name = "callback mutation"
		candidate.Shortcuts.Paste.Modifiers[0] = config.ModifierMeta
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	draft := session.Draft()
	draft.Slots[0].Text = "edited\nmultiline текст"
	draft.Slots[0].QuickKey = "Q"
	draft.Shortcuts.Paste = config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt}, Key: "F9"}
	draft.Settings.ConfirmOverwrite = false
	session.SetDraft(draft)
	if got := session.Active(); !reflect.DeepEqual(got, original) {
		t.Fatalf("editing the draft mutated active config: %#v", got)
	}
	if err := session.Save(); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("persist calls = %d, want 1", calls)
	}
	if !reflect.DeepEqual(session.Active(), persisted) {
		t.Fatal("successful save did not commit the persisted candidate")
	}
	if persisted.Slots[0].ID != original.Slots[0].ID || persisted.Slots[0].Text != "edited\nmultiline текст" || persisted.Slots[1].ID != original.Slots[1].ID {
		t.Fatalf("slot identities/order or multiline text changed: %#v", persisted.Slots[:2])
	}
	if persisted.Settings.ConfirmOverwrite {
		t.Fatal("overwrite preference was not updated")
	}
	if persisted.Shortcuts.Paste.Key != "F9" {
		t.Fatalf("paste key = %q, want F9", persisted.Shortcuts.Paste.Key)
	}
	if session.Status() != settingsSavedMessage {
		t.Fatalf("status = %q, want saved", session.Status())
	}
}

func TestSettingsSessionRejectsInvalidDraftBeforePersistence(t *testing.T) {
	calls := 0
	session, err := NewSettingsSession(config.Defaults(), func(config.Config) error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	draft := session.Draft()
	draft.Slots[1].QuickKey = draft.Slots[0].QuickKey
	draft.Slots[0].Text = "private text must not reach status"
	session.SetDraft(draft)

	gotErr := session.Save()
	if gotErr == nil {
		t.Fatal("Save accepted duplicate quick keys")
	}
	if calls != 0 {
		t.Fatalf("persistence called %d times for invalid draft", calls)
	}
	if !reflect.DeepEqual(session.Active(), config.Defaults()) {
		t.Fatal("invalid draft changed active config")
	}
	if strings.Contains(session.Status(), "private text") || session.Status() != settingsValidationMessage {
		t.Fatalf("unsafe or unexpected status %q", session.Status())
	}
}

func TestSettingsSessionPersistenceFailurePreservesActiveAndDraft(t *testing.T) {
	session, err := NewSettingsSession(config.Defaults(), func(candidate config.Config) error {
		if candidate.Slots[0].Text == "clipboard-like secret" {
			return errors.New("write failed: clipboard-like secret")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	draft := session.Draft()
	draft.Slots[0].Text = "clipboard-like secret"
	session.SetDraft(draft)
	gotErr := session.Save()
	if gotErr == nil {
		t.Fatal("Save succeeded despite persistence failure")
	}
	if !reflect.DeepEqual(session.Active(), config.Defaults()) {
		t.Fatal("persistence failure changed active config")
	}
	if session.Draft().Slots[0].Text != "clipboard-like secret" {
		t.Fatal("persistence failure discarded the user's editable draft")
	}
	if strings.Contains(session.Status(), "secret") || strings.Contains(gotErr.Error(), "secret") || session.Status() != settingsSaveFailedMessage {
		t.Fatalf("persistence details leaked through UI feedback: status=%q err=%q", session.Status(), gotErr)
	}
}

func TestSettingsSessionCancelRestoresActiveConfig(t *testing.T) {
	session, err := NewSettingsSession(config.Defaults(), func(config.Config) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	draft := session.Draft()
	draft.Slots[0].Name = "Changed"
	session.SetDraft(draft)
	session.Cancel()
	if !reflect.DeepEqual(session.Draft(), session.Active()) {
		t.Fatal("cancel did not discard edits")
	}
	if session.Status() != settingsCanceledMessage {
		t.Fatalf("status = %q, want cancel", session.Status())
	}
	fields := NewSettingsFields(draft)
	fields.Slots[0].Name.Set("Uncommitted name")
	fields.Slots[0].Text.Set("Uncommitted text")
	resetSettingsFields(fields, session.Draft())
	if fields.Slots[0].Name.Peek() != config.Defaults().Slots[0].Name || fields.Slots[0].Text.Peek() != "" {
		t.Fatal("cancel did not reset the visible form fields")
	}
}

func TestSettingsSessionAsyncFailureRetainsActiveAndDraftForRetry(t *testing.T) {
	session, err := NewSettingsSession(config.Defaults(), nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate := session.Draft()
	candidate.Shortcuts.Paste.Key = "P"
	candidate.Shortcuts.Save.Key = "S"
	session.SetDraft(candidate)
	submitted, err := session.BeginSave()
	if err != nil {
		t.Fatal(err)
	}
	if !session.Saving() || !reflect.DeepEqual(session.Active(), config.Defaults()) {
		t.Fatal("asynchronous save changed active state before completion")
	}
	otherDraft := config.Defaults()
	session.SetDraft(otherDraft)
	session.Cancel()
	if !reflect.DeepEqual(session.Draft(), candidate) {
		t.Fatal("pending save allowed the draft to be replaced or canceled")
	}
	if _, err := session.BeginSave(); err == nil {
		t.Fatal("concurrent asynchronous save was accepted")
	}
	session.CompleteSave(submitted, false, "Shortcut conflict; previous settings remain active.")
	if session.Saving() || !reflect.DeepEqual(session.Active(), config.Defaults()) || !reflect.DeepEqual(session.Draft(), candidate) {
		t.Fatal("failed asynchronous save did not retain active settings and draft")
	}
	session.SetDraft(candidate)
	submitted, err = session.BeginSave()
	if err != nil {
		t.Fatalf("retry BeginSave() error = %v", err)
	}
	session.CompleteSave(submitted, true, "Settings saved and shortcuts updated.")
	if !reflect.DeepEqual(session.Active(), candidate) || session.Status() != "Settings saved and shortcuts updated." {
		t.Fatal("successful asynchronous retry did not commit candidate")
	}
}

func TestSettingsApplyFieldsPreservesIDsAndParsesShortcuts(t *testing.T) {
	candidate := config.Defaults()
	fields := NewSettingsFields(candidate)
	fields.Slots[0].Name.Set("Work email")
	fields.Slots[0].Text.Set("line one\nline two 📨")
	fields.Slots[0].QuickKey.Set("e")
	fields.PasteModifiers.Set("SHIFT + CTRL")
	fields.PasteKey.Set("v")
	fields.SaveModifiers.Set("alt, ctrl")
	fields.SaveKey.Set("F8")
	fields.ConfirmOverwrite.Set(false)
	ids := []string{candidate.Slots[0].ID, candidate.Slots[1].ID}

	if !applyFields(&candidate, fields) {
		t.Fatal("valid form fields were rejected")
	}
	if err := candidate.Validate(); err != nil {
		t.Fatalf("applied candidate is invalid: %v", err)
	}
	if candidate.Slots[0].ID != ids[0] || candidate.Slots[1].ID != ids[1] {
		t.Fatal("form changed stable IDs or slot order")
	}
	if candidate.Slots[0].Text != "line one\nline two 📨" || candidate.Slots[0].QuickKey != "e" {
		t.Fatalf("slot edits were not preserved: %#v", candidate.Slots[0])
	}
	if !reflect.DeepEqual(candidate.Shortcuts.Paste.Modifiers, []config.Modifier{config.ModifierControl, config.ModifierShift}) || candidate.Shortcuts.Paste.Key != "V" {
		t.Fatalf("paste shortcut = %#v", candidate.Shortcuts.Paste)
	}
	if !reflect.DeepEqual(candidate.Shortcuts.Save.Modifiers, []config.Modifier{config.ModifierControl, config.ModifierAlt}) || candidate.Shortcuts.Save.Key != "F8" {
		t.Fatalf("save shortcut = %#v", candidate.Shortcuts.Save)
	}
	if candidate.Settings.ConfirmOverwrite {
		t.Fatal("overwrite confirmation toggle was ignored")
	}
}

func TestSettingsApplyFieldsRejectsInvalidQuickKeyAndShortcuts(t *testing.T) {
	tests := []struct {
		name string
		edit func(*SettingsFields)
	}{
		{name: "quick key collision", edit: func(fields *SettingsFields) { fields.Slots[0].QuickKey.Set(fields.Slots[1].QuickKey.Peek()) }},
		{name: "invalid quick key", edit: func(fields *SettingsFields) { fields.Slots[0].QuickKey.Set("é") }},
		{name: "unknown modifier", edit: func(fields *SettingsFields) { fields.PasteModifiers.Set("ctrl+super") }},
		{name: "duplicate modifier", edit: func(fields *SettingsFields) { fields.PasteModifiers.Set("ctrl+ctrl") }},
		{name: "empty modifiers", edit: func(fields *SettingsFields) { fields.PasteModifiers.Set("") }},
		{name: "shortcut collision", edit: func(fields *SettingsFields) { fields.SaveModifiers.Set("ctrl+shift"); fields.SaveKey.Set("V") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := config.Defaults()
			fields := NewSettingsFields(candidate)
			tt.edit(fields)
			if applyFields(&candidate, fields) && candidate.Validate() == nil {
				t.Fatal("invalid form candidate passed validation")
			}
		})
	}
}

func TestSettingsViewDeclaresStartupUnavailableAndActions(t *testing.T) {
	session, err := NewSettingsSession(config.Defaults(), func(config.Config) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	fields := NewSettingsFields(session.Draft())
	view, err := Settings(session, fields, nil)
	if err != nil {
		t.Fatal(err)
	}
	if view == nil {
		t.Fatal("Settings returned a nil view")
	}
	if !strings.Contains(startupUnavailableMessage, "unavailable") || !strings.Contains(startupUnavailableMessage, "does not change OS startup behavior") {
		t.Fatalf("startup feedback is misleading: %q", startupUnavailableMessage)
	}
	if got := overwriteButtonLabel(false); got != "Overwrite confirmation: Off" {
		t.Fatalf("off label = %q", got)
	}
}

func TestStartupSettingsUseObservedStateAndOnlyChangeConfigAfterExplicitRequest(t *testing.T) {
	cfg := config.Defaults()
	cfg.Settings.StartOnLogin = true // A persisted preference is not observed OS state.
	fields := NewSettingsFieldsWithStartup(cfg, false, false)
	if fields.StartOnLogin.Get() {
		t.Fatal("startup form used the persisted preference instead of the observed disabled state")
	}
	if got := startupButtonLabel(fields.StartOnLogin.Get(), fields.StartupChanged); got != "Start on login: Off" {
		t.Fatalf("startup button label = %q", got)
	}

	candidate := cloneSettingsConfig(cfg)
	if !applyFields(&candidate, fields) {
		t.Fatal("unchanged settings fields did not apply")
	}
	if !candidate.Settings.StartOnLogin {
		t.Fatal("untouched startup field mutated the persisted preference")
	}

	fields.StartOnLogin.Set(true)
	fields.StartupChanged = true
	if !applyFields(&candidate, fields) || !candidate.Settings.StartOnLogin {
		t.Fatal("explicit startup request was not applied to the candidate")
	}
	if got := startupButtonLabel(fields.StartOnLogin.Get(), fields.StartupChanged); got != "Start on login: On (unsaved)" {
		t.Fatalf("pending startup button label = %q", got)
	}
	fields.acceptStartupChange()
	if fields.StartupChanged || fields.startupInitiallyMismatchValue {
		t.Fatal("successful startup apply did not clear pending/mismatch state")
	}
}

func TestUnknownAndMismatchedStartupStatesRemainExplicit(t *testing.T) {
	cfg := config.Defaults()
	cfg.Settings.StartOnLogin = true
	unknown := NewSettingsFieldsWithStartupUnavailable(cfg, startupUnknownMessage)
	if strings.Contains(strings.ToLower(unknown.startupMessage), "off") || !strings.Contains(unknown.startupMessage, "could not be read") {
		t.Fatalf("unknown startup state message = %q", unknown.startupMessage)
	}
	candidate := cloneSettingsConfig(cfg)
	if !applyFields(&candidate, unknown) || !candidate.Settings.StartOnLogin {
		t.Fatal("unknown startup state changed the persisted preference")
	}

	mismatched := NewSettingsFieldsWithStartup(cfg, false, true)
	if !mismatched.startupMismatch || !strings.Contains(mismatched.startupMessage, "different executable") {
		t.Fatalf("mismatched startup state = %#v", mismatched)
	}
	mismatched.StartOnLogin.Set(true)
	mismatched.StartupChanged = true
	resetSettingsFields(mismatched, cfg)
	if !mismatched.startupMismatch || mismatched.StartupChanged || mismatched.StartOnLogin.Get() {
		t.Fatal("cancel did not restore the initial mismatched startup state")
	}
}
