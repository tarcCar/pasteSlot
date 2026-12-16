//go:build windows

package windows

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"syscall"
	"unsafe"

	winapi "golang.org/x/sys/windows"
	"pasteslot/internal/platform"
)

const maxRememberedTargets = 256

type targetRegistry struct {
	mu         sync.RWMutex
	targets    map[platform.TargetToken]targetRecord
	order      []platform.TargetToken
	identify   func(uintptr, bool) (targetIdentity, platform.FailureKind)
	removeMark func(uintptr, uintptr)
	closed     bool
}

type targetIdentity struct {
	threadID  uint32
	processID uint32
	instance  uintptr
}

type targetRecord struct {
	hwnd     uintptr
	identity targetIdentity
}

func newTargetRegistry(identify func(uintptr, bool) (targetIdentity, platform.FailureKind), removeMark func(uintptr, uintptr)) *targetRegistry {
	return &targetRegistry{targets: make(map[platform.TargetToken]targetRecord), identify: identify, removeMark: removeMark}
}

func (r *targetRegistry) add(hwnd uintptr) (platform.TargetToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "", platformFailure(platform.CapabilityForeground, "capture", platform.FailureStale)
	}
	identity, failure := r.identity(hwnd, true)
	if failure != "" {
		return "", platformFailure(platform.CapabilityForeground, "capture", failure)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		if !r.hasWindowLocked(hwnd, identity.instance) {
			r.removeWindowMarker(hwnd, identity.instance)
		}
		return "", platformFailure(platform.CapabilityForeground, "capture", platform.FailureFailed)
	}
	token := platform.TargetToken(hex.EncodeToString(nonce[:]))
	r.targets[token] = targetRecord{hwnd: hwnd, identity: identity}
	r.order = append(r.order, token)
	if len(r.order) > maxRememberedTargets {
		evictedToken := r.order[0]
		evicted := r.targets[evictedToken]
		delete(r.targets, evictedToken)
		r.order = r.order[1:]
		if !r.hasWindowLocked(evicted.hwnd, evicted.identity.instance) {
			r.removeWindowMarker(evicted.hwnd, evicted.identity.instance)
		}
	}
	return token, nil
}

func (r *targetRegistry) identity(hwnd uintptr, installMarker bool) (targetIdentity, platform.FailureKind) {
	if r == nil || hwnd == 0 || r.identify == nil {
		return targetIdentity{}, platform.FailureStale
	}
	return r.identify(hwnd, installMarker)
}

func (r *targetRegistry) resolve(token platform.TargetToken) (uintptr, error) {
	if r == nil || token == "" {
		return 0, platformFailure(platform.CapabilityForeground, "resolve", platform.FailureStale)
	}
	r.mu.RLock()
	if r.closed {
		r.mu.RUnlock()
		return 0, platformFailure(platform.CapabilityForeground, "resolve", platform.FailureStale)
	}
	record, ok := r.targets[token]
	r.mu.RUnlock()
	if !ok {
		return 0, platformFailure(platform.CapabilityForeground, "resolve", platform.FailureStale)
	}
	identity, failure := r.identity(record.hwnd, false)
	if failure != "" || identity != record.identity {
		return 0, platformFailure(platform.CapabilityForeground, "resolve", platform.FailureStale)
	}
	return record.hwnd, nil
}

func (r *targetRegistry) hasWindowLocked(hwnd, instance uintptr) bool {
	for _, record := range r.targets {
		if record.hwnd == hwnd && record.identity.instance == instance {
			return true
		}
	}
	return false
}

func (r *targetRegistry) removeWindowMarker(hwnd, instance uintptr) {
	if r.removeMark != nil && hwnd != 0 && instance != 0 {
		r.removeMark(hwnd, instance)
	}
}

