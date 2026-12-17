//go:build linux

package linux

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"pasteslot/internal/platform"
)

type target struct{ focus, client xproto.Window }
type binding struct {
	action platform.HotkeyAction
	chord  chord
}

// Adapter owns one X connection and its event loop. Close it after closing
// capability handles. XWayland and native Wayland are not supported.
type Adapter struct {
	c                                                                 *xgb.Conn
	root, window                                                      xproto.Window
	a                                                                 atoms
	keyboard                                                          keyboard
	opMu                                                              sync.Mutex
	mu                                                                sync.Mutex
	closed, hotClosed, hotStreamClosed, trayClosed, trayStarted, dead bool
	fixes, clipWatching, clipKnown, clipInvalid                       bool
	clip                                                              selectionStamp
	barrierMu                                                         sync.Mutex
	barrierWindow                                                     xproto.Window
	barrierReply                                                      chan struct{}
	barrierBroken                                                     bool
	allocateWindow                                                    func() (xproto.Window, bool)
	createPrivateWindow                                               func(xproto.Window) error
	pendingPrivateWindow                                              xproto.Window
	privateWindowRetired                                              bool
	grabbed                                                           bool
	grabGeneration                                                    uint64
	bindings                                                          map[platform.HotkeyAction]binding
	targets                                                           map[platform.TargetToken]target
	order                                                             []platform.TargetToken
	hotEvents                                                         chan platform.HotkeyEvent
	trayEvents                                                        chan platform.TrayEvent
	tray                                                              trayState
	trayCtl                                                           trayControl
	changed                                                           chan struct{}
	done                                                              chan struct{}
	requests                                                          map[xproto.Window]*requestSlot
	serving                                                           []byte
	owns, expectOwn                                                   bool
}

func failure(c platform.Capability, op string, kind platform.FailureKind) error {
	return &platform.Failure{Capability: c, Operation: op, Kind: kind}
}
func contextError(ctx context.Context, c platform.Capability, op string) error {
	if ctx == nil || ctx.Err() == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return failure(c, op, platform.FailureTimeout)
	}
	return failure(c, op, platform.FailureCancelled)
}

// localDisplay excludes TCP and forwarded displays. X11 operations stay local.
func localDisplay(display string) bool {
	if !strings.HasPrefix(display, ":") {
		return false
	}
	parts := strings.Split(display[1:], ".")
	if len(parts) < 1 || len(parts) > 2 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
		if _, err := strconv.ParseUint(part, 10, 16); err != nil {
			return false
		}
	}
	return true
}

// New connects to the X11 display selected by the user through DISPLAY and
// Xauthority. It refuses a Wayland session even if an XWayland display exists.
func New() (*Adapter, error) {
	if strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || os.Getenv("WAYLAND_DISPLAY") != "" || !localDisplay(os.Getenv("DISPLAY")) {
		return nil, failure(platform.CapabilityHotkeys, "connect", platform.FailureUnsupported)
	}
	c, ok := connectDisplay(os.Getenv("DISPLAY"))
	if !ok {
		return nil, failure(platform.CapabilityHotkeys, "connect", platform.FailureFailed)
	}
	a, err := newAdapter(c)
	if err != nil {
		c.Close()
		return nil, err
	}
	return a, nil
}

func newAdapter(c *xgb.Conn) (*Adapter, error) {
	setup := xproto.Setup(c)
	if c.DefaultScreen < 0 || c.DefaultScreen >= len(setup.Roots) {
		return nil, failure(platform.CapabilityHotkeys, "screen", platform.FailureUnsupported)
	}
	screen := setup.DefaultScreen(c)
	if screen == nil {
		return nil, failure(platform.CapabilityHotkeys, "connect", platform.FailureFailed)
	}
	at, ok := makeAtoms(c)
	if !ok {
		return nil, failure(platform.CapabilityHotkeys, "atoms", platform.FailureFailed)
	}
	k, ok := readKeyboard(c)
	if !ok {
		return nil, failure(platform.CapabilityHotkeys, "keyboard", platform.FailureUnsupported)
	}
	w, err := xproto.NewWindowId(c)
	if err != nil || xproto.CreateWindowChecked(c, 0, w, screen.Root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0, 0, nil).Check() != nil {
		return nil, failure(platform.CapabilityHotkeys, "window", platform.FailureFailed)
	}
	p := &Adapter{c: c, root: screen.Root, window: w, a: at, keyboard: k, fixes: initFixes(c), bindings: make(map[platform.HotkeyAction]binding),
		targets: make(map[platform.TargetToken]target), hotEvents: make(chan platform.HotkeyEvent, 16),
		changed: make(chan struct{}), done: make(chan struct{}), requests: make(map[xproto.Window]*requestSlot)}
	p.trayCtl = newTrayControl()
	go p.events()
	return p, nil
}

