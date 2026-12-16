// Package darwin provides macOS native capabilities. Native operations require
// an active AppKit main event loop and a Darwin build with cgo enabled.
package darwin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"pasteslot/internal/config"
	"pasteslot/internal/platform"
)

type process struct {
	pid    int32
	launch float64
}
type snapshot struct {
	text    string
	present bool
	count   int64
}
type backend interface {
	register(id, key, modifiers uint32) error
	unregister(id uint32) error
	startTray(mask uint32) error
	stopTray() error
	permissions(request bool) Permissions
	front() (process, bool)
	activate(process) bool
	readBoard() (snapshot, error)
	writeBoard(expected int64, text string, present bool) (int64, error)
	pasteKey() (uint16, bool)
	postPaste(process, int64, uint16) bool
	close()
}

// Permissions reports independent macOS trust and input-posting states.
// False means access was not granted, including when the OS cannot distinguish
// an initial request from a denial.
type Permissions struct{ AccessibilityTrusted, InputPostingAllowed bool }

// Adapter owns native resources. Close it after its hotkeys and tray have
// stopped, while the AppKit event loop is still running.
type Adapter struct {
	ops                                        backend
	opMu                                       sync.Mutex
	closed, hotClosed, trayClosed, trayStarted bool
	bindings                                   map[platform.HotkeyAction]chord
	eventMu                                    sync.Mutex
	hotEvents                                  chan platform.HotkeyEvent
	hotEventsClosed                            bool
	trayEvents                                 chan platform.TrayEvent
	targetMu                                   sync.Mutex
	targets                                    map[platform.TargetToken]process
	order                                      []platform.TargetToken
}

// New constructs an adapter. Builds without Darwin cgo return an adapter whose
// native operations report unsupported.
func New() *Adapter {
	a := &Adapter{bindings: make(map[platform.HotkeyAction]chord), hotEvents: make(chan platform.HotkeyEvent, 16), targets: make(map[platform.TargetToken]process)}
	a.ops = newBackend(a)
	return a
}

// Hotkeys and Tray return independently closable capability handles.
func (a *Adapter) Hotkeys() platform.Hotkeys { return hotkeys{a} }
func (a *Adapter) Tray() platform.Tray       { return tray{a} }

type hotkeys struct{ a *Adapter }
type tray struct{ a *Adapter }

func failure(c platform.Capability, op string, kind platform.FailureKind) error {
	return &platform.Failure{Capability: c, Operation: op, Kind: kind}
}
func cancelled(ctx context.Context, c platform.Capability, op string) error {
	if ctx != nil && ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return failure(c, op, platform.FailureTimeout)
		}
		return failure(c, op, platform.FailureCancelled)
	}
	return nil
}
func (a *Adapter) available(c platform.Capability, op string) error {
	if a.closed || a.ops == nil {
		return failure(c, op, platform.FailureUnsupported)
	}
	return nil
}

type chord struct{ key, modifiers uint32 }

// pasteKeyForLayout accepts only a unique Command-V translation. A missing
// or ambiguous mapping must never turn into a different application command.
func pasteKeyForLayout(characters [128]uint16) (uint16, bool) {
	var key uint16
	found := false
	for code, character := range characters {
		if character != 'v' && character != 'V' {
			continue
		}
		if found {
			return 0, false
		}
		key, found = uint16(code), true
	}
	return key, found
}

// Carbon virtual key codes describe physical ANSI positions, not characters
// produced by every keyboard layout.
var ansiKeys = map[string]uint32{
	"A": 0, "S": 1, "D": 2, "F": 3, "H": 4, "G": 5, "Z": 6, "X": 7, "C": 8, "V": 9, "B": 11,
	"Q": 12, "W": 13, "E": 14, "R": 15, "Y": 16, "T": 17, "1": 18, "2": 19, "3": 20, "4": 21,
	"6": 22, "5": 23, "9": 25, "7": 26, "8": 28, "0": 29, "O": 31, "U": 32, "I": 34,
	"P": 35, "L": 37, "J": 38, "K": 40, "N": 45, "M": 46,
	"SPACE": 49, "TAB": 48, "ENTER": 36, "RETURN": 36, "ESC": 53, "ESCAPE": 53,
	"BACKSPACE": 51, "DELETE": 117, "DEL": 117, "HOME": 115, "END": 119,
	"PAGEUP": 116, "PAGEDOWN": 121, "LEFT": 123, "RIGHT": 124, "DOWN": 125, "UP": 126,
	"F1": 122, "F2": 120, "F3": 99, "F4": 118, "F5": 96, "F6": 97,
	"F7": 98, "F8": 100, "F9": 101, "F10": 109, "F11": 103, "F12": 111,
	"F13": 105, "F14": 107, "F15": 113, "F16": 106, "F17": 64,
	"F18": 79, "F19": 80, "F20": 90,
}

