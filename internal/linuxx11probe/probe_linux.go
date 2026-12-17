//go:build linux

package linuxx11probe

import (
	"context"
	"encoding/binary"
	"errors"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// Options configures an explicitly isolated experiment. Report receives fixed,
// content-free messages. AllowTextSnapshot is intended for synthetic fixtures.
type Options struct {
	Display           string
	AllowTextSnapshot bool
	Report            func(string)
}

type operation struct {
	key                                 byte
	target                              xproto.Window
	phase                               string
	timer                               *time.Timer
	snapshot                            []byte
	hadSnapshot, ownsClipboard, grabbed bool
}

type probe struct {
	ctx          context.Context
	c            *xgb.Conn
	a            atoms
	root, window xproto.Window
	keyboard     keyboard
	opts         Options
	op           *operation
	serving      []byte
	owns         bool
	fixes        bool
	tray         tray
}

func (p *probe) report(message string) {
	if p.opts.Report != nil {
		p.opts.Report(message)
	}
}

func (p *probe) stopOperation() {
	op := p.op
	if op == nil {
		return
	}
	if op.timer != nil {
		op.timer.Stop()
	}
	if op.grabbed {
		_ = xproto.UngrabKeyboardChecked(p.c, 0).Check()
	}
	if op.ownsClipboard {
		owner, err := selectionOwner(p.c, p.a.clipboard)
		if err == nil && owner == p.window {
			if op.hadSnapshot {
				p.serving = op.snapshot
				p.owns = true
				p.report("Clipboard text reoffered while probe runs; original owner cannot be restored")
			} else {
				if xproto.SetSelectionOwnerChecked(p.c, 0, p.a.clipboard, 0).Check() == nil {
					p.owns = false
					p.serving = nil
					p.report("Clipboard released after paste")
				}
			}
		} else {
			p.owns = false
			p.serving = nil
			p.report("Clipboard ownership changed or could not be checked; restoration skipped")
		}
	}
	op.snapshot = nil
	p.op = nil
}

func (p *probe) activate(key byte) {
	if p.op != nil {
		return
	}
	target, err := focused(p.c)
	if err != nil {
		p.report("No usable focus target")
		return
	}
	reply, err := xproto.GrabKeyboard(p.c, false, p.root, 0, xproto.GrabModeAsync, xproto.GrabModeAsync).Reply()
	if err != nil || reply == nil || reply.Status != xproto.GrabStatusSuccess {
		p.report("Keyboard grab unavailable")
		return
	}
	p.op = &operation{key: key, target: target, phase: "release", grabbed: true}
	p.op.timer = time.NewTimer(3 * time.Second)
	if released(p.c, p.keyboard) {
		p.afterRelease()
	}
}

func (p *probe) afterRelease() {
	op := p.op
	if op == nil || op.phase != "release" {
		return
	}
	if xproto.UngrabKeyboardChecked(p.c, 0).Check() != nil {
		p.report("Keyboard release failed")
		p.stopOperation()
		return
	}
	op.grabbed = false
	if !restoreFocus(p.c, op.target, p.tray.menu, p.tray.icon) || !released(p.c, p.keyboard) {
		p.report("Focus or keyboard changed; input declined")
		p.stopOperation()
		return
	}
	owner, err := selectionOwner(p.c, p.a.clipboard)
	if err != nil {
		p.report("Clipboard owner query failed")
		p.stopOperation()
		return
	}
	if op.key == p.keyboard.copy {
		if !p.fixes || owner != 0 {
			if !p.fixes {
				p.report("Copy declined: selection notifications unavailable")
			} else {
				p.report("Copy declined: clipboard occupied")
			}
			p.stopOperation()
			return
		}
		op.phase = "copy"
		if !sendChord(p.c, p.keyboard, op.key) {
			p.report("Copy input failed; clipboard may have changed")
			p.stopOperation()
			return
		}
		p.resetTimer()
		p.report("Copy requested; waiting for a selection owner")
		return
	}
	if owner != 0 {
		if owner == p.window && p.owns {
			op.snapshot = append([]byte(nil), p.serving...)
			op.hadSnapshot = true
		} else {
			if !p.opts.AllowTextSnapshot {
				p.report("Occupied clipboard declined")
				p.stopOperation()
				return
			}
			ctx, cancel := context.WithTimeout(p.ctx, 2*time.Second)
			targets, err := readSelection(ctx, p.opts.Display, p.a.clipboard, p.a.targets)
			cancel()
			if err != nil || targets.kind != p.a.atom || targets.format != 32 || len(targets.data)%4 != 0 {
				p.report("Clipboard formats unavailable; paste declined")
				p.stopOperation()
				return
			}
			var list []uint32
			for i := 0; i < len(targets.data); i += 4 {
				list = append(list, binary.LittleEndian.Uint32(targets.data[i:]))
			}
			if !SafeTargets(list, uint32(p.a.targets), uint32(p.a.utf8)) {
				p.report("Unsupported clipboard formats; paste declined")
				p.stopOperation()
				return
			}
			ctx, cancel = context.WithTimeout(p.ctx, 2*time.Second)
			text, err := readSelection(ctx, p.opts.Display, p.a.clipboard, p.a.utf8)
			cancel()
			if err != nil || text.kind != p.a.utf8 || text.format != 8 {
				p.report("Clipboard text unavailable; paste declined")
				p.stopOperation()
				return
			}
			op.snapshot = text.data
			op.hadSnapshot = true
		}
	}
	current, err := selectionOwner(p.c, p.a.clipboard)
	if err != nil || current != owner || !restoreFocus(p.c, op.target, p.tray.menu, p.tray.icon) || !released(p.c, p.keyboard) {
		p.report("Target or clipboard changed; paste declined")
		p.stopOperation()
		return
	}
	if xproto.SetSelectionOwnerChecked(p.c, p.window, p.a.clipboard, 0).Check() != nil {
		p.report("Clipboard ownership failed")
		p.stopOperation()
		return
	}
	current, err = selectionOwner(p.c, p.a.clipboard)
	if err != nil || current != p.window {
		p.report("Clipboard ownership unconfirmed; paste declined")
		p.stopOperation()
		return
	}
	p.owns = true
	op.ownsClipboard = true
	p.serving = []byte("PasteSlot X11 probe")
	op.phase = "paste"
	if !restoreFocus(p.c, op.target, p.tray.menu, p.tray.icon) || !sendChord(p.c, p.keyboard, op.key) {
		p.report("Paste input failed")
		p.stopOperation()
		return
	}
	p.resetTimer()
	p.report("Synthetic paste submitted; delivery unconfirmed")
}

func (p *probe) resetTimer() {
	if p.op.timer != nil {
		p.op.timer.Stop()
	}
	p.op.timer = time.NewTimer(3 * time.Second)
}

func (p *probe) selectionChanged(e xfixes.SelectionNotifyEvent) {
	if e.Selection == p.a.tray {
		p.tray.hostChanged(p, e.Owner)
		return
	}
	if e.Selection != p.a.clipboard {
		return
	}
	if p.op == nil || p.op.phase != "copy" || e.Owner == 0 {
		return
	}
	owner, err := selectionOwner(p.c, p.a.clipboard)
	if err != nil || owner != e.Owner {
		return
	}
	ctx, cancel := context.WithTimeout(p.ctx, 2*time.Second)
	text, err := readSelection(ctx, p.opts.Display, p.a.clipboard, p.a.utf8)
	cancel()
	if err == nil && text.kind == p.a.utf8 && text.format == 8 {
		p.report("Fresh selection transfer observed; writer unverified, capture refused")
	} else {
		p.report("Copy transfer unavailable; capture refused")
	}
	p.report("Copy may have changed the clipboard")
	p.stopOperation()
}

// Run connects only to an authenticated, local Xvfb owned by the current user.
func Run(ctx context.Context, opts Options) error {
	if !IsolatedDisplay(opts.Display) {
		return errors.New("an explicit isolated local display is required")
	}
	c, err := connect(opts.Display)
	if err != nil {
		return errProtocol
	}
	defer c.Close()
	a, err := makeAtoms(c)
	if err != nil {
		return err
	}
	k, err := readKeyboard(c)
	if err != nil {
		return err
	}
	screen := xproto.Setup(c).DefaultScreen(c)
	p := &probe{ctx: ctx, c: c, a: a, root: screen.Root, keyboard: k, opts: opts}
	p.window, err = xproto.NewWindowId(c)
	if err != nil {
		return errProtocol
	}
	if xproto.CreateWindowChecked(c, 0, p.window, p.root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check() != nil {
		return errProtocol
	}
	defer xproto.DestroyWindow(c, p.window)
	defer func() {
		p.stopOperation()
		if p.owns {
			p.report("Reoffered clipboard text may be lost when probe exits")
		}
	}()
	defer p.tray.close(p)
	if xtest.Init(c) != nil {
		return errors.New("XTEST unavailable")
	}
	p.fixes = xfixes.Init(c) == nil
	if p.fixes {
		version, err := xfixes.QueryVersion(c, 2, 0).Reply()
		p.fixes = err == nil && version != nil && version.MajorVersion >= 1
	}
	if p.fixes {
		mask := uint32(xfixes.SelectionEventMaskSetSelectionOwner | xfixes.SelectionEventMaskSelectionWindowDestroy | xfixes.SelectionEventMaskSelectionClientClose)
		if xfixes.SelectSelectionInputChecked(c, p.window, a.clipboard, mask).Check() != nil {
			p.fixes = false
		}
		if p.fixes {
			_ = xfixes.SelectSelectionInputChecked(c, p.window, a.tray, mask).Check()
		}
	}
	variants := LockVariants(xproto.ModMaskControl|xproto.ModMaskShift, k.locks)
	for _, key := range []byte{k.paste, k.copy} {
		for _, mask := range variants {
			if xproto.GrabKeyChecked(c, false, p.root, mask, xproto.Keycode(key), xproto.GrabModeAsync, xproto.GrabModeAsync).Check() != nil {
				return errors.New("shortcut registration conflict")
			}
			defer xproto.UngrabKey(c, xproto.Keycode(key), p.root, mask)
		}
	}
	host, err := selectionOwner(c, a.tray)
	if err == nil && host != 0 {
		p.tray.dock(p, host, screen)
	} else {
		p.report("No X11 tray host")
	}
	p.report("Shortcuts registered")
	events := make(chan xgb.Event, 32)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(events)
		for {
			ev, e := c.WaitForEvent()
			if e != nil || ev == nil {
				return
			}
			select {
			case events <- ev:
			case <-done:
				return
			}
		}
	}()
	for {
		var timeout <-chan time.Time
		if p.op != nil && p.op.timer != nil {
			timeout = p.op.timer.C
		}
		select {
		case <-ctx.Done():
			return nil
		case <-timeout:
			p.report("Operation timed out; cleanup requested")
			p.stopOperation()
		case ev, ok := <-events:
			if !ok {
				return errProtocol
			}
			switch e := ev.(type) {
			case xproto.KeyPressEvent:
				if p.tray.key(p, e) {
					continue
				}
				if e.Event != p.root {
					continue
				}
				key := byte(e.Detail)
				if key == k.paste || key == k.copy {
					p.activate(key)
				}
			case xproto.KeyReleaseEvent:
				if p.op != nil && p.op.phase == "release" && released(c, k) {
					p.afterRelease()
				}
			case xproto.MappingNotifyEvent:
				if e.Request == xproto.MappingPointer {
					continue
				}
				updated, err := readKeyboard(c)
				if err != nil || !sameKeyboard(k, updated) {
					p.report("Keyboard mapping changed; stopping")
					return nil
				}
			case xproto.SelectionRequestEvent:
				if e.Selection == a.clipboard && e.Owner == p.window && p.owns {
					sendSelection(c, a, e, p.serving)
				}
			case xproto.SelectionClearEvent:
				if e.Selection == a.clipboard {
					p.owns = false
					p.serving = nil
					if p.op != nil && p.op.ownsClipboard {
						p.report("Clipboard ownership lost")
						p.stopOperation()
					}
				}
			case xfixes.SelectionNotifyEvent:
				if p.fixes {
					p.selectionChanged(e)
				}
			default:
				p.tray.event(p, ev)
				if p.tray.quit {
					return nil
				}
			}
		}
	}
}
