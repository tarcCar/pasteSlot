package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeJSONAcceptsVersionOneAndPreservesText(t *testing.T) {
	want := Defaults()
	want.Slots[0].Text = "line one\nline two — 日本語 🧪"
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeJSON(data)
	if err != nil {
		t.Fatalf("DecodeJSON() error = %v", err)
	}
	if got.Slots[0].Text != want.Slots[0].Text {
		t.Fatalf("slot text = %q, want exact Unicode/multiline value", got.Slots[0].Text)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("defaults did not validate: %v", err)
	}
}

func TestValidateAndDecodeAcceptEveryASCIILetterAndDigitQuickKey(t *testing.T) {
	keys := make([]string, 0, 62)
	for key := byte('0'); key <= '9'; key++ {
		keys = append(keys, string(key))
	}
	for key := byte('A'); key <= 'Z'; key++ {
		keys = append(keys, string(key), strings.ToLower(string(key)))
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			candidate := Defaults()
			candidate.Slots = []Slot{{ID: "slot", Name: "Slot", QuickKey: key}}
			if err := candidate.Validate(); err != nil {
				t.Fatalf("Validate() rejected supported quick key %q: %v", key, err)
			}
			data, err := json.Marshal(candidate)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeJSON(data); err != nil {
				t.Fatalf("DecodeJSON() rejected supported quick key %q: %v", key, err)
			}
		})
	}
}

func TestDecodeJSONRejectsDuplicateSlotIDsAndQuickKeys(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{
			name: "duplicate slot ID",
			mutate: func(candidate *Config) {
				candidate.Slots[1].ID = candidate.Slots[0].ID
			},
			want: "duplicate ID",
		},
		{
			name: "duplicate quick key",
			mutate: func(candidate *Config) {
				candidate.Slots[1].QuickKey = candidate.Slots[0].QuickKey
			},
			want: "duplicate quick key",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := Defaults()
			candidate.Slots[0].Text = "private slot text must not appear in errors"
			test.mutate(&candidate)
			data, err := json.Marshal(candidate)
			if err != nil {
				t.Fatalf("marshal invalid config: %v", err)
			}

			_, err = DecodeJSON(data)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("DecodeJSON() error = %v, want category %q", err, test.want)
			}
			if strings.Contains(err.Error(), "private slot text") {
				t.Fatalf("DecodeJSON() error contains slot text: %v", err)
			}
		})
	}
}

func TestValidateRejectsCaseInsensitiveQuickKeyCollision(t *testing.T) {
	candidate := Defaults()
	candidate.Slots[0].QuickKey = "A"
	candidate.Slots[1].QuickKey = "a"
	if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate quick key") {
		t.Fatalf("Validate() error = %v, want case-insensitive duplicate quick key", err)
	}
}

func TestDecodeJSONRejectsMalformedDocuments(t *testing.T) {
	base := `{"version":1,"slots":[{"id":"slot-1","name":"Slot 1","text":"","quick_key":"1"}],"shortcuts":{"paste":{"modifiers":["ctrl","shift"],"key":"V"},"save":{"modifiers":["ctrl","shift"],"key":"C"}},"settings":{"confirm_overwrite":true,"theme":"system","start_on_login":false}}`
	tests := []struct {
		name string
		data string
		want string
	}{
		{"malformed", `{"version":`, "malformed"},
		{"trailing document", base + ` {}`, "malformed"},
		{"unknown field", strings.Replace(base, `"version":1`, `"version":1,"typo":true`, 1), "unknown field"},
		{"noncanonical field casing", strings.Replace(base, `"version":1`, `"Version":1`, 1), "unknown field"},
		{"duplicate key", strings.Replace(base, `"version":1`, `"version":1,"version":1`, 1), "duplicate"},
		{"missing required field", strings.Replace(base, `,"text":""`, "", 1), "missing"},
		{"wrong type", strings.Replace(base, `"version":1`, `"version":"1"`, 1), "wrong type"},
		{"unsupported older version", strings.Replace(base, `"version":1`, `"version":0`, 1), "unsupported"},
		{"unsupported future version", strings.Replace(base, `"version":1`, `"version":2`, 1), "unsupported"},
		{"invalid theme", strings.Replace(base, `"theme":"system"`, `"theme":"neon"`, 1), "theme"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := DecodeJSON([]byte(test.data))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("DecodeJSON() error = %v, want category %q", err, test.want)
			}
		})
	}
}

func TestValidateRejectsInvalidSlotAndShortcutInvariants(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Config)
		want   string
	}{
		{"empty ID", func(c *Config) { c.Slots[0].ID = " " }, "empty ID"},
		{"duplicate ID", func(c *Config) { c.Slots[1].ID = c.Slots[0].ID }, "duplicate ID"},
		{"empty quick key", func(c *Config) { c.Slots[0].QuickKey = "" }, "empty quick key"},
		{"multi-character quick key", func(c *Config) { c.Slots[0].QuickKey = "F1" }, "invalid quick key"},
		{"two-letter quick key", func(c *Config) { c.Slots[0].QuickKey = "ab" }, "invalid quick key"},
		{"punctuation quick key", func(c *Config) { c.Slots[0].QuickKey = "!" }, "invalid quick key"},
		{"non-ASCII quick key", func(c *Config) { c.Slots[0].QuickKey = "é" }, "invalid quick key"},
		{"surrounding whitespace quick key", func(c *Config) { c.Slots[0].QuickKey = " 1" }, "invalid quick key"},
		{"duplicate quick key", func(c *Config) { c.Slots[1].QuickKey = "1" }, "duplicate quick key"},
		{"empty name", func(c *Config) { c.Slots[0].Name = " " }, "empty name"},
		{"missing modifiers", func(c *Config) { c.Shortcuts.Paste.Modifiers = nil }, "modifiers"},
		{"unknown modifier", func(c *Config) { c.Shortcuts.Paste.Modifiers[0] = "super" }, "modifiers"},
		{"noncanonical modifier order", func(c *Config) { c.Shortcuts.Paste.Modifiers = []Modifier{ModifierShift, ModifierControl} }, "canonical order"},
		{"empty shortcut key", func(c *Config) { c.Shortcuts.Paste.Key = " " }, "key"},
		{"shortcut collision", func(c *Config) { c.Shortcuts.Save = c.Shortcuts.Paste }, "conflict"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := Defaults()
			test.change(&candidate)
			if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate() error = %v, want category %q", err, test.want)
			}
		})
	}
}