func (r *targetRegistry) close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	windows := make(map[uintptr]map[uintptr]struct{})
	for _, record := range r.targets {
		if windows[record.hwnd] == nil {
			windows[record.hwnd] = make(map[uintptr]struct{})
		}
		windows[record.hwnd][record.identity.instance] = struct{}{}
	}
	clear(r.targets)
	r.order = nil
	r.mu.Unlock()
	for hwnd, instances := range windows {
		for instance := range instances {
			r.removeWindowMarker(hwnd, instance)
		}
	}
}

type foregroundOps interface {
	current() uintptr
	identify(uintptr, bool) (targetIdentity, platform.FailureKind)
	removeInstanceMarker(uintptr, uintptr)
	focus(uintptr) error
}

type nativeForegroundOps struct{ paste nativePasteOps }

const targetInstanceProperty = "PasteSlot.TargetInstance.4c83bb7f-82b3-42c2-9f04-2cfe8bd1fbb6"

var (
	getForegroundWindowProc = user32.NewProc("GetForegroundWindow")
	isWindowProc            = user32.NewProc("IsWindow")
	getWindowThreadProcID   = user32.NewProc("GetWindowThreadProcessId")
	getPropTargetProc       = user32.NewProc("GetPropW")
	setPropTargetProc       = user32.NewProc("SetPropW")
	removePropTargetProc    = user32.NewProc("RemovePropW")
	targetInstanceName, _   = winapi.UTF16PtrFromString(targetInstanceProperty)
)

func (nativeForegroundOps) current() uintptr {
	hwnd, _, _ := getForegroundWindowProc.Call()
	return hwnd
}

func (nativeForegroundOps) identify(hwnd uintptr, installMarker bool) (targetIdentity, platform.FailureKind) {
	if hwnd == 0 {
		return targetIdentity{}, platform.FailureStale
	}
	valid, _, _ := isWindowProc.Call(hwnd)
	if valid == 0 {
		return targetIdentity{}, platform.FailureStale
	}
	var processID uint32
	threadID, _, _ := getWindowThreadProcID.Call(hwnd, uintptr(unsafe.Pointer(&processID)))
	if threadID == 0 || processID == 0 {
		return targetIdentity{}, platform.FailureStale
	}
	instance, _, _ := getPropTargetProc.Call(hwnd, uintptr(unsafe.Pointer(targetInstanceName)))
	if instance == 0 && installMarker {
		var nonce [8]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return targetIdentity{}, platform.FailureFailed
		}
		instance = uintptr(nonce[0]) | uintptr(nonce[1])<<8 | uintptr(nonce[2])<<16 | uintptr(nonce[3])<<24
		if unsafe.Sizeof(uintptr(0)) == 8 {
			instance |= uintptr(nonce[4])<<32 | uintptr(nonce[5])<<40 | uintptr(nonce[6])<<48 | uintptr(nonce[7])<<56
		}
		if instance == 0 {
			instance = 1
		}
		set, _, callErr := setPropTargetProc.Call(hwnd, uintptr(unsafe.Pointer(targetInstanceName)), instance)
		if set == 0 {
			if callErr == syscall.Errno(0) {
				callErr = winapi.GetLastError()
			}
			if errors.Is(callErr, winapi.ERROR_ACCESS_DENIED) {
				return targetIdentity{}, platform.FailurePermissionDenied
			}
			return targetIdentity{}, platform.FailureFailed
		}
	}
	if instance == 0 {
		return targetIdentity{}, platform.FailureStale
	}
	return targetIdentity{threadID: uint32(threadID), processID: processID, instance: instance}, ""
}

func (nativeForegroundOps) removeInstanceMarker(hwnd, instance uintptr) {
	current, _, _ := getPropTargetProc.Call(hwnd, uintptr(unsafe.Pointer(targetInstanceName)))
	if current == instance {
		removePropTargetProc.Call(hwnd, uintptr(unsafe.Pointer(targetInstanceName)))
	}
}

func (o nativeForegroundOps) focus(hwnd uintptr) error { return o.paste.focus(hwnd) }