func (p *Adapter) signalLocked() { close(p.changed); p.changed = make(chan struct{}) }
func (p *Adapter) events() {
	defer close(p.done)
	for {
		ev, err := p.c.WaitForEvent()
		if err != nil || ev == nil {
			p.mu.Lock()
			p.dead = true
			p.signalLocked()
			p.closeStreamsLocked()
			p.mu.Unlock()
			return
		}
		p.mu.Lock()
		switch e := ev.(type) {
		case xproto.KeyPressEvent:
			if e.Event == p.root && !p.hotClosed && !p.grabbed {
				for _, b := range p.bindings {
					if e.Detail == xproto.Keycode(b.chord.key) && uint16(e.State)&255&^p.keyboard.locks == b.chord.mask {
						t, ok := p.captureLocked()
						if ok && p.startGrabLocked() {
							select {
							case p.hotEvents <- platform.HotkeyEvent{Action: b.action, Target: t}:
							default:
							}
						}
						break
					}
				}
			} else {
				p.trayKeyLocked(e)
			}
		case xproto.KeyReleaseEvent:
			p.finishGrabIfReleasedLocked()
			p.signalLocked()
		case xproto.FocusInEvent, xproto.FocusOutEvent:
			p.trayEventLocked(ev)
			p.signalLocked()
		case xproto.DestroyNotifyEvent:
			for token, t := range p.targets {
				if t.focus == e.Window || t.client == e.Window {
					p.forgetTargetLocked(token)
				}
			}
			p.trayDestroyLocked(e.Window)
			p.signalLocked()
		case xproto.MappingNotifyEvent:
			if e.Request != xproto.MappingPointer {
				if k, ok := readKeyboard(p.c); !ok || !p.keyboard.same(k) {
					// Existing grabs no longer reliably represent configured chords.
					for _, b := range p.bindings {
						p.ungrabLocked(b.chord)
					}
					clear(p.bindings)
					p.hotClosed = true
					p.endGrabLocked()
					if !p.hotStreamClosed {
						close(p.hotEvents)
						p.hotStreamClosed = true
					}
					p.signalLocked()
				}
			}
		case xproto.SelectionClearEvent:
			if e.Owner == p.window && e.Selection == p.a.clipboard {
				p.owns = false
				p.serving = nil
			}
		case xproto.SelectionRequestEvent:
			if e.Selection == p.a.clipboard && e.Owner == p.window && p.owns {
				p.serveLocked(e)
			}
		case xfixes.SelectionNotifyEvent:
			p.selectionEventLocked(e)
			p.trayEventLocked(ev)
		default:
			if e, ok := ev.(xproto.PropertyNotifyEvent); ok {
				p.barrierEventLocked(e)
			}
			p.routeRequestLocked(ev)
			p.trayEventLocked(ev)
		}
		p.mu.Unlock()
	}
}

func (p *Adapter) closeStreamsLocked() {
	if p.dead {
		p.cancelTrayRetryLocked()
		p.finishTrayStatusLocked(platform.TrayFailed, platform.FailureFailed)
	}
	if !p.hotStreamClosed {
		close(p.hotEvents)
		p.hotStreamClosed = true
	}
	if p.trayEvents != nil {
		close(p.trayEvents)
		p.trayEvents = nil
	}
}

