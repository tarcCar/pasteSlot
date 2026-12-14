//go:build windows

package windows

import (
	"errors"
	"fmt"
	"sync"

	winapi "golang.org/x/sys/windows"
)

const instanceMutexName = `Local\PasteSlot.SingleInstance.v1`

var ErrAlreadyRunning = errors.New("PasteSlot is already running")

// SingleInstance holds the named mutex handle for the lifetime of the process.
// Windows releases the handle automatically if the process exits unexpectedly.
type SingleInstance struct {
	mu     sync.Mutex
	handle winapi.Handle
	closed bool
}

// AcquireSingleInstance reserves the current Windows session's PasteSlot
// instance name. The returned handle must be closed during normal shutdown.
func AcquireSingleInstance() (*SingleInstance, error) {
	return acquireSingleInstance(instanceMutexName)
}

func acquireSingleInstance(mutexName string) (*SingleInstance, error) {
	name, err := winapi.UTF16PtrFromString(mutexName)
	if err != nil {
		return nil, fmt.Errorf("encode single-instance name: %w", err)
	}
	handle, err := winapi.CreateMutex(nil, false, name)
	if err != nil {
		if handle != 0 {
			_ = winapi.CloseHandle(handle)
		}
		if errors.Is(err, winapi.ERROR_ALREADY_EXISTS) {
			return nil, ErrAlreadyRunning
		}
		return nil, fmt.Errorf("create single-instance mutex: %w", err)
	}
	if handle == 0 {
		return nil, errors.New("create single-instance mutex returned an invalid handle")
	}
	return &SingleInstance{handle: handle}, nil
}

// Close releases the process ownership handle. Calls may be repeated safely.
func (i *SingleInstance) Close() error {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil
	}
	if err := winapi.CloseHandle(i.handle); err != nil {
		return fmt.Errorf("close single-instance mutex: %w", err)
	}
	i.closed = true
	i.handle = 0
	return nil
}