// ForegroundAdapter owns opaque target tokens and maps them to native handles.
// The target map is process-local and intentionally does not encode HWNDs.
type ForegroundAdapter struct {
	registry     *targetRegistry
	ops          foregroundOps
	paste        pasteOps
	bindingMu    sync.Mutex
	saveBindings map[platform.TargetToken]Binding
	bindingOrder []platform.TargetToken
}

func NewForegroundAdapter() *ForegroundAdapter {
	ops := nativeForegroundOps{}
	return newForegroundAdapter(ops)
}

func newForegroundAdapter(ops foregroundOps) *ForegroundAdapter {
	return newForegroundAdapterWithOps(ops, nativePasteOps{})
}

func newForegroundAdapterWithOps(ops foregroundOps, paste pasteOps) *ForegroundAdapter {
	return &ForegroundAdapter{
		registry:     newTargetRegistry(ops.identify, ops.removeInstanceMarker),
		ops:          ops,
		paste:        paste,
		saveBindings: make(map[platform.TargetToken]Binding),
	}
}

func (f *ForegroundAdapter) Capture(ctx context.Context) (platform.TargetToken, error) {
	if err := contextFailure(ctx, platform.CapabilityForeground, "capture"); err != nil {
		return "", err
	}
	token, err := f.registry.add(f.ops.current())
	if err != nil {
		return "", err
	}
	return token, nil
}

func (f *ForegroundAdapter) Restore(ctx context.Context, token platform.TargetToken) error {
	if err := contextFailure(ctx, platform.CapabilityForeground, "restore"); err != nil {
		return err
	}
	hwnd, err := f.registry.resolve(token)
	if err != nil {
		return err
	}
	if err := contextFailure(ctx, platform.CapabilityForeground, "restore"); err != nil {
		return err
	}
	if err := f.ops.focus(hwnd); err != nil {
		return platformFailure(platform.CapabilityForeground, "restore", platform.FailureFailed)
	}
	return nil
}

func (f *ForegroundAdapter) tokenFor(hwnd uintptr) (platform.TargetToken, error) {
	return f.registry.add(hwnd)
}

func (f *ForegroundAdapter) saveTokenFor(hwnd uintptr, binding Binding) (platform.TargetToken, error) {
	token, err := f.registry.add(hwnd)
	if err != nil {
		return "", err
	}
	f.bindingMu.Lock()
	f.saveBindings[token] = binding
	f.bindingOrder = append(f.bindingOrder, token)
	if len(f.bindingOrder) > maxRememberedTargets {
		oldest := f.bindingOrder[0]
		f.bindingOrder = f.bindingOrder[1:]
		delete(f.saveBindings, oldest)
	}
	f.bindingMu.Unlock()
	return token, nil
}

func (f *ForegroundAdapter) takeSaveBinding(token platform.TargetToken) (Binding, bool) {
	f.bindingMu.Lock()
	defer f.bindingMu.Unlock()
	binding, ok := f.saveBindings[token]
	delete(f.saveBindings, token)
	return binding, ok
}

func (f *ForegroundAdapter) lookupSaveBinding(token platform.TargetToken) (Binding, bool) {
	f.bindingMu.Lock()
	defer f.bindingMu.Unlock()
	binding, ok := f.saveBindings[token]
	return binding, ok
}

func (f *ForegroundAdapter) close() {
	f.registry.close()
	f.bindingMu.Lock()
	f.saveBindings = make(map[platform.TargetToken]Binding)
	f.bindingOrder = nil
	f.bindingMu.Unlock()
}

func contextFailure(ctx context.Context, capability platform.Capability, operation string) error {
	if ctx == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return platformFailure(capability, operation, platform.FailureCancelled)
	}
	return nil
}

func platformFailure(capability platform.Capability, operation string, kind platform.FailureKind) error {
	return &platform.Failure{Capability: capability, Operation: operation, Kind: kind}
}

var _ platform.Foreground = (*ForegroundAdapter)(nil)
