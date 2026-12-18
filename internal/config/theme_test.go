package config

import (
	"encoding/json"
	"testing"
)

func TestThemePreferencesRoundTrip(t *testing.T) {
	for _, theme := range []Theme{ThemeDark, ThemeLight, ThemeSystem} {
		cfg := Defaults()
		cfg.Settings.Theme = theme
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := DecodeJSON(data)
		if err != nil {
			t.Fatal(err)
		}
		if decoded.Settings.Theme != theme {
			t.Fatalf("theme = %s, want %s", decoded.Settings.Theme, theme)
		}
	}
}