func mapChord(s config.Shortcut) (chord, bool) {
	key, ok := ansiKeys[strings.ToUpper(s.Key)]
	if !ok || len(s.Modifiers) == 0 {
		return chord{}, false
	}
	var mods uint32
	for _, m := range s.Modifiers {
		var bit uint32
		switch m {
		case config.ModifierControl:
			bit = 1 << 12
		case config.ModifierAlt:
			bit = 1 << 11
		case config.ModifierShift:
			bit = 1 << 9
		case config.ModifierMeta:
			bit = 1 << 8
		default:
			return chord{}, false
		}
		if mods&bit != 0 {
			return chord{}, false
		}
		mods |= bit
	}
	return chord{key, mods}, true
}
func actionID(action platform.HotkeyAction) uint32 {
	switch action {
	case platform.HotkeyPaste:
		return 1
	case platform.HotkeySave:
		return 2
	}
	return 0
}
func (h hotkeys) Register(ctx context.Context, binding platform.ShortcutBinding) error {
	a := h.a
	if err := cancelled(ctx, platform.CapabilityHotkeys, "register"); err != nil {
		return err
	}
	id := actionID(binding.Action)
	c, ok := mapChord(binding.Shortcut)
	if id == 0 || !ok {
		return failure(platform.CapabilityHotkeys, "register", platform.FailureUnsupported)
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if err := cancelled(ctx, platform.CapabilityHotkeys, "register"); err != nil {
		return err
	}
	if err := a.available(platform.CapabilityHotkeys, "register"); err != nil {
		return err
	}
	if a.hotClosed {
		return failure(platform.CapabilityHotkeys, "register", platform.FailureUnsupported)
	}
	for action, existing := range a.bindings {
		if existing == c {
			if action == binding.Action {
				return nil
			}
			return failure(platform.CapabilityHotkeys, "register", platform.FailureConflict)
		}
	}
	if err := a.ops.register(id, c.key, c.modifiers); err != nil {
		return err
	}
	a.bindings[binding.Action] = c
	return nil
}
func (h hotkeys) Events() <-chan platform.HotkeyEvent { return h.a.hotEvents }
func (h hotkeys) Close() error {
	a := h.a
	a.opMu.Lock()
	defer a.opMu.Unlock()
	return a.closeHotkeys()
}
func (a *Adapter) closeHotkeys() error {
	if a.hotClosed {
		return nil
	}
	a.hotClosed = true
	var err error
	if a.ops != nil {
		for action := range a.bindings {
			err = errors.Join(err, a.ops.unregister(actionID(action)))
		}
	}
	clear(a.bindings)
	a.eventMu.Lock()
	a.hotEventsClosed = true
	close(a.hotEvents)
	a.eventMu.Unlock()
	return err
}
func trayMask(actions []platform.TrayAction) (uint32, bool) {
	var mask uint32
	for _, action := range actions {
		var bit uint32
		switch action {
		case platform.TrayOpenSettings:
			bit = 1
		case platform.TrayOpenPaste:
			bit = 2
		case platform.TrayOpenSave:
			bit = 4
		case platform.TrayQuit:
			bit = 8
		default:
			return 0, false
		}
		if mask&bit != 0 {
			return 0, false
		}
		mask |= bit
	}
	return mask, mask != 0
}
func (t tray) Start(ctx context.Context, actions []platform.TrayAction) (<-chan platform.TrayEvent, error) {
	a := t.a
	if err := cancelled(ctx, platform.CapabilityTray, "start"); err != nil {
		return nil, err
	}
	mask, ok := trayMask(actions)
	if !ok {
		return nil, failure(platform.CapabilityTray, "start", platform.FailureUnsupported)
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if err := cancelled(ctx, platform.CapabilityTray, "start"); err != nil {
		return nil, err
	}
	if err := a.available(platform.CapabilityTray, "start"); err != nil {
		return nil, err
	}
	if a.trayClosed || a.trayStarted {
		return nil, failure(platform.CapabilityTray, "start", platform.FailureConflict)
	}
	ch := make(chan platform.TrayEvent, 16)
	a.eventMu.Lock()
	a.trayEvents = ch
	a.eventMu.Unlock()
	if err := a.ops.startTray(mask); err != nil {
		a.eventMu.Lock()
		a.trayEvents = nil
		close(ch)
		a.eventMu.Unlock()
		return nil, err
	}
	a.trayStarted = true
	return ch, nil
}
func (t tray) Close() error {
	a := t.a
	a.opMu.Lock()
	defer a.opMu.Unlock()
	return a.closeTray()
}
func (a *Adapter) closeTray() error {
	if a.trayClosed {
		return nil
	}
	a.trayClosed = true
	var err error
	if a.ops != nil && a.trayStarted {
		err = a.ops.stopTray()
	}
	a.eventMu.Lock()
	if a.trayEvents != nil {
		close(a.trayEvents)
		a.trayEvents = nil
	}
	a.eventMu.Unlock()
	return err
}
func (a *Adapter) Close() error {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if a.closed {
		return nil
	}
	err := errors.Join(a.closeHotkeys(), a.closeTray())
	if a.ops != nil {
		a.ops.close()
	}
	a.closed = true
	a.targetMu.Lock()
	clear(a.targets)
	a.order = nil
	a.targetMu.Unlock()
	return err
}
func (a *Adapter) PermissionState(ctx context.Context) (Permissions, error) {
	return a.permission(ctx, false)
}

// RequestPermissions may display OS permission prompts. Call only after an
// explicit user action. The returned state is a fresh observation.
func (a *Adapter) RequestPermissions(ctx context.Context) (Permissions, error) {
	return a.permission(ctx, true)
}
func (a *Adapter) permission(ctx context.Context, request bool) (Permissions, error) {
	if err := cancelled(ctx, platform.CapabilityPaste, "permissions"); err != nil {
		return Permissions{}, err
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if err := cancelled(ctx, platform.CapabilityPaste, "permissions"); err != nil {
		return Permissions{}, err
	}
	if err := a.available(platform.CapabilityPaste, "permissions"); err != nil {
		return Permissions{}, err
	}
	return a.ops.permissions(request), nil
}
func (a *Adapter) remember(p process) platform.TargetToken {
	if p.pid <= 0 || p.launch <= 0 {
		return ""
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	token := platform.TargetToken(hex.EncodeToString(raw[:]))
	a.targetMu.Lock()
	defer a.targetMu.Unlock()
	if len(a.order) >= 64 {
		delete(a.targets, a.order[0])
		a.order = a.order[1:]
	}
	a.targets[token] = p
	a.order = append(a.order, token)
	return token
}
func (a *Adapter) resolve(token platform.TargetToken) (process, bool) {
	a.targetMu.Lock()
	defer a.targetMu.Unlock()
	p, ok := a.targets[token]
	return p, ok
}

// Native callbacks only use eventMu and targetMu, never opMu. The native
// backend may synchronously dispatch to the main thread while opMu is held.
func (a *Adapter) hotEvent(id uint32, p process) {
	action := platform.HotkeyAction("")
	if id == 1 {
		action = platform.HotkeyPaste
	} else if id == 2 {
		action = platform.HotkeySave
	} else {
		return
	}
	token := a.remember(p)
	if token == "" {
		return
	}
	a.eventMu.Lock()
	defer a.eventMu.Unlock()
	if a.hotEventsClosed {
		return
	}
	select {
	case a.hotEvents <- platform.HotkeyEvent{Action: action, Target: token}:
	default:
	}
}
func (a *Adapter) trayEvent(id uint32) {
	var action platform.TrayAction
	switch id {
	case 1:
		action = platform.TrayOpenSettings
	case 2:
		action = platform.TrayOpenPaste
	case 4:
		action = platform.TrayOpenSave
	case 8:
		action = platform.TrayQuit
	default:
		return
	}
	a.eventMu.Lock()
	defer a.eventMu.Unlock()
	if a.trayEvents != nil {
		select {
		case a.trayEvents <- platform.TrayEvent{Action: action}:
		default:
		}
	}
}
func (a *Adapter) Capture(ctx context.Context) (platform.TargetToken, error) {
	if err := cancelled(ctx, platform.CapabilityForeground, "capture"); err != nil {
		return "", err
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if err := cancelled(ctx, platform.CapabilityForeground, "capture"); err != nil {
		return "", err
	}
	if err := a.available(platform.CapabilityForeground, "capture"); err != nil {
		return "", err
	}
	p, ok := a.ops.front()
	if !ok {
		return "", failure(platform.CapabilityForeground, "capture", platform.FailureStale)
	}
	token := a.remember(p)
	if token == "" {
		return "", failure(platform.CapabilityForeground, "capture", platform.FailureFailed)
	}
	return token, nil
}
func (a *Adapter) Restore(ctx context.Context, token platform.TargetToken) error {
	if err := cancelled(ctx, platform.CapabilityForeground, "restore"); err != nil {
		return err
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if err := cancelled(ctx, platform.CapabilityForeground, "restore"); err != nil {
		return err
	}
	if err := a.available(platform.CapabilityForeground, "restore"); err != nil {
		return err
	}
	p, ok := a.resolve(token)
	if !ok {
		return failure(platform.CapabilityForeground, "restore", platform.FailureStale)
	}
	if !a.ops.activate(p) {
		return failure(platform.CapabilityForeground, "restore", platform.FailureFailed)
	}
	front, focused := a.ops.front()
	if !focused || front != p {
		if err := waitForActivation(ctx); err != nil {
			return cancelled(ctx, platform.CapabilityForeground, "restore")
		}
		front, focused = a.ops.front()
	}
	if !focused || front != p {
		return failure(platform.CapabilityForeground, "restore", platform.FailureStale)
	}
	return nil
}

// macOS pasteboard change counts do not identify the writer. Even with
// replacement consent, no copy is injected until provenance can be verified.
func (a *Adapter) CaptureSelectedText(ctx context.Context, _ platform.TargetToken, _ platform.CaptureOptions) (platform.CaptureResult, error) {
	if err := cancelled(ctx, platform.CapabilityCapture, "capture"); err != nil {
		return platform.CaptureResult{}, err
	}
	return platform.CaptureResult{}, failure(platform.CapabilityCapture, "capture", platform.FailureUnsupported)
}
func (a *Adapter) PasteText(ctx context.Context, token platform.TargetToken, text string) (platform.PasteResult, error) {
	var result platform.PasteResult
	if err := cancelled(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	if text == "" {
		return result, failure(platform.CapabilityPaste, "paste", platform.FailureFailed)
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if err := cancelled(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	if err := a.available(platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	p, ok := a.resolve(token)
	if !ok {
		return result, failure(platform.CapabilityPaste, "paste", platform.FailureStale)
	}
	if !a.ops.permissions(false).InputPostingAllowed {
		return result, failure(platform.CapabilityPaste, "paste", platform.FailurePermissionRequired)
	}
	key, ok := a.ops.pasteKey()
	if !ok {
		return result, failure(platform.CapabilityPaste, "keyboard_layout", platform.FailureUnsupported)
	}
	snap, err := a.ops.readBoard()
	if err != nil {
		return result, failure(platform.CapabilityPaste, "snapshot", platform.FailureClipboardNotPreservable)
	}
	if !a.ops.activate(p) {
		return result, failure(platform.CapabilityPaste, "focus", platform.FailureFailed)
	}
	// Activation is a request. Allow one bounded turn for AppKit to activate
	// the application, then verify before touching the pasteboard.
	front, focused := a.ops.front()
	if !focused || front != p {
		if err := waitForActivation(ctx); err != nil {
			return result, err
		}
		front, focused = a.ops.front()
	}
	if !focused || front != p {
		return result, failure(platform.CapabilityPaste, "focus", platform.FailureStale)
	}
	if err := cancelled(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	count, err := a.ops.writeBoard(snap.count, text, true)
	restore := func() error {
		if count < 0 {
			return failure(platform.CapabilityPaste, "restore", platform.FailureFailed)
		}
		_, restoreErr := a.ops.writeBoard(count, snap.text, snap.present)
		result.ClipboardRestored = restoreErr == nil
		if restoreErr != nil {
			return failure(platform.CapabilityPaste, "restore", platform.FailureFailed)
		}
		return nil
	}
	if err != nil {
		if count >= 0 {
			restoreErr := restore()
			return result, errors.Join(failure(platform.CapabilityPaste, "write", platform.FailureFailed), restoreErr)
		}
		kind := platform.FailureFailed
		if errors.Is(err, platform.ErrStale) {
			kind = platform.FailureStale
		}
		return result, failure(platform.CapabilityPaste, "write", kind)
	}
	if err := cancelled(ctx, platform.CapabilityPaste, "paste"); err != nil {
		restoreErr := restore()
		return result, errors.Join(err, restoreErr)
	}
	front, ok = a.ops.front()
	if !ok || front != p || !a.ops.permissions(false).InputPostingAllowed {
		restoreErr := restore()
		return result, errors.Join(failure(platform.CapabilityPaste, "focus", platform.FailureStale), restoreErr)
	}
	if !a.ops.postPaste(p, count, key) {
		restoreErr := restore()
		return result, errors.Join(failure(platform.CapabilityPaste, "input", platform.FailureFailed), restoreErr)
	}
	result.TextDeliveryAmbiguous = true
	// A posted event does not prove the target has read the pasteboard.
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	if ctx == nil {
		ctx = context.Background()
	}
	// Once posted, cancellation cannot retract the input. Keep the temporary
	// text available for the same bounded period even if the caller cancels.
	<-timer.C
	err = cancelled(ctx, platform.CapabilityPaste, "paste")
	restoreErr := restore()
	return result, errors.Join(err, restoreErr)
}

func waitForActivation(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return cancelled(ctx, platform.CapabilityPaste, "focus")
	case <-timer.C:
		return nil
	}
}

var _ platform.Foreground = (*Adapter)(nil)
var _ platform.TextCapture = (*Adapter)(nil)
var _ platform.TextPaster = (*Adapter)(nil)
var _ platform.Hotkeys = hotkeys{}
var _ platform.Tray = tray{}
