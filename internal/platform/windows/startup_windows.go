//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	winregistry "golang.org/x/sys/windows/registry"

	contract "pasteslot/internal/platform"
)

const (
	startupRegistryPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupValueName    = "PasteSlot"
	maxStartupCommand   = 260
)

var (
	ErrStartupCommandTooLong = errors.New("windows: startup command exceeds the Run-key limit")
	ErrStartupRollback       = errors.New("windows: startup registration could not be restored")
)

type startupRegistry interface {
	read() (string, bool, error)
	write(string) error
	remove() error
}

type startupExecutable func() (string, error)

// StartupManager owns PasteSlot's current-user Run value. Its injected
// operations keep tests isolated from the host registry.
type StartupManager struct {
	registry   startupRegistry
	executable startupExecutable
}

// NewStartupManager creates the Windows per-user startup adapter.
func NewStartupManager() *StartupManager {
	return newStartupManager(windowsStartupRegistry{}, currentExecutablePath)
}

func newStartupManager(reg startupRegistry, executable startupExecutable) *StartupManager {
	return &StartupManager{registry: reg, executable: executable}
}

// State reads the registry and reports enabled only when the Run value targets
// this exact executable. A value for another path is reported as registered but
// mismatched so the UI can explain and offer explicit repair or removal.
func (m *StartupManager) State(ctx context.Context) (contract.StartupState, error) {
	if err := ctx.Err(); err != nil {
		return contract.StartupState{}, err
	}
	if m == nil || m.registry == nil || m.executable == nil {
		return contract.StartupState{}, errors.New("windows: startup manager is unavailable")
	}
	registeredCommand, registered, err := m.registry.read()
	if err != nil {
		return contract.StartupState{}, fmt.Errorf("read Windows startup registration: %w", err)
	}
	if !registered {
		return contract.StartupState{}, nil
	}
	command, err := m.command()
	if errors.Is(err, ErrStartupCommandTooLong) {
		// The existing entry cannot target this executable because the current
		// path cannot fit in a Run value. Keep it removable instead of hiding
		// the known registered state behind an unknown result.
		return contract.StartupState{Registered: true}, nil
	}
	if err != nil {
		return contract.StartupState{}, err
	}
	return contract.StartupState{
		Enabled:    registered && strings.EqualFold(registeredCommand, command),
		Registered: registered,
	}, nil
}

// SetEnabled changes PasteSlot's per-user Run value and verifies the result.
// The returned transition can restore the exact old command if a later config
// write fails. An explicit enable replaces a stale PasteSlot command; a read
// alone never changes it.
func (m *StartupManager) SetEnabled(ctx context.Context, enabled bool) (contract.StartupChange, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m == nil || m.registry == nil || m.executable == nil {
		return nil, errors.New("windows: startup manager is unavailable")
	}
	command := ""
	var err error
	if enabled {
		command, err = m.command()
		if err != nil {
			return nil, err
		}
	}
	previousCommand, previousRegistered, err := m.registry.read()
	if err != nil {
		return nil, fmt.Errorf("read Windows startup registration: %w", err)
	}
	previousEnabled := false
	if previousRegistered {
		previousExecutableCommand := command
		if !enabled {
			previousExecutableCommand, _ = m.command()
		}
		previousEnabled = previousExecutableCommand != "" && strings.EqualFold(previousCommand, previousExecutableCommand)
	}
	previous := contract.StartupState{
		Enabled:    previousEnabled,
		Registered: previousRegistered,
	}
	if enabled && previous.Enabled || !enabled && !previous.Registered {
		return &startupTransition{manager: m, previousCommand: previousCommand, previousRegistered: previousRegistered, currentCommand: previousCommand, currentRegistered: previousRegistered, previous: previous, current: previous}, nil
	}

	if enabled {
		err = m.registry.write(command)
	} else {
		err = m.registry.remove()
	}
	if err != nil {
		cause := errors.Join(contract.ErrStartupFailed, fmt.Errorf("change Windows startup registration: %w", err))
		if rollbackErr := m.recoverMutationError(previousCommand, previousRegistered, command, enabled); rollbackErr != nil {
			cause = errors.Join(cause, fmt.Errorf("%w: %v", ErrStartupRollback, rollbackErr))
		}
		return nil, cause
	}

	currentCommand, currentRegistered, readErr := m.registry.read()
	current := contract.StartupState{
		Enabled:    currentRegistered && command != "" && strings.EqualFold(currentCommand, command),
		Registered: currentRegistered,
	}
	verified := readErr == nil && ((enabled && current.Enabled) || (!enabled && !current.Registered))
	if !verified {
		cause := errors.Join(contract.ErrStartupFailed, readErr)
		if readErr == nil {
			cause = errors.Join(cause, errors.New("Windows startup registration did not match the requested state"))
			rollbackErr := m.restoreIfCurrentMatches(previousCommand, previousRegistered, currentCommand, currentRegistered, command, enabled)
			if rollbackErr != nil {
				cause = errors.Join(cause, fmt.Errorf("%w: %v", ErrStartupRollback, rollbackErr))
			}
		} else {
			cause = errors.Join(cause, ErrStartupRollback)
		}
		return nil, cause
	}

	return &startupTransition{
		manager:            m,
		previousCommand:    previousCommand,
		previousRegistered: previousRegistered,
		currentCommand:     currentCommand,
		currentRegistered:  currentRegistered,
		previous:           previous,
		current:            current,
		changed:            true,
	}, nil
}

