package persistence

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"pasteslot/internal/config"
)

var saveLocks sync.Map // map[string]*sync.Mutex; config paths are few and stable.

// SaveConfig validates cfg and replaces path using a same-directory temporary
// file. Replacement is atomic where the operating system supports it. Concurrent
// saves to the same path are serialized within this process.
func SaveConfig(path string, cfg config.Config) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("save PasteSlot configuration: path is empty")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve PasteSlot configuration path: %w", err)
	}
	absPath = filepath.Clean(absPath)
	lockValue, _ := saveLocks.LoadOrStore(absPath, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	return saveConfig(absPath, cfg, osSaveOps{})
}

type saveFile interface {
	Name() string
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

type saveOps interface {
	MkdirAll(string, os.FileMode) error
	CreateTemp(string, string) (saveFile, error)
	Rename(string, string) error
	Remove(string) error
}

type osSaveOps struct{}

func (osSaveOps) MkdirAll(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) }
func (osSaveOps) CreateTemp(dir, pattern string) (saveFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (osSaveOps) Rename(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }
func (osSaveOps) Remove(path string) error             { return os.Remove(path) }

func saveConfig(path string, cfg config.Config, ops saveOps) (resultErr error) {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("save PasteSlot configuration: invalid config: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode PasteSlot configuration: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := ops.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create PasteSlot configuration directory %q: %w", dir, err)
	}
	temp, err := ops.CreateTemp(dir, ".pasteslot-config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary PasteSlot configuration in %q: %w", dir, err)
	}
	tempName := temp.Name()
	defer func() {
		if resultErr != nil {
			_ = ops.Remove(tempName)
		}
	}()

	if err := writeAll(temp, data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write temporary PasteSlot configuration: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("flush temporary PasteSlot configuration: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary PasteSlot configuration: %w", err)
	}
	if err := ops.Rename(tempName, path); err != nil {
		return fmt.Errorf("replace PasteSlot configuration %q: %w", path, err)
	}
	return nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}
