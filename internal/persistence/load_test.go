package persistence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pasteslot/internal/config"
)

func TestLoadConfigMissingFileReturnsFreshDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	first, firstRun, err := LoadConfig(path)
	if err != nil || !firstRun {
		t.Fatalf("LoadConfig() = (%#v, %t, %v), want fresh defaults", first, firstRun, err)
	}
	if !reflect.DeepEqual(first, config.Defaults()) {
		t.Fatalf("missing-file config = %#v, want defaults", first)
	}
	first.Slots[0].Name = "changed"
	second, secondRun, err := LoadConfig(path)
	if err != nil || !secondRun || second.Slots[0].Name != "Slot 1" {
		t.Fatalf("second LoadConfig() = (%#v, %t, %v), want independent defaults", second, secondRun, err)
	}
}

func TestLoadConfigValidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	want := config.Defaults()
	want.Slots[0].Text = "multiline\nUnicode — café"
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, firstRun, err := LoadConfig(path)
	if err != nil || firstRun {
		t.Fatalf("LoadConfig() = (%#v, %t, %v), want loaded file", got, firstRun, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded config = %#v, want %#v", got, want)
	}
}

func TestLoadConfigInvalidFilePreservesSourceAndCurrentConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	original := []byte(`{"version":1,"slots":[{"id":"slot-1","name":"private text","text":"do not include this in diagnostics","quick_key":"1"}],"shortcuts":{},"settings":{}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	current := config.Defaults()
	current.Slots[0].Text = "last valid value"
	firstRun, err := ReloadConfig(path, &current)
	if err == nil || firstRun {
		t.Fatalf("ReloadConfig() = (%t, %v), want validation error", firstRun, err)
	}
	if err.Error() == "" {
		t.Fatal("expected actionable error")
	}
	if strings.Contains(err.Error(), "do not include this") || strings.Contains(err.Error(), "private text") {
		t.Fatalf("error contains config content: %v", err)
	}
	if current.Slots[0].Text != "last valid value" {
		t.Fatalf("failed reload changed active config: %q", current.Slots[0].Text)
	}
	afterBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterBytes, original) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("failed load modified invalid source bytes or modification time")
	}
}

func TestReloadConfigUnsupportedQuickKeyPreservesSourceAndCurrentConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	invalid := config.Defaults()
	invalid.Slots[0].QuickKey = "F1"
	invalid.Slots[0].Text = "private slot text"
	original, err := json.Marshal(invalid)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	current := config.Defaults()
	current.Slots[0].Text = "last valid value"

	firstRun, err := ReloadConfig(path, &current)
	if err == nil || firstRun || !strings.Contains(err.Error(), "invalid quick key") {
		t.Fatalf("ReloadConfig() = (%t, %v), want invalid-quick-key error", firstRun, err)
	}
	if strings.Contains(err.Error(), "private slot text") {
		t.Fatalf("reload error includes slot text: %v", err)
	}
	if current.Slots[0].Text != "last valid value" {
		t.Fatalf("failed reload changed active config: %q", current.Slots[0].Text)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, original) {
		t.Fatal("failed reload modified invalid source bytes")
	}
}

func TestLoadConfigReadFailureIsNotFirstRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid\x00path")
	if _, firstRun, err := LoadConfig(path); err == nil || firstRun {
		t.Fatalf("LoadConfig() = (firstRun=%t, err=%v), want read error", firstRun, err)
	}
}

func TestReloadConfigMissingFileReplacesCurrentWithDefaults(t *testing.T) {
	current := config.Defaults()
	current.Slots[0].Name = "stale"
	firstRun, err := ReloadConfig(filepath.Join(t.TempDir(), "missing.json"), &current)
	if err != nil || !firstRun || current.Slots[0].Name != "Slot 1" {
		t.Fatalf("ReloadConfig() = (firstRun=%t, err=%v), config=%#v", firstRun, err, current)
	}
}
