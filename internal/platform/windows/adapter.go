//go:build windows

package windows

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	winapi "golang.org/x/sys/windows"
)

const (
	wmHotkey = 0x0312
	wmApp    = 0x8000
	pmRemove = 0x0001
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	registerHotKeyProc   = user32.NewProc("RegisterHotKey")
	unregisterHotKeyProc = user32.NewProc("UnregisterHotKey")
	getMessageProc       = user32.NewProc("GetMessageW")
	peekMessageProc      = user32.NewProc("PeekMessageW")
	postThreadMessage    = user32.NewProc("PostThreadMessageW")
)

// Event is a message delivered by RegisterHotKey and the Windows message loop.
type Event struct {
	Action Action
}

// Adapter owns global hotkey registrations on a dedicated Windows message thread.
type Adapter struct {
	threadID uint32
	requests sync.Map
	nextReq  atomic.Uint64
	events   chan Event
	done     chan struct{}
	ready    chan error
}

type request struct {
	action  Action
	binding Binding
	close   bool
	result  chan error
}

type message struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pointX  int32
	pointY  int32
	private uint32
}

// Start creates the native message queue that owns registrations. It does not
// poll: GetMessageW blocks until Windows delivers a hotkey or a posted command.
func Start() (*Adapter, error) {
	a := &Adapter{
		events: make(chan Event, 16),
		done:   make(chan struct{}),
		ready:  make(chan error, 1),
	}
	go a.messageThread()
	if err := <-a.ready; err != nil {
		return nil, err
	}
	return a, nil
}

// Events returns native hotkey events. The channel closes when the adapter exits.
func (a *Adapter) Events() <-chan Event { return a.events }

// Rebind reserves a replacement before releasing the existing shortcut. If
// Windows reports a conflict, the previously active binding remains registered.
func (a *Adapter) Rebind(action Action, binding Binding) error {
	return a.post(request{action: action, binding: binding})
}

// Close unregisters active shortcuts on their owning Windows thread.
func (a *Adapter) Close() error {
	select {
	case <-a.done:
		return nil
	default:
	}
	return a.post(request{close: true})
}

func (a *Adapter) post(command request) error {
	select {
	case <-a.done:
		return errors.New("Windows shortcut adapter has stopped")
	default:
	}
	id := a.nextReq.Add(1)
	command.result = make(chan error, 1)
	a.requests.Store(id, command)
	r, _, callErr := postThreadMessage.Call(uintptr(a.threadID), wmApp, uintptr(id), 0)
	if r == 0 {
		a.requests.Delete(id)
		if callErr != syscall.Errno(0) {
			return fmt.Errorf("post shortcut adapter command: %w", callErr)
		}
		return errors.New("post shortcut adapter command failed")
	}
	select {
	case err := <-command.result:
		return err
	case <-a.done:
		select {
		case err := <-command.result:
			return err
		default:
		}
		return errors.New("Windows shortcut adapter stopped before completing the command")
	}
}

func (a *Adapter) messageThread() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(a.done)
	defer close(a.events)

	a.threadID = winapi.GetCurrentThreadId()
	var msg message
	peekMessageProc.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
	a.ready <- nil

	registry := newRegistry(win32Registrar{})
	for {
		result, _, callErr := getMessageProc.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		signedResult := int32(uint32(result))
		if signedResult == -1 {
			if callErr == syscall.Errno(0) {
				callErr = winapi.GetLastError()
			}
			a.failPending(fmt.Errorf("read Windows message queue: %w", callErr))
			return
		}
		if signedResult == 0 {
			return
		}
		switch msg.message {
		case wmHotkey:
			if action, ok := registry.actionForID(int(msg.wParam)); ok {
				select {
				case a.events <- Event{Action: action}:
				default:
					// Keep the native message loop responsive if the UI is shutting down.
				}
			}
		case wmApp:
			if a.handleRequest(registry, uint64(msg.wParam)) {
				return
			}
		}
	}
}

func (a *Adapter) handleRequest(registry *registry, id uint64) bool {
	value, ok := a.requests.LoadAndDelete(id)
	if !ok {
		return false
	}
	command := value.(request)
	var err error
	if command.close {
		err = registry.close()
		command.result <- err
		return true
	}
	err = registry.rebind(command.action, command.binding)
	command.result <- err
	return false
}

func (a *Adapter) failPending(err error) {
	a.requests.Range(func(key, value any) bool {
		if a.requests.CompareAndDelete(key, value) {
			value.(request).result <- err
		}
		return true
	})
}

type win32Registrar struct{}

func (win32Registrar) RegisterHotKey(id int, binding Binding) error {
	r, _, callErr := registerHotKeyProc.Call(0, uintptr(id), uintptr(binding.Modifiers), uintptr(binding.Key))
	if r != 0 {
		return nil
	}
	if callErr == syscall.Errno(0) {
		callErr = winapi.GetLastError()
	}
	if errors.Is(callErr, winapi.ERROR_HOTKEY_ALREADY_REGISTERED) {
		return fmt.Errorf("shortcut is already registered by another application: %w", callErr)
	}
	return fmt.Errorf("RegisterHotKey failed: %w", callErr)
}

func (win32Registrar) UnregisterHotKey(id int) error {
	r, _, callErr := unregisterHotKeyProc.Call(0, uintptr(id))
	if r != 0 {
		return nil
	}
	if callErr == syscall.Errno(0) {
		callErr = winapi.GetLastError()
	}
	return fmt.Errorf("UnregisterHotKey failed: %w", callErr)
}
