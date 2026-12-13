package slots

import (
	"errors"
	"reflect"
	"testing"

	"pasteslot/internal/config"
)

func TestCreateUsesAvailableStableIDAndAllowsMoreThanTenSlots(t *testing.T) {
	cfg := config.Defaults()
	cfg.Slots = cfg.Slots[:1]
	for i := 0; i < 10; i++ {
		cfg, _, _ = Create(cfg, "Extra", "multiline\n日本語", string(rune('a'+i)))
	}

	updated, created, err := Create(cfg, "Final", "text", "z")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID != "slot-12" {
		t.Errorf("created ID = %q, want slot-12", created.ID)
	}
	if len(updated.Slots) != 12 {
		t.Errorf("slot count = %d, want 12", len(updated.Slots))
	}
	if cfg.Slots[0].Name != "Slot 1" {
		t.Error("Create() mutated input config")
	}
}

func TestCreateRejectsConflictingQuickKeyCaseInsensitively(t *testing.T) {
	cfg := config.Defaults()
	var err error
	cfg, _, err = Create(cfg, "Existing", "text", "a")
	if err != nil {
		t.Fatalf("Create(existing) error = %v", err)
	}
	_, _, err = Create(cfg, "New", "text", "A")
	if !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("Create() error = %v, want ErrDuplicateKey", err)
	}
}

func TestCreateInvalidFieldsReportCallerSuppliedRequirements(t *testing.T) {
	for _, test := range []struct {
		name     string
		quickKey string
	}{
		{name: " ", quickKey: "a"},
		{name: "Name", quickKey: ""},
	} {
		_, _, err := Create(config.Defaults(), test.name, "text", test.quickKey)
		if !errors.Is(err, ErrInvalidSlot) {
			t.Fatalf("Create(%q, %q) error = %v, want ErrInvalidSlot", test.name, test.quickKey, err)
		}
		if got, want := err.Error(), "slot operation: slot name and quick key are required"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	}
}

func TestUpdatePreservesIDAndPositionAndRejectsConflictsWithoutMutation(t *testing.T) {
	cfg := config.Defaults()
	before := cloneConfig(cfg)
	updated, err := Update(cfg, "slot-2", "Renamed", "line one\nline two — café", "x")
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Slots[1].ID != "slot-2" || updated.Slots[1].QuickKey != "x" || updated.Slots[1].Text != "line one\nline two — café" {
		t.Errorf("updated slot = %#v", updated.Slots[1])
	}
	if !reflect.DeepEqual(cfg, before) {
		t.Error("Update() mutated input config")
	}

	got, err := Update(cfg, "slot-2", "Renamed", "replacement", "1")
	if !errors.Is(err, ErrDuplicateKey) || got.Version != 0 {
		t.Errorf("conflicting Update() = (%#v, %v), want empty config and ErrDuplicateKey", got, err)
	}
	if !reflect.DeepEqual(cfg, before) {
		t.Error("rejected Update() mutated input config")
	}
}

func TestUpdateRequiresExistingID(t *testing.T) {
	_, err := Update(config.Defaults(), "missing", "Name", "text", "x")
	if !errors.Is(err, ErrSlotNotFound) {
		t.Fatalf("Update() error = %v, want ErrSlotNotFound", err)
	}
}

func TestPasteTextRejectsEmptySlotAndReturnsExactText(t *testing.T) {
	cfg := config.Defaults()
	if text, err := PasteText(cfg, "slot-1"); text != "" || !errors.Is(err, ErrSlotEmpty) {
		t.Errorf("PasteText(empty) = (%q, %v), want empty and ErrSlotEmpty", text, err)
	}
	cfg.Slots[0].Text = "first\nsecond — 🧪"
	text, err := PasteText(cfg, "slot-1")
	if err != nil || text != cfg.Slots[0].Text {
		t.Errorf("PasteText() = (%q, %v), want exact slot text", text, err)
	}
}

func TestSaveTextEmptySlotAndOverwritePolicy(t *testing.T) {
	cfg := config.Defaults()
	updated, status, err := SaveText(cfg, "slot-1", "first", false)
	if err != nil || status != SaveApplied || updated.Slots[0].Text != "first" {
		t.Fatalf("save empty slot = (%q, %v, %v)", updated.Slots[0].Text, status, err)
	}

	before := cloneConfig(updated)
	pending, status, err := SaveText(updated, "slot-1", "replacement", false)
	if err != nil || status != SaveConfirmationRequired {
		t.Fatalf("overwrite without confirmation = (%v, %v)", status, err)
	}
	if !reflect.DeepEqual(pending, before) || !reflect.DeepEqual(updated, before) {
		t.Fatal("confirmation-required save changed a config")
	}
	pending.Slots[0].Text = "caller edit"
	if updated.Slots[0].Text != "first" {
		t.Fatal("confirmation result aliases the input config")
	}

	confirmed, status, err := SaveText(updated, "slot-1", "replacement", true)
	if err != nil || status != SaveApplied || confirmed.Slots[0].Text != "replacement" {
		t.Errorf("confirmed overwrite = (%q, %v, %v)", confirmed.Slots[0].Text, status, err)
	}

	updated.Settings.ConfirmOverwrite = false
	withoutPrompt, status, err := SaveText(updated, "slot-1", "direct", false)
	if err != nil || status != SaveApplied || withoutPrompt.Slots[0].Text != "direct" {
		t.Errorf("overwrite-disabled save = (%q, %v, %v)", withoutPrompt.Slots[0].Text, status, err)
	}
}

func TestSaveTextRejectsMissingSlot(t *testing.T) {
	_, _, err := SaveText(config.Defaults(), "missing", "text", false)
	if !errors.Is(err, ErrSlotNotFound) {
		t.Fatalf("SaveText() error = %v, want ErrSlotNotFound", err)
	}
}