// Hotkeys and Tray return independently closable capability handles.
func (p *Adapter) Hotkeys() platform.Hotkeys { return hotkeys{p} }
func (p *Adapter) Tray() platform.Tray       { return trayHandle{p} }

type hotkeys struct{ p *Adapter }
type trayHandle struct{ p *Adapter }

func (h hotkeys) Register(ctx context.Context, b platform.ShortcutBinding) error {
	p := h.p
	if err := contextError(ctx, platform.CapabilityHotkeys, "register"); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.dead || p.hotClosed {
		return failure(platform.CapabilityHotkeys, "register", platform.FailureUnsupported)
	}
	if b.Action != platform.HotkeyPaste && b.Action != platform.HotkeySave {
		return failure(platform.CapabilityHotkeys, "register", platform.FailureUnsupported)
	}
	ch, ok := p.keyboard.chord(b.Shortcut)
	if !ok {
		return failure(platform.CapabilityHotkeys, "register", platform.FailureUnsupported)
	}
	if old, ok := p.bindings[b.Action]; ok {
		if old.chord == ch {
			return nil
		}
		return failure(platform.CapabilityHotkeys, "register", platform.FailureConflict)
	}
	for _, old := range p.bindings {
		if old.chord == ch {
			return failure(platform.CapabilityHotkeys, "register", platform.FailureConflict)
		}
	}
	var grabbed []uint16
	for _, mask := range lockVariants(ch.mask, p.keyboard.locks) {
		if xproto.GrabKeyChecked(p.c, false, p.root, mask, xproto.Keycode(ch.key), xproto.GrabModeAsync, xproto.GrabModeAsync).Check() != nil {
			for _, m := range grabbed {
				_ = xproto.UngrabKeyChecked(p.c, xproto.Keycode(ch.key), p.root, m).Check()
			}
			return failure(platform.CapabilityHotkeys, "register", platform.FailureConflict)
		}
		grabbed = append(grabbed, mask)
	}
	p.bindings[b.Action] = binding{b.Action, ch}
	return nil
}
func (h hotkeys) Events() <-chan platform.HotkeyEvent { return h.p.hotEvents }
func (p *Adapter) ungrabLocked(ch chord) {
	for _, mask := range lockVariants(ch.mask, p.keyboard.locks) {
		_ = xproto.UngrabKeyChecked(p.c, xproto.Keycode(ch.key), p.root, mask).Check()
	}
}
func (h hotkeys) Close() error {
	p := h.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.hotClosed {
		p.endGrabLocked()
		p.hotClosed = true
		for _, b := range p.bindings {
			p.ungrabLocked(b.chord)
		}
		clear(p.bindings)
	}
	if !p.hotStreamClosed {
		close(p.hotEvents)
		p.hotStreamClosed = true
	}
	return nil
}
func (p *Adapter) captureLocked() (platform.TargetToken, bool) {
	r, err := xproto.GetInputFocus(p.c).Reply()
	if err != nil || r == nil || r.Focus <= 1 || r.Focus == p.root || r.Focus == p.window {
		return "", false
	}
	focus := r.Focus
	attr, err := xproto.GetWindowAttributes(p.c, focus).Reply()
	if err != nil || attr == nil || attr.MapState != xproto.MapStateViewable {
		return "", false
	}
	client := focus
	if active, ok := propertyWindow(p.c, p.root, p.a.active); ok && ancestor(p.c, focus, active) {
		client = active
	}
	// Destroy notifications invalidate tokens if an XID is reused.
	for _, w := range []xproto.Window{focus, client} {
		if xproto.ChangeWindowAttributesChecked(p.c, w, xproto.CwEventMask, []uint32{xproto.EventMaskStructureNotify | xproto.EventMaskFocusChange}).Check() != nil {
			return "", false
		}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", false
	}
	token := platform.TargetToken(hex.EncodeToString(raw[:]))
	p.targets[token] = target{focus, client}
	if len(p.order) >= 64 {
		p.forgetTargetLocked(p.order[0])
		p.order = p.order[1:]
	}
	p.order = append(p.order, token)
	return token, true
}

