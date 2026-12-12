package persistence

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"pasteslot/internal/config"
)

func TestSaveConfigRoundTripsAndReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	want := config.Defaults()
	want.Slots[0].Text = "first line\nsecond — café"
	if err := SaveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	got, firstRun, err := LoadConfig(path)
	if err != nil || firstRun || !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadConfig() = (config, %t, %v), want saved config", firstRun, err)
	}
	want.Slots[0].Name = "Updated"
	if err := SaveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	got, firstRun, err = LoadConfig(path)
	if err != nil || firstRun || !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadConfig() after replacement = (config, %t, %v), want updated config", firstRun, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("left temporary artifacts after save: %v", entries)
	}
}

func TestSaveConfigRejectsInvalidWithoutReplacingExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	original := []byte("existing valid bytes")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	invalid := config.Defaults()
	invalid.Version++
	err := SaveConfig(path, invalid)
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("SaveConfig() error = %v, want validation error", err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil || string(got) != string(original) {
		t.Fatalf("existing file changed after invalid save: %q, %v", got, readErr)
	}
}

func TestSaveConfigEmptyPath(t *testing.T) {
	if err := SaveConfig("  ", config.Defaults()); err == nil {
		t.Fatal("SaveConfig() with empty path succeeded")
	}
}

func TestSaveConfigFailurePreservesDestinationAndCleansTemporaryFile(t *testing.T) {
	for _, phase := range []string{"write", "sync", "close", "rename"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			original := []byte("keep existing config")
			if err := os.WriteFile(path, original, 0o600); err != nil {
				t.Fatal(err)
			}
			ops := &failingSaveOps{phase: phase}
			if err := saveConfig(path, config.Defaults(), ops); err == nil {
				t.Fatal("saveConfig() succeeded despite injected failure")
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != string(original) {
				t.Fatalf("destination changed: %q, %v", got, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "config.json" {
				t.Fatalf("temporary file not cleaned up: %v", entries)
			}
		})
	}
}

func TestSaveConfigConcurrentCallsProduceCompleteConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cfg := config.Defaults()
			cfg.Slots[0].Name = "writer " + string(rune('A'+i))
			if err := SaveConfig(path, cfg); err != nil {
				t.Errorf("SaveConfig() failed: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if _, _, err := LoadConfig(path); err != nil {
		t.Fatalf("concurrent saves left invalid configuration: %v", err)
	}
}

type failingSaveOps struct {
	phase string
	base  osSaveOps
}

func (ops *failingSaveOps) MkdirAll(path string, mode os.FileMode) error {
	return ops.base.MkdirAll(path, mode)
}
func (ops *failingSaveOps) CreateTemp(dir, pattern string) (saveFile, error) {
	file, err := ops.base.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return &failingSaveFile{saveFile: file, phase: ops.phase}, nil
}
func (ops *failingSaveOps) Rename(oldPath, newPath string) error {
	if ops.phase == "rename" {
		return errors.New("injected replacement failure")
	}
	return ops.base.Rename(oldPath, newPath)
}
func (ops *failingSaveOps) Remove(path string) error { return ops.base.Remove(path) }

type failingSaveFile struct {
	saveFile
	phase string
}

func (file *failingSaveFile) Write(data []byte) (int, error) {
	if file.phase == "write" {
		return 0, errors.New("injected write failure")
	}
	return file.saveFile.Write(data)
}
func (file *failingSaveFile) Sync() error {
	if file.phase == "sync" {
		return errors.New("injected flush failure")
	}
	return file.saveFile.Sync()
}
func (file *failingSaveFile) Close() error {
	err := file.saveFile.Close()
	if file.phase == "close" {
		return errors.New("injected close failure")
	}
	return err
}
