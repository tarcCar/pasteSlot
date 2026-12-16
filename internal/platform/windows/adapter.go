//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	winapi "golang.org/x/sys/windows"
	"pasteslot/internal/platform"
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
	Action        Action
	Target        platform.TargetToken
	TargetFailure platform.FailureKind
}

func captureHotkeyTarget(action Action, capture func() (platform.TargetToken, error)) Event {
	token, err := capture()
	event := Event{Action: action, Target: token}
	var failure *platform.Failure
	if errors.As(err, &failure) {
		event.TargetFailure = failure.Kind
	}
	return event
}

// Adapter owns global hotkey registrations on a dedicated Windows message thread.
type Adapter struct {
	queue            messageQueue
	native           registrar
	requests         sync.Map
	nextReq          atomic.Uint64
	events           chan Event
	done             chan struct{}
	ready            chan error
	foreground       *ForegroundAdapter
	foregroundWindow func() uintptr

	closeMu  sync.Mutex
	closeErr error
}

type request struct {
	action  Action
	binding Binding
	remove  bool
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

// messageQueue isolates message delivery so the lifecycle can be tested without
// reserving operating-system shortcuts. The production queue remains thread-owned.
type messageQueue interface {
	prepare() error
	receive() (message, bool, error)
	post(message) error
}

// Start creates the native message queue that owns registrations. It does not
// poll: GetMessageW blocks until Windows delivers a hotkey or a posted command.
func Start() (*Adapter, error) {
	return startAdapter(&win32MessageQueue{}, win32Registrar{})
}

func startAdapter(queue messageQueue, native registrar) (*Adapter, error) {
	return startAdapterWithForeground(queue, native, NewForegroundAdapter(), func() uintptr {
		return uintptr(winapi.GetForegroundWindow())
	})
}

func startAdapterWithForeground(queue messageQueue, native registrar, foreground *ForegroundAdapter, foregroundWindow func() uintptr) (*Adapter, error) {
	a := &Adapter{
		queue:            queue,
		native:           native,
		events:           make(chan Event, 16),
		done:             make(chan struct{}),
		ready:            make(chan error, 1),
		foreground:       foreground,
		foregroundWindow: foregroundWindow,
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

// Remove unregisters the action's current shortcut on its owning message thread.
// Removing an action that has no active registration is safe and has no effect.
func (a *Adapter) Remove(action Action) error {
	return a.post(request{action: action, remove: true})
}

// Close unregisters active shortcuts on their owning Windows thread. Calls are
// safe to repeat; concurrent calls wait for the first close operation to finish.
func (a *Adapter) Close() error {
	// Serialize the entire close attempt so concurrent callers cannot enqueue
	// duplicate shutdown commands. A failed enqueue leaves the adapter running
	// and releases the mutex, allowing a later call to retry.
	a.closeMu.Lock()
	defer a.closeMu.Unlock()

	select {
	case <-a.done:
		return a.closeErr
	default:
	}

	result, err := a.enqueue(request{close: true})
	if err != nil {
		select {
		case <-a.done:
			return a.closeErr
		default:
			return err
		}
	}

	var closeErr error
	select {
	case closeErr = <-result:
	case <-a.done:
		select {
		case closeErr = <-result:
		default:
			closeErr = errors.New("shortcut adapter stopped before completing close")
		}
	}
	<-a.done
	a.closeErr = closeErr
	return closeErr
}

func (a *Adapter) post(command request) error {
	result, err := a.enqueue(command)
	if err != nil {
		return err
	}
	select {
	case err := <-result:
		return err
	case <-a.done:
		select {
		case err := <-result:
			return err
		default:
		}
		return errors.New("Windows shortcut adapter stopped before completing the command")
	}
}

func (a *Adapter) enqueue(command request) (<-chan error, error) {
	select {
	case <-a.done:
		return nil, errors.New("Windows shortcut adapter has stopped")
	default:
	}
	id := a.nextReq.Add(1)
	command.result = make(chan error, 1)
	a.requests.Store(id, command)
	if err := a.queue.post(message{message: wmApp, wParam: uintptr(id)}); err != nil {
		a.requests.Delete(id)
		return nil, fmt.Errorf("post shortcut adapter command: %w", err)
	}
	return command.result, nil
}

func (a *Adapter) messageThread() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer a.finish()

	if err := a.queue.prepare(); err != nil {
		a.ready <- fmt.Errorf("prepare Windows message queue: %w", err)
		return
	}
	a.ready <- nil

	registry := newRegistry(a.native)
	for {
		msg, received, err := a.queue.receive()
		if err != nil {
			a.failPending(fmt.Errorf("read Windows message queue: %w", err))
			return
		}
		if !received {
			return
		}
		switch msg.message {
		case wmHotkey:
			if action, ok := registry.actionForID(int(msg.wParam)); ok {
				hwnd := a.foregroundWindow()
				captureTarget := func() (platform.TargetToken, error) { return a.foreground.tokenFor(hwnd) }
				if action == Save {
					if binding, registered := registry.bindingForAction(Save); registered {
						captureTarget = func() (platform.TargetToken, error) { return a.foreground.saveTokenFor(hwnd, binding) }
					}
				}
				event := captureHotkeyTarget(action, captureTarget)
				select {
				case a.events <- event:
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

// Capture returns a process-local opaque token for the current foreground window.
func (a *Adapter) Capture(ctx context.Context) (platform.TargetToken, error) {
	return a.foreground.Capture(ctx)
}

// Restore focuses a previously captured target when Windows permits it.
func (a *Adapter) Restore(ctx context.Context, token platform.TargetToken) error {
	return a.foreground.Restore(ctx, token)
}

// PasteText pastes into a target token emitted by this adapter's event stream.
func (a *Adapter) PasteText(ctx context.Context, token platform.TargetToken, text string) (platform.PasteResult, error) {
	return a.foreground.PasteText(ctx, token, text)
}

// CaptureSelectedText explicitly requests one copy from a captured target.
func (a *Adapter) CaptureSelectedText(ctx context.Context, token platform.TargetToken, options platform.CaptureOptions) (platform.CaptureResult, error) {
	return a.foreground.CaptureSelectedText(ctx, token, options)
}

var _ platform.Foreground = (*Adapter)(nil)
var _ platform.TextPaster = (*Adapter)(nil)
var _ platform.TextCapture = (*Adapter)(nil)

func (a *Adapter) finish() {
	a.foreground.close()
	a.failPending(errors.New("Windows shortcut adapter stopped before completing the command"))
	for {
		select {
		case <-a.events:
			// Discard queued notifications when the adapter is stopping.
		default:
			close(a.events)
			close(a.done)
			return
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
	if command.remove {
		err = registry.remove(command.action)
	} else {
		err = registry.rebind(command.action, command.binding)
	}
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

type win32MessageQueue struct {
	threadID uint32
}

func (q *win32MessageQueue) prepare() error {
	q.threadID = winapi.GetCurrentThreadId()
	var msg message
	peekMessageProc.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
	return nil
}

func (*win32MessageQueue) receive() (message, bool, error) {
	var msg message
	result, _, callErr := getMessageProc.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
	signedResult := int32(uint32(result))
	if signedResult == -1 {
		if callErr == syscall.Errno(0) {
			callErr = winapi.GetLastError()
		}
		return message{}, false, callErr
	}
	if signedResult == 0 {
		return msg, false, nil
	}
	return msg, true, nil
}

func (q *win32MessageQueue) post(msg message) error {
	r, _, callErr := postThreadMessage.Call(uintptr(q.threadID), uintptr(msg.message), msg.wParam, msg.lParam)
	if r != 0 {
		return nil
	}
	if callErr != syscall.Errno(0) {
		return callErr
	}
	lastErr := winapi.GetLastError()
	if lastErr != syscall.Errno(0) {
		return lastErr
	}
	return errors.New("PostThreadMessageW failed")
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
		return fmt.Errorf("shortcut is already registered by another application: %w", ErrShortcutConflict)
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