// Release event subscriptions when the last token for a window expires.
func (p *Adapter) forgetTargetLocked(token platform.TargetToken) {
	old, ok := p.targets[token]
	if !ok {
		return
	}
	delete(p.targets, token)
	for _, w := range []xproto.Window{old.focus, old.client} {
		used := false
		for _, t := range p.targets {
			if t.focus == w || t.client == w {
				used = true
				break
			}
		}
		if !used {
			_ = xproto.ChangeWindowAttributesChecked(p.c, w, xproto.CwEventMask, []uint32{0}).Check()
		}
	}
}

func (p *Adapter) Capture(ctx context.Context) (platform.TargetToken, error) {
	if err := contextError(ctx, platform.CapabilityForeground, "capture"); err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.dead {
		return "", failure(platform.CapabilityForeground, "capture", platform.FailureUnsupported)
	}
	t, ok := p.captureLocked()
	if !ok {
		return "", failure(platform.CapabilityForeground, "capture", platform.FailureStale)
	}
	return t, nil
}
func (p *Adapter) targetLocked(token platform.TargetToken) (target, bool) {
	t, ok := p.targets[token]
	if !ok || p.closed || p.dead {
		return target{}, false
	}
	attr, err := xproto.GetWindowAttributes(p.c, t.focus).Reply()
	return t, err == nil && attr != nil && attr.MapState == xproto.MapStateViewable
}
func (p *Adapter) focusTarget(ctx context.Context, token platform.TargetToken) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	requested := false
	for {
		if err := contextError(ctx, platform.CapabilityForeground, "restore"); err != nil {
			return err
		}
		p.mu.Lock()
		t, ok := p.targetLocked(token)
		if !ok {
			p.mu.Unlock()
			return failure(platform.CapabilityForeground, "restore", platform.FailureStale)
		}
		r, err := xproto.GetInputFocus(p.c).Reply()
		if err != nil || r == nil {
			p.mu.Unlock()
			return failure(platform.CapabilityForeground, "restore", platform.FailureFailed)
		}
		if r.Focus == t.focus || ancestor(p.c, r.Focus, t.focus) {
			p.mu.Unlock()
			return nil
		}
		// An unrelated external window must not be displaced. A PasteSlot
		// popup can be identified through its EWMH process property.
		if !ownedByProcess(p.c, r.Focus, p.a.pid, uint32(os.Getpid())) && !(p.tray.menu != 0 && r.Focus == p.tray.menu) && !(p.tray.icon != 0 && r.Focus == p.tray.icon) {
			p.mu.Unlock()
			return failure(platform.CapabilityForeground, "restore", platform.FailureStale)
		}
		if !requested {
			if !activate(p.c, p.root, t, p.a.active) {
				p.mu.Unlock()
				return failure(platform.CapabilityForeground, "restore", platform.FailureFailed)
			}
			requested = true
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return contextError(ctx, platform.CapabilityForeground, "restore")
		case <-timer.C:
			return failure(platform.CapabilityForeground, "restore", platform.FailureTimeout)
		}
	}
}
func (p *Adapter) Restore(ctx context.Context, token platform.TargetToken) error {
	return p.focusTarget(ctx, token)
}

// X11 selection owner IDs and client-supplied PIDs cannot authenticate a copy
// writer. Decline before injecting any input, including with replacement consent.
func (p *Adapter) CaptureSelectedText(ctx context.Context, _ platform.TargetToken, _ platform.CaptureOptions) (platform.CaptureResult, error) {
	if err := contextError(ctx, platform.CapabilityCapture, "capture"); err != nil {
		return platform.CaptureResult{}, err
	}
	return platform.CaptureResult{}, failure(platform.CapabilityCapture, "capture", platform.FailureUnsupported)
}

