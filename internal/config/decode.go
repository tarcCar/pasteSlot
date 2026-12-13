package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

var errDuplicateJSONKey = errors.New("configuration JSON contains duplicate object keys")
var errUnknownJSONField = errors.New("configuration JSON contains an unknown field")

var jsonFields = map[string]map[string]string{
	"root":      {"version": "", "slots": "slots", "shortcuts": "shortcuts", "settings": "settings"},
	"slot":      {"id": "", "name": "", "text": "", "quick_key": ""},
	"shortcuts": {"paste": "shortcut", "save": "shortcut"},
	"shortcut":  {"modifiers": "", "key": ""},
	"settings":  {"confirm_overwrite": "", "theme": "", "start_on_login": ""},
}

type slotDocument struct {
	ID       *string `json:"id"`
	Name     *string `json:"name"`
	Text     *string `json:"text"`
	QuickKey *string `json:"quick_key"`
}

type shortcutDocument struct {
	Modifiers *[]Modifier `json:"modifiers"`
	Key       *string     `json:"key"`
}

type shortcutsDocument struct {
	Paste *shortcutDocument `json:"paste"`
	Save  *shortcutDocument `json:"save"`
}

type settingsDocument struct {
	ConfirmOverwrite *bool  `json:"confirm_overwrite"`
	Theme            *Theme `json:"theme"`
	StartOnLogin     *bool  `json:"start_on_login"`
}

type configDocument struct {
	Version   *int               `json:"version"`
	Slots     *[]slotDocument    `json:"slots"`
	Shortcuts *shortcutsDocument `json:"shortcuts"`
	Settings  *settingsDocument  `json:"settings"`
}

// DecodeJSON decodes and validates one complete versioned configuration
// document. Errors describe the invalid category without including document
// values, which may contain user text.
func DecodeJSON(data []byte) (Config, error) {
	if !utf8.Valid(data) {
		return Config{}, errors.New("configuration JSON is malformed")
	}
	if err := checkJSONKeys(data); err != nil {
		if errors.Is(err, errDuplicateJSONKey) {
			return Config{}, err
		}
		if errors.Is(err, errUnknownJSONField) {
			return Config{}, err
		}
		return Config{}, errors.New("configuration JSON is malformed")
	}

	var document configDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return Config{}, safeDecodeError(err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("configuration JSON must contain exactly one document")
	}
	if document.Version == nil || document.Slots == nil || document.Shortcuts == nil || document.Shortcuts.Paste == nil || document.Shortcuts.Save == nil || document.Settings == nil ||
		document.Settings.ConfirmOverwrite == nil || document.Settings.Theme == nil || document.Settings.StartOnLogin == nil {
		return Config{}, errors.New("configuration JSON is missing required fields")
	}

	// Version 1 is the first persisted schema. Dispatch is explicit so a real
	// migration can be added when an older supported format exists.
	switch *document.Version {
	case CurrentVersion:
	default:
		return Config{}, fmt.Errorf("configuration version %d is unsupported", *document.Version)
	}

	result := Config{
		Version: *document.Version,
		Slots:   make([]Slot, len(*document.Slots)),
		Shortcuts: Shortcuts{
			Paste: shortcutFromDocument(document.Shortcuts.Paste),
			Save:  shortcutFromDocument(document.Shortcuts.Save),
		},
		Settings: Settings{
			ConfirmOverwrite: *document.Settings.ConfirmOverwrite,
			Theme:            *document.Settings.Theme,
			StartOnLogin:     *document.Settings.StartOnLogin,
		},
	}
	for i, slot := range *document.Slots {
		if slot.ID == nil || slot.Name == nil || slot.Text == nil || slot.QuickKey == nil {
			return Config{}, fmt.Errorf("configuration slot %d is missing required fields", i+1)
		}
		result.Slots[i] = Slot{ID: *slot.ID, Name: *slot.Name, Text: *slot.Text, QuickKey: *slot.QuickKey}
	}
	if err := result.Validate(); err != nil {
		return Config{}, err
	}
	return result, nil
}

func shortcutFromDocument(document *shortcutDocument) Shortcut {
	if document == nil || document.Modifiers == nil || document.Key == nil {
		return Shortcut{}
	}
	return Shortcut{Modifiers: *document.Modifiers, Key: *document.Key}
}

