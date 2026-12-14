//go:build windows

package windows

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"unsafe"

	"pasteslot/internal/platform"
)

const maxRememberedTargets = 256

type targetRegistry struct {
	mu       sync.RWMutex
	targets  map[platform.TargetToken]targetRecord
	order    []platform.TargetToken
	identify func(uintptr) (targetIdentity, bool)
}

type targetIdentity struct {
	threadID  uint32
	processID uint32
}

type targetRecord struct {
	hwnd     uintptr
	identity targetIdentity
}

func newTargetRegistry(identify func(uintptr) (targetIdentity, bool)) *targetRegistry {
	return &targetRegistry{targets: make(map[platform.TargetToken]targetRecord), identify: identify}
}

func (r *targetRegistry) add(hwnd uintptr) (platform.TargetToken, error) {
	identity, ok := r.identity(hwnd)
	if !ok {
		return "", platformFailure(platform.CapabilityForeground, "capture", platform.FailureStale)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", platformFailure(platform.CapabilityForeground, "capture", platform.FailureFailed)
	}
	token := platform.TargetToken(hex.EncodeToString(nonce[:]))
	r.mu.Lock()
	r.targets[token] = targetRecord{hwnd: hwnd, identity: identity}
	r.order = append(r.order, token)
	if len(r.order) > maxRememberedTargets {
		delete(r.targets, r.order[0])
		r.order = r.order[1:]
	}
	r.mu.Unlock()
	return token, nil
}

func (r *targetRegistry) resolve(token platform.TargetToken) (uintptr, error) {
	if r == nil || token == "" {
		return 0, platformFailure(platform.CapabilityForeground, "resolve", platform.FailureStale)
	}
	r.mu.RLock()
	record, ok := r.targets[token]
	r.mu.RUnlock()
	identity, stillValid := r.identity(record.hwnd)
	if !ok || !stillValid || identity != record.identity {
		return 0, platformFailure(platform.CapabilityForeground, "resolve", platform.FailureStale)
	}
	return record.hwnd, nil
}

func (r *targetRegistry) identity(hwnd uintptr) (targetIdentity, bool) {
	if r == nil || hwnd == 0 || r.identify == nil {
		return targetIdentity{}, false
	}
	return r.identify(hwnd)
}

type foregroundOps interface {
	current() uintptr
	identify(uintptr) (targetIdentity, bool)
	focus(uintptr) error
}

type nativeForegroundOps struct{ paste nativePasteOps }

var (
	getForegroundWindowProc = user32.NewProc("GetForegroundWindow")
	isWindowProc            = user32.NewProc("IsWindow")
	getWindowThreadProcID   = user32.NewProc("GetWindowThreadProcessId")
)

func (nativeForegroundOps) current() uintptr {
	hwnd, _, _ := getForegroundWindowProc.Call()
	return hwnd
}

func (nativeForegroundOps) identify(hwnd uintptr) (targetIdentity, bool) {
	if hwnd == 0 {
		return targetIdentity{}, false
	}
	valid, _, _ := isWindowProc.Call(hwnd)
	if valid == 0 {
		return targetIdentity{}, false
	}
	var processID uint32
	threadID, _, _ := getWindowThreadProcID.Call(hwnd, uintptr(unsafe.Pointer(&processID)))
	if threadID == 0 || processID == 0 {
		return targetIdentity{}, false
	}
	return targetIdentity{threadID: uint32(threadID), processID: processID}, true
}

func (o nativeForegroundOps) focus(hwnd uintptr) error { return o.paste.focus(hwnd) }

// ForegroundAdapter owns opaque target tokens and maps them to native handles.
// The target map is process-local and intentionally does not encode HWNDs.
type ForegroundAdapter struct {
	registry *targetRegistry
	ops      foregroundOps
	paste    pasteOps
}

func NewForegroundAdapter() *ForegroundAdapter {
	ops := nativeForegroundOps{}
	return newForegroundAdapter(ops)
}

func newForegroundAdapter(ops foregroundOps) *ForegroundAdapter {
	return newForegroundAdapterWithOps(ops, nativePasteOps{})
}

func newForegroundAdapterWithOps(ops foregroundOps, paste pasteOps) *ForegroundAdapter {
	return &ForegroundAdapter{registry: newTargetRegistry(ops.identify), ops: ops, paste: paste}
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