func (p *Adapter) waitReleased(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		p.mu.Lock()
		r, err := xproto.QueryKeymap(p.c).Reply()
		released := err == nil && r != nil && keysReleased(r.Keys, p.releaseCodesLocked())
		if released {
			p.endGrabLocked()
		}
		if !released && err == nil && !p.grabbed && !p.startGrabLocked() {
			p.mu.Unlock()
			return failure(platform.CapabilityPaste, "keyboard", platform.FailureConflict)
		}
		changed := p.changed
		dead := p.dead || p.closed
		p.mu.Unlock()
		if dead || err != nil {
			return failure(platform.CapabilityPaste, "keyboard", platform.FailureFailed)
		}
		if released {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			p.mu.Lock()
			p.endGrabLocked()
			p.mu.Unlock()
			return contextError(ctx, platform.CapabilityPaste, "keyboard")
		case <-timer.C:
			p.mu.Lock()
			p.endGrabLocked()
			p.mu.Unlock()
			return failure(platform.CapabilityPaste, "keyboard", platform.FailureTimeout)
		}
	}
}
func (p *Adapter) PasteText(ctx context.Context, token platform.TargetToken, text string) (result platform.PasteResult, err error) {
	if err := contextError(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	if text == "" || len(text) > maxSelectionBytes || !utf8.ValidString(text) {
		return result, failure(platform.CapabilityPaste, "text", platform.FailureUnsupported)
	}
	p.opMu.Lock()
	defer p.opMu.Unlock()
	p.mu.Lock()
	_, ok := p.targetLocked(token)
	available := false
	if ok {
		available = xtest.Init(p.c) == nil
	}
	p.mu.Unlock()
	if !ok {
		return result, failure(platform.CapabilityPaste, "target", platform.FailureStale)
	}
	if !available {
		return result, failure(platform.CapabilityPaste, "xtest", platform.FailureUnsupported)
	}
	if err := p.waitReleased(ctx); err != nil {
		return result, err
	}
	if err := p.focusTarget(ctx, token); err != nil {
		return result, err
	}
	if !p.beginClipboard() {
		return result, failure(platform.CapabilityPaste, "clipboard notifications", platform.FailureUnsupported)
	}
	defer func() {
		if !p.endClipboard() && err == nil {
			err = failure(platform.CapabilityPaste, "clipboard notifications", platform.FailureFailed)
		}
	}()
	snap, err := p.snapshot(ctx)
	if err != nil {
		return result, err
	}
	if err := contextError(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	claim, submitted, sent, commitErr := p.commitPaste(ctx, token, snap, text)
	result.TextDeliveryAmbiguous = submitted
	if claim == nil {
		return result, commitErr
	}
	// Once input is submitted, cancellation cannot retract it. Keep the
	// selection available for the same bounded read period.
	if submitted {
		<-time.After(300 * time.Millisecond)
	}
	result.ClipboardRestored = p.restoreSelection(snap, *claim)
	if commitErr != nil {
		return result, commitErr
	}
	if !sent {
		return result, failure(platform.CapabilityPaste, "input", platform.FailureFailed)
	}
	if err := contextError(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return result, err
	}
	if !result.ClipboardRestored {
		return result, failure(platform.CapabilityPaste, "restore", platform.FailureFailed)
	}
	return result, nil
}

// Close releases X resources and ends the event loop. Reoffered clipboard text
// is available only until this connection closes or another owner takes over.
func (p *Adapter) Close() error {
	p.opMu.Lock()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		p.opMu.Unlock()
		return nil
	}
	p.closed = true
	p.endGrabLocked()
	for _, b := range p.bindings {
		p.ungrabLocked(b.chord)
	}
	clear(p.bindings)
	p.closeTrayLocked()
	p.closeResourcesLocked()
	if p.owns {
		_ = claimSelection(p.c, 0, p.a.clipboard, p.window)
	}
	p.serving = nil
	p.owns = false
	p.closeStreamsLocked()
	p.signalLocked()
	_ = xproto.DestroyWindowChecked(p.c, p.window).Check()
	p.c.Close()
	p.mu.Unlock()
	p.opMu.Unlock()
	<-p.done
	return nil
}

var _ platform.Foreground = (*Adapter)(nil)
var _ platform.TextCapture = (*Adapter)(nil)
var _ platform.TextPaster = (*Adapter)(nil)
var _ platform.Hotkeys = hotkeys{}
var _ platform.Tray = trayHandle{}
