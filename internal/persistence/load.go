package persistence

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"pasteslot/internal/config"
)

// LoadConfig returns a validated configuration candidate. A missing file is
// first run; every other read or validation failure is returned without
// changing the file.
func LoadConfig(path string) (config.Config, bool, error) {
	if strings.TrimSpace(path) == "" {
		return config.Config{}, false, errors.New("load PasteSlot configuration: path is empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config.Defaults(), true, nil
		}
		return config.Config{}, false, fmt.Errorf("read PasteSlot configuration %q: %w", path, err)
	}
	loaded, err := config.DecodeJSON(data)
	if err != nil {
		return config.Config{}, false, fmt.Errorf("load PasteSlot configuration %q: %w", path, err)
	}
	return loaded, false, nil
}

// ReloadConfig replaces current only after a complete candidate was loaded
// and validated successfully. On any error, the active value is unchanged.
func ReloadConfig(path string, current *config.Config) (bool, error) {
	if current == nil {
		return false, errors.New("reload PasteSlot configuration: current config is nil")
	}
	candidate, firstRun, err := LoadConfig(path)
	if err != nil {
		return false, err
	}
	*current = candidate
	return firstRun, nil
}
