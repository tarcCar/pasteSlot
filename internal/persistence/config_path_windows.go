//go:build windows

// Package persistence contains platform-specific configuration file locations
// and persistence helpers.
package persistence

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pasteslot/internal/config"
)

const (
	configDirectoryName = "PasteSlot"
	configFileName      = "config.json"
)

// ConfigPath returns the user's PasteSlot configuration file path. It does not
// create the directory or file.
func ConfigPath() (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user configuration directory: %w", err)
	}
	path, err := configPathUnder(root)
	if err != nil {
		return "", err
	}
	return path, nil
}

func configPathUnder(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("resolve PasteSlot configuration path: user configuration directory is empty")
	}
	return filepath.Join(root, configDirectoryName, configFileName), nil
}

// DefaultsIfMissing reports whether a path is absent and returns fresh
// defaults in that case. Startup uses LoadConfig to parse existing files.
func DefaultsIfMissing(path string) (config.Config, bool, error) {
	if strings.TrimSpace(path) == "" {
		return config.Config{}, false, errors.New("check PasteSlot configuration: path is empty")
	}
	_, err := os.Stat(path)
	if err == nil {
		return config.Config{}, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return config.Config{}, false, fmt.Errorf("check PasteSlot configuration %q: %w", path, err)
	}
	return config.Defaults(), true, nil
}
