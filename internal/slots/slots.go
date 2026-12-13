// Package slots implements platform-independent slot operations.
package slots

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"pasteslot/internal/config"
)

// SaveStatus describes whether a save was applied or is waiting for confirmation.
type SaveStatus uint8

const (
	SaveApplied SaveStatus = iota
	SaveConfirmationRequired
)

var (
	ErrInvalidConfig = errors.New("slot operation: invalid configuration")
	ErrSlotNotFound  = errors.New("slot operation: slot not found")
	ErrSlotEmpty     = errors.New("slot operation: slot is empty")
	ErrInvalidSlot   = errors.New("slot operation: slot ID, name, and quick key are required")
	ErrDuplicateKey  = errors.New("slot operation: quick key already exists")
)

// Create adds a slot with the first available stable ID in the slot-N sequence.
// It does not impose a limit based on the ten first-run defaults.
func Create(cfg config.Config, name, text, quickKey string) (config.Config, config.Slot, error) {
	if err := validateConfig(cfg); err != nil {
		return config.Config{}, config.Slot{}, err
	}
	if strings.TrimSpace(name) == "" || strings.TrimSpace(quickKey) == "" || strings.TrimSpace(quickKey) != quickKey {
		return config.Config{}, config.Slot{}, ErrInvalidSlot
	}
	if hasQuickKey(cfg.Slots, quickKey, "") {
		return config.Config{}, config.Slot{}, ErrDuplicateKey
	}

	id := nextID(cfg.Slots)
	slot := config.Slot{ID: id, Name: name, Text: text, QuickKey: quickKey}
	updated := cloneConfig(cfg)
	updated.Slots = append(updated.Slots, slot)
	return updated, slot, nil
}

// Update replaces the editable fields of an existing slot while preserving its
// stable ID and position. The original config is never mutated.
func Update(cfg config.Config, id, name, text, quickKey string) (config.Config, error) {
	if err := validateConfig(cfg); err != nil {
		return config.Config{}, err
	}
	index := slotIndex(cfg.Slots, id)
	if index < 0 {
		return config.Config{}, ErrSlotNotFound
	}
	if strings.TrimSpace(name) == "" || strings.TrimSpace(quickKey) == "" || strings.TrimSpace(quickKey) != quickKey {
		return config.Config{}, ErrInvalidSlot
	}
	if hasQuickKey(cfg.Slots, quickKey, id) {
		return config.Config{}, ErrDuplicateKey
	}

	updated := cloneConfig(cfg)
	updated.Slots[index].Name = name
	updated.Slots[index].Text = text
	updated.Slots[index].QuickKey = quickKey
	return updated, nil
}

// PasteText returns text only when the requested slot exists and is non-empty.
func PasteText(cfg config.Config, id string) (string, error) {
	if err := validateConfig(cfg); err != nil {
		return "", err
	}
	index := slotIndex(cfg.Slots, id)
	if index < 0 {
		return "", ErrSlotNotFound
	}
	if cfg.Slots[index].Text == "" {
		return "", ErrSlotEmpty
	}
	return cfg.Slots[index].Text, nil
}

// SaveText applies captured text to a slot. If overwrite confirmation is
// enabled, replacing non-empty text requires overwriteConfirmed=true. A
// confirmation-required result returns the original config unchanged.
func SaveText(cfg config.Config, id, text string, overwriteConfirmed bool) (config.Config, SaveStatus, error) {
	if err := validateConfig(cfg); err != nil {
		return config.Config{}, SaveApplied, err
	}
	index := slotIndex(cfg.Slots, id)
	if index < 0 {
		return config.Config{}, SaveApplied, ErrSlotNotFound
	}
	if cfg.Slots[index].Text != "" && cfg.Settings.ConfirmOverwrite && !overwriteConfirmed {
		return cloneConfig(cfg), SaveConfirmationRequired, nil
	}

	updated := cloneConfig(cfg)
	updated.Slots[index].Text = text
	return updated, SaveApplied, nil
}

func validateConfig(cfg config.Config) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	return nil
}

func cloneConfig(cfg config.Config) config.Config {
	copyOf := cfg
	copyOf.Slots = append([]config.Slot(nil), cfg.Slots...)
	copyOf.Shortcuts.Paste.Modifiers = append([]config.Modifier(nil), cfg.Shortcuts.Paste.Modifiers...)
	copyOf.Shortcuts.Save.Modifiers = append([]config.Modifier(nil), cfg.Shortcuts.Save.Modifiers...)
	return copyOf
}

func slotIndex(slots []config.Slot, id string) int {
	for index := range slots {
		if slots[index].ID == id {
			return index
		}
	}
	return -1
}

func hasQuickKey(slots []config.Slot, quickKey, exceptID string) bool {
	for _, slot := range slots {
		if slot.ID != exceptID && strings.EqualFold(slot.QuickKey, quickKey) {
			return true
		}
	}
	return false
}

func nextID(slots []config.Slot) string {
	used := make(map[string]struct{}, len(slots))
	for _, slot := range slots {
		used[slot.ID] = struct{}{}
	}
	for candidate := 1; ; candidate++ {
		id := "slot-" + strconv.Itoa(candidate)
		if _, exists := used[id]; !exists {
			return id
		}
	}
}
