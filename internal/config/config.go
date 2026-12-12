// Package config defines the platform-independent persisted configuration model.
package config

import "strconv"

// CurrentVersion is the initial on-disk configuration schema version.
const CurrentVersion = 1

// Modifier names a portable shortcut modifier. Native key codes belong in the
// platform adapter, not in the persisted configuration model.
type Modifier string

const (
	ModifierAlt     Modifier = "alt"
	ModifierControl Modifier = "ctrl"
	ModifierMeta    Modifier = "meta"
	ModifierShift   Modifier = "shift"
)

// Theme selects the application's appearance preference.
type Theme string

const (
	ThemeSystem Theme = "system"
	ThemeLight  Theme = "light"
	ThemeDark   Theme = "dark"
)

// Slot stores one user-editable permanent text slot. ID is stable when the
// slot's display position changes.
type Slot struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Text     string `json:"text"`
	QuickKey string `json:"quick_key"`
}

// Shortcut is a portable key chord. Modifiers are stored in a canonical order:
// ctrl, alt, shift, meta. Key is a symbolic key name, not a native key code.
type Shortcut struct {
	Modifiers []Modifier `json:"modifiers"`
	Key       string     `json:"key"`
}

// Shortcuts groups the global paste and save-to-slot bindings.
type Shortcuts struct {
	Paste Shortcut `json:"paste"`
	Save  Shortcut `json:"save"`
}

// Settings contains user preferences. A preference does not imply that every
// platform supports applying it.
type Settings struct {
	ConfirmOverwrite bool  `json:"confirm_overwrite"`
	Theme            Theme `json:"theme"`
	StartOnLogin     bool  `json:"start_on_login"`
}

// Config is the versioned local JSON document containing slots and settings.
type Config struct {
	Version   int       `json:"version"`
	Slots     []Slot    `json:"slots"`
	Shortcuts Shortcuts `json:"shortcuts"`
	Settings  Settings  `json:"settings"`
}

// Defaults returns a fresh initial configuration. The slot IDs are assigned
// here as stable identifiers and do not depend on later display order.
func Defaults() Config {
	keys := [...]string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "0"}
	slots := make([]Slot, len(keys))
	for i, key := range keys {
		slots[i] = Slot{
			ID:       "slot-" + strconv.Itoa(i+1),
			Name:     "Slot " + strconv.Itoa(i+1),
			QuickKey: key,
		}
	}

	return Config{
		Version: CurrentVersion,
		Slots:   slots,
		Shortcuts: Shortcuts{
			Paste: Shortcut{Modifiers: []Modifier{ModifierControl, ModifierShift}, Key: "V"},
			Save:  Shortcut{Modifiers: []Modifier{ModifierControl, ModifierShift}, Key: "C"},
		},
		Settings: Settings{
			ConfirmOverwrite: true,
			Theme:            ThemeSystem,
			StartOnLogin:     false,
		},
	}
}
