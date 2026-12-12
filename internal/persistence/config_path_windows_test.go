//go:build windows

package persistence

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pasteslot/internal/config"
)

func TestConfigPathUnderUserRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "AppData", "Roaming")
	got, err := configPathUnder(root)
	if err != nil {
		t.Fatalf("configPathUnder() error = %v", err)
	}
	want := filepath.Join(root, "PasteSlot", "config.json")
	if got != want {
		t.Fatalf("configPathUnder() = %q, want %q", got, want)
	}
}

func TestConfigPathUnderRejectsEmptyRoot(t *testing.T) {
	for _, root := range []string{"", " \t\r\n"} {
		if _, err := configPathUnder(root); err == nil || !strings.Contains(err.Error(), "user configuration directory is empty") {
			t.Errorf("configPathUnder(%q) error = %v, want contextual empty-root error", root, err)
		}
	}
}

func TestDefaultsIfMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "PasteSlot", "config.json")
	got, firstRun, err := DefaultsIfMissing(path)
	if err != nil {
		t.Fatalf("DefaultsIfMissing() error = %v", err)
	}
	if !firstRun {
		t.Fatal("DefaultsIfMissing() firstRun = false, want true")
	}
	if !reflect.DeepEqual(got, config.Defaults()) {
		t.Fatalf("DefaultsIfMissing() config = %#v, want fresh defaults", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("first-run check created config file; Stat error = %v", err)
	}

	got.Slots[0].Name = "changed"
	second, secondFirstRun, err := DefaultsIfMissing(path)
	if err != nil {
		t.Fatalf("second DefaultsIfMissing() error = %v", err)
	}
	if !secondFirstRun || second.Slots[0].Name != "Slot 1" {
		t.Fatalf("second first-run result = (%#v, %t), want fresh defaults", second, secondFirstRun)
	}
}

func TestDefaultsIfMissingLeavesExistingFileUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	want := []byte("preserve these bytes until the config loader is implemented")
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatalf("write sentinel config: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat sentinel config: %v", err)
	}

	got, firstRun, err := DefaultsIfMissing(path)
	if err != nil {
		t.Fatalf("DefaultsIfMissing() error = %v", err)
	}
	if firstRun {
		t.Fatal("DefaultsIfMissing() firstRun = true for existing file")
	}
	if !reflect.DeepEqual(got, config.Config{}) {
		t.Fatalf("existing-file config = %#v, want zero config while loader is deferred", got)
	}
	afterBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read sentinel config: %v", err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("restat sentinel config: %v", err)
	}
	if !reflect.DeepEqual(afterBytes, want) {
		t.Fatalf("existing file bytes changed: got %q, want %q", afterBytes, want)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("existing file modification time changed: before %v, after %v", before.ModTime(), after.ModTime())
	}
}

func TestDefaultsIfMissingRejectsEmptyPath(t *testing.T) {
	if _, _, err := DefaultsIfMissing(""); err == nil || !strings.Contains(err.Error(), "path is empty") {
		t.Fatalf("DefaultsIfMissing(empty) error = %v, want contextual empty-path error", err)
	}
}