func (m *StartupManager) recoverMutationError(previousCommand string, previousRegistered bool, requestedCommand string, requestedEnabled bool) error {
	currentCommand, currentRegistered, err := m.registry.read()
	if err != nil {
		return err
	}
	if sameStartupValue(currentCommand, currentRegistered, previousCommand, previousRegistered) {
		return nil
	}
	expectedCommand, expectedRegistered := requestedCommand, requestedEnabled
	if !expectedRegistered {
		expectedCommand = ""
	}
	if !sameStartupValue(currentCommand, currentRegistered, expectedCommand, expectedRegistered) {
		return errors.New("startup registration changed before recovery")
	}
	return m.restoreIfCurrentMatches(previousCommand, previousRegistered, currentCommand, currentRegistered, requestedCommand, requestedEnabled)
}

func (m *StartupManager) command() (string, error) {
	path, err := m.executable()
	if err != nil {
		return "", fmt.Errorf("resolve PasteSlot executable for startup: %w", err)
	}
	return startupCommand(path)
}

func startupCommand(path string) (string, error) {
	if strings.TrimSpace(path) == "" || strings.ContainsRune(path, '\x00') || strings.ContainsRune(path, '"') {
		return "", errors.New("windows: executable path cannot be used for startup")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve absolute executable path: %w", err)
	}
	command := `"` + filepath.Clean(abs) + `"`
	if len(utf16.Encode([]rune(command))) > maxStartupCommand {
		return "", ErrStartupCommandTooLong
	}
	return command, nil
}

type startupTransition struct {
	manager            *StartupManager
	previousCommand    string
	previousRegistered bool
	currentCommand     string
	currentRegistered  bool
	previous           contract.StartupState
	current            contract.StartupState
	changed            bool
}

func (c *startupTransition) State() contract.StartupState {
	if c == nil {
		return contract.StartupState{}
	}
	return c.current
}

func (c *startupTransition) Rollback(ctx context.Context) error {
	if c == nil || !c.changed {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.manager == nil || c.manager.registry == nil {
		return ErrStartupRollback
	}
	currentCommand, currentRegistered, err := c.manager.registry.read()
	if err != nil {
		return errors.Join(ErrStartupRollback, fmt.Errorf("read current startup registration: %w", err))
	}
	if !sameStartupValue(currentCommand, currentRegistered, c.currentCommand, c.currentRegistered) {
		return errors.Join(ErrStartupRollback, errors.New("startup registration changed after the update"))
	}
	if c.previousRegistered {
		err = c.manager.registry.write(c.previousCommand)
	} else {
		err = c.manager.registry.remove()
	}
	if err != nil {
		return errors.Join(ErrStartupRollback, fmt.Errorf("restore previous startup registration: %w", err))
	}
	verifiedCommand, verifiedRegistered, err := c.manager.registry.read()
	if err != nil {
		return errors.Join(ErrStartupRollback, fmt.Errorf("verify restored startup registration: %w", err))
	}
	if !sameStartupValue(verifiedCommand, verifiedRegistered, c.previousCommand, c.previousRegistered) {
		return errors.Join(ErrStartupRollback, errors.New("restored startup registration did not match its prior value"))
	}
	return nil
}

func sameStartupValue(command string, registered bool, want string, wantRegistered bool) bool {
	return registered == wantRegistered && (!registered || command == want)
}

func (m *StartupManager) restoreIfCurrentMatches(previousCommand string, previousRegistered bool, currentCommand string, currentRegistered bool, requestedCommand string, requestedEnabled bool) error {
	// Do not overwrite a value changed concurrently by Windows or another
	// process. Restore only the exact value this operation attempted to install.
	expectedCommand, expectedRegistered := requestedCommand, requestedEnabled
	if !expectedRegistered {
		expectedCommand = ""
	}
	if !sameStartupValue(currentCommand, currentRegistered, expectedCommand, expectedRegistered) {
		return errors.New("startup registration changed before rollback")
	}
	if previousRegistered {
		return m.registry.write(previousCommand)
	}
	return m.registry.remove()
}

type windowsStartupRegistry struct{}

func (windowsStartupRegistry) read() (string, bool, error) {
	key, err := winregistry.OpenKey(winregistry.CURRENT_USER, startupRegistryPath, winregistry.QUERY_VALUE)
	if errors.Is(err, winregistry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	value, _, readErr := key.GetStringValue(startupValueName)
	closeErr := key.Close()
	if errors.Is(readErr, winregistry.ErrNotExist) {
		return "", false, closeErr
	}
	if readErr != nil {
		return "", false, errors.Join(readErr, closeErr)
	}
	if closeErr != nil {
		return "", false, closeErr
	}
	return value, true, nil
}

func (windowsStartupRegistry) write(command string) error {
	key, _, err := winregistry.CreateKey(winregistry.CURRENT_USER, startupRegistryPath, winregistry.SET_VALUE)
	if err != nil {
		return err
	}
	writeErr := key.SetStringValue(startupValueName, command)
	return errors.Join(writeErr, key.Close())
}

func (windowsStartupRegistry) remove() error {
	key, err := winregistry.OpenKey(winregistry.CURRENT_USER, startupRegistryPath, winregistry.SET_VALUE)
	if errors.Is(err, winregistry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	removeErr := key.DeleteValue(startupValueName)
	if errors.Is(removeErr, winregistry.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(removeErr, key.Close())
}

func currentExecutablePath() (string, error) {
	return os.Executable()
}
