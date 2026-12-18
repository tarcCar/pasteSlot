package ui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/golang-gui/goui/style"
	"github.com/golang-gui/goui/ui"

	"pasteslot/internal/config"
)

func TestEffectiveTheme(t *testing.T) {
	for _, tc := range []struct {
		preference config.Theme
		system     ui.ColorScheme
		want       config.Theme
	}{
		{config.ThemeSystem, ui.ColorSchemeDark, config.ThemeDark},
		{config.ThemeSystem, ui.ColorSchemeLight, config.ThemeLight},
		{config.ThemeDark, ui.ColorSchemeLight, config.ThemeDark},
		{config.ThemeLight, ui.ColorSchemeDark, config.ThemeLight},
	} {
		if got := EffectiveTheme(tc.preference, tc.system); got != tc.want {
			t.Errorf("EffectiveTheme(%s, %v) = %s, want %s", tc.preference, tc.system, got, tc.want)
		}
	}
}

func TestThemeStylesHaveDistinctWindowAndSelectionColors(t *testing.T) {
	dark, _ := StyleSheet(config.ThemeDark).Resolve(style.Sel{Name: "window"}).BackgroundColor()
	light, _ := StyleSheet(config.ThemeLight).Resolve(style.Sel{Name: "window"}).BackgroundColor()
	if dark == nil || light == nil || dark == light {
		t.Fatal("window palettes must differ")
	}
	for _, state := range []style.State{style.Normal, style.Disabled} {
		selected := StyleSheet(config.ThemeDark).Resolve(style.Sel{Name: "selected-row", State: state})
		if _, ok := selected.BorderColor(); !ok {
			t.Fatal("selected row requires a visible border")
		}
	}
}

func TestPreviewIsBoundedAndUnicodeSafe(t *testing.T) {
	if got := Preview("  one\n\t two  "); got != "one two" {
		t.Fatalf("unexpected preview %q", got)
	}
	input := strings.Repeat("界", 121)
	got := Preview(input)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 120 || !strings.HasSuffix(got, "…") {
		t.Fatal("preview must be valid Unicode and at most 120 runes")
	}
	if Preview(strings.Repeat("é", 120)) != strings.Repeat("é", 120) {
		t.Fatal("short preview was truncated")
	}
}

func TestSettingsThemeDraftAndCancellation(t *testing.T) {
	cfg := config.Defaults()
	fields := NewSettingsFields(cfg)
	fields.Theme.Set(string(config.ThemeLight))
	candidate := cloneSettingsConfig(cfg)
	if !applyFields(&candidate, fields) || candidate.Settings.Theme != config.ThemeLight {
		t.Fatal("theme missing from candidate")
	}
	session, err := NewSettingsSession(cfg, func(config.Config) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	session.SetDraft(candidate)
	session.Cancel()
	resetSettingsFields(fields, session.Draft())
	if fields.Theme.Peek() != string(cfg.Settings.Theme) || session.Active().Settings.Theme != cfg.Settings.Theme {
		t.Fatal("cancel changed the active theme")
	}
}

func TestThemeSaveFailureKeepsActiveThemeAndDraft(t *testing.T) {
	cfg := config.Defaults()
	session, err := NewSettingsSession(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate := session.Draft()
	candidate.Settings.Theme = config.ThemeLight
	session.SetDraft(candidate)
	snapshot, err := session.BeginSave()
	if err != nil {
		t.Fatal(err)
	}
	session.CompleteSave(snapshot, false, "Save failed.")
	if session.Active().Settings.Theme != config.ThemeDark || session.Draft().Settings.Theme != config.ThemeLight {
		t.Fatal("failed save must preserve the active theme and editable draft")
	}
	snapshot, err = session.BeginSave()
	if err != nil {
		t.Fatal(err)
	}
	session.CompleteSave(snapshot, true, "")
	if session.Active().Settings.Theme != config.ThemeLight {
		t.Fatal("successful save did not activate theme")
	}
}