func safeDecodeError(err error) error {
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	switch {
	case strings.Contains(err.Error(), "unknown field"):
		return errors.New("configuration JSON contains an unknown field")
	case errors.As(err, &syntaxErr):
		return errors.New("configuration JSON is malformed")
	case errors.As(err, &typeErr):
		return errors.New("configuration JSON has a value of the wrong type")
	default:
		return errors.New("configuration JSON could not be decoded")
	}
}

func checkJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := scanJSONValue(decoder, "root"); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("configuration JSON contains trailing data")
		}
		return err
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder, context string) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("invalid JSON object key")
			}
			if _, ok := seen[key]; ok {
				return errDuplicateJSONKey
			}
			seen[key] = struct{}{}
			childContext, ok := jsonFields[context][key]
			if !ok {
				return errUnknownJSONField
			}
			if err := scanJSONValue(decoder, childContext); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	case '[':
		for decoder.More() {
			childContext := ""
			if context == "slots" {
				childContext = "slot"
			}
			if err := scanJSONValue(decoder, childContext); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	default:
		return errors.New("unexpected JSON delimiter")
	}
}

// Validate checks the documented version 1 schema invariants.
func (c Config) Validate() error {
	if c.Version != CurrentVersion {
		return fmt.Errorf("configuration version %d is unsupported", c.Version)
	}
	if len(c.Slots) == 0 {
		return errors.New("configuration must contain at least one slot")
	}
	ids := make(map[string]struct{}, len(c.Slots))
	quickKeys := make(map[string]struct{}, len(c.Slots))
	for i, slot := range c.Slots {
		if strings.TrimSpace(slot.ID) == "" {
			return fmt.Errorf("slot %d has an empty ID", i+1)
		}
		if _, exists := ids[slot.ID]; exists {
			return fmt.Errorf("slot %d has a duplicate ID", i+1)
		}
		ids[slot.ID] = struct{}{}
		if strings.TrimSpace(slot.Name) == "" {
			return fmt.Errorf("slot %d has an empty name", i+1)
		}
		key := strings.ToLower(slot.QuickKey)
		if key == "" {
			return fmt.Errorf("slot %d has an empty quick key", i+1)
		}
		if strings.TrimSpace(slot.QuickKey) != slot.QuickKey {
			return fmt.Errorf("slot %d has an invalid quick key", i+1)
		}
		if !validQuickKey(slot.QuickKey) {
			return fmt.Errorf("slot %d has an invalid quick key; use one ASCII letter or digit", i+1)
		}
		if _, exists := quickKeys[key]; exists {
			return fmt.Errorf("slot %d has a duplicate quick key", i+1)
		}
		quickKeys[key] = struct{}{}
	}
	if err := validateShortcut("paste", c.Shortcuts.Paste); err != nil {
		return err
	}
	if err := validateShortcut("save", c.Shortcuts.Save); err != nil {
		return err
	}
	if shortcutID(c.Shortcuts.Paste) == shortcutID(c.Shortcuts.Save) {
		return errors.New("paste and save shortcuts conflict")
	}
	switch c.Settings.Theme {
	case ThemeSystem, ThemeLight, ThemeDark:
	default:
		return errors.New("settings theme is invalid")
	}
	return nil
}

func validQuickKey(key string) bool {
	if len(key) != 1 {
		return false
	}
	character := key[0]
	return character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' || character >= '0' && character <= '9'
}

func validateShortcut(name string, shortcut Shortcut) error {
	if len(shortcut.Modifiers) == 0 || len(shortcut.Modifiers) > 4 {
		return fmt.Errorf("%s shortcut must include one or more modifiers", name)
	}
	order := map[Modifier]int{ModifierControl: 0, ModifierAlt: 1, ModifierShift: 2, ModifierMeta: 3}
	last := -1
	for _, modifier := range shortcut.Modifiers {
		position, ok := order[modifier]
		if !ok || position <= last {
			return fmt.Errorf("%s shortcut modifiers are invalid or not in canonical order", name)
		}
		last = position
	}
	if strings.TrimSpace(shortcut.Key) == "" || strings.ContainsAny(shortcut.Key, " \t\r\n") {
		return fmt.Errorf("%s shortcut key is empty or invalid", name)
	}
	return nil
}

func shortcutID(shortcut Shortcut) string {
	parts := make([]string, 0, len(shortcut.Modifiers)+1)
	for _, modifier := range shortcut.Modifiers {
		parts = append(parts, string(modifier))
	}
	parts = append(parts, shortcut.Key)
	return strings.ToLower(strings.Join(parts, "\x00"))
}
