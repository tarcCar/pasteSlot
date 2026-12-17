//go:build linux

package linux

import (
	"context"
	"encoding/binary"
	"time"
	"unicode/utf8"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"pasteslot/internal/platform"
)

const maxSelectionBytes = 64 * 1024

type atoms struct {
	clipboard, targets, utf8, incr, property, atom xproto.Atom
	tray, trayOpcode, xembedInfo, active, pid      xproto.Atom
}

func intern(c *xgb.Conn, name string) (xproto.Atom, bool) {
	r, err := xproto.InternAtom(c, false, uint16(len(name)), name).Reply()
	if err != nil || r == nil || r.Atom == 0 {
		return 0, false
	}
	return r.Atom, true
}
func makeAtoms(c *xgb.Conn) (atoms, bool) {
	a := atoms{atom: xproto.AtomAtom}
	names := []struct {
		name string
		out  *xproto.Atom
	}{
		{"CLIPBOARD", &a.clipboard}, {"TARGETS", &a.targets}, {"UTF8_STRING", &a.utf8}, {"INCR", &a.incr},
		{"PASTESLOT_SELECTION", &a.property}, {"_NET_SYSTEM_TRAY_S" + itoa(c.DefaultScreen), &a.tray},
		{"_NET_SYSTEM_TRAY_OPCODE", &a.trayOpcode}, {"_XEMBED_INFO", &a.xembedInfo},
		{"_NET_ACTIVE_WINDOW", &a.active}, {"_NET_WM_PID", &a.pid},
	}
	for _, n := range names {
		v, ok := intern(c, n.name)
		if !ok {
			return atoms{}, false
		}
		*n.out = v
	}
	return a, true
}
func selectionOwner(c *xgb.Conn, a xproto.Atom) (xproto.Window, error) {
	r, err := xproto.GetSelectionOwner(c, a).Reply()
	if err != nil || r == nil {
		return 0, platform.ErrFailed
	}
	return r.Owner, nil
}
func safeTargets(data []byte, targets, utf xproto.Atom) bool {
	if len(data)%4 != 0 || len(data) == 0 {
		return false
	}
	seen := false
	for i := 0; i < len(data); i += 4 {
		switch xproto.Atom(binary.LittleEndian.Uint32(data[i:])) {
		case targets:
		case utf:
			seen = true
		default:
			return false
		}
	}
	return seen
}

type snapshot struct {
	owner xproto.Window
	stamp selectionStamp
	text  []byte
}
type property struct {
	kind   xproto.Atom
	format byte
	data   []byte
}

func readProperty(c *xgb.Conn, w xproto.Window, a xproto.Atom, remove bool) (property, bool) {
	r, err := xproto.GetProperty(c, remove, w, a, xproto.GetPropertyTypeAny, 0, maxSelectionBytes/4).Reply()
	if err != nil || r == nil || r.BytesAfter != 0 || len(r.Value) > maxSelectionBytes {
		return property{}, false
	}
	return property{r.Type, r.Format, r.Value}, true
}
func (p *Adapter) readSelection(ctx context.Context, selection, target xproto.Atom) (property, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return property{}, false
	}
	p.mu.Lock()
	if p.closed || p.dead {
		p.mu.Unlock()
		return property{}, false
	}
	owner, err := selectionOwner(p.c, selection)
	if err != nil || owner == 0 {
		p.mu.Unlock()
		return property{}, false
	}
	slot := p.acquireRequestLocked(selection, target)
	if slot == nil {
		p.mu.Unlock()
		return property{}, false
	}
	err = xproto.ConvertSelectionChecked(p.c, slot.window, selection, target, p.a.property, 0).Check()
	p.mu.Unlock()
	complete, incremental := err != nil, false
	defer func() { p.releaseRequest(slot, complete, incremental) }()
	if err != nil {
		return property{}, false
	}
	var result property
	for {
		select {
		case <-ctx.Done():
			return property{}, false
		case <-p.done:
			return property{}, false
		case ev := <-slot.events:
			switch e := ev.(type) {
			case xproto.SelectionNotifyEvent:
				if e.Selection != selection || e.Target != target || e.Requestor != slot.window || incremental {
					continue
				}
				if e.Property == 0 {
					complete = true
					return property{}, false
				}
				if e.Property != p.a.property {
					continue
				}
				kind, _, ok := p.propertySize(slot.window)
				if !ok || kind == 0 {
					return property{}, false
				}
				if kind == p.a.incr {
					incremental = true
					v, valid := readProperty(p.c, slot.window, p.a.property, false)
					if xproto.DeletePropertyChecked(p.c, slot.window, p.a.property).Check() != nil {
						return property{}, false
					}
					if !valid || v.format != 32 || len(v.data) != 4 || binary.LittleEndian.Uint32(v.data) > maxSelectionBytes {
						return property{}, false
					}
					continue
				}
				complete = true
				v, ok := readProperty(p.c, slot.window, p.a.property, false)
				if !ok {
					return property{}, false
				}
				current, err := selectionOwner(p.c, selection)
				return v, err == nil && current == owner
			case xproto.PropertyNotifyEvent:
				if !incremental || e.Window != slot.window || e.Atom != p.a.property || e.State != xproto.PropertyNewValue {
					continue
				}
				v, ok := readProperty(p.c, slot.window, p.a.property, true)
				if !ok {
					// A too-large chunk still needs an acknowledgement so the
					// quarantined transfer can reach its terminal chunk.
					_ = xproto.DeletePropertyChecked(p.c, slot.window, p.a.property).Check()
					return property{}, false
				}
				if v.kind == 0 {
					continue
				}
				if len(v.data) == 0 {
					complete = true
				}
				expected := target
				if target == p.a.targets {
					expected = p.a.atom
				}
				if v.kind != expected || (v.format != 8 && v.format != 32) || result.kind != 0 && (result.kind != v.kind || result.format != v.format) {
					return property{}, false
				}
				result.kind, result.format = v.kind, v.format
				if len(v.data) == 0 {
					complete = true
					current, err := selectionOwner(p.c, selection)
					return result, err == nil && current == owner
				}
				if len(v.data) > maxSelectionBytes-len(result.data) {
					return property{}, false
				}
				result.data = append(result.data, v.data...)
			}
		}
	}
}
func (p *Adapter) snapshot(ctx context.Context) (snapshot, error) {
	fail := func() (snapshot, error) {
		if err := contextError(ctx, platform.CapabilityPaste, "snapshot"); err != nil {
			return snapshot{}, err
		}
		return snapshot{}, failure(platform.CapabilityPaste, "snapshot", platform.FailureClipboardNotPreservable)
	}
	stamp, ok := p.stamp(ctx)
	if !ok {
		return fail()
	}
	s := snapshot{owner: stamp.owner, stamp: stamp}
	if stamp.owner == 0 {
		return s, nil
	}
	p.mu.Lock()
	if stamp.owner == p.window && p.owns {
		s.text = append([]byte(nil), p.serving...)
		p.mu.Unlock()
		return s, nil
	}
	p.mu.Unlock()
	t, ok := p.readSelection(ctx, p.a.clipboard, p.a.targets)
	if !ok || t.kind != p.a.atom || t.format != 32 || !safeTargets(t.data, p.a.targets, p.a.utf8) {
		return fail()
	}
	v, ok := p.readSelection(ctx, p.a.clipboard, p.a.utf8)
	if !ok || v.kind != p.a.utf8 || v.format != 8 || !utf8.Valid(v.data) {
		return fail()
	}
	current, ok := p.stamp(ctx)
	if !ok || current != stamp {
		return fail()
	}
	s.text = v.data
	return s, nil
}

// claimSelection serializes the ownership check and change at the X server.
// No client round trips or waits occur while the server is grabbed other than
// the ownership requests themselves.
func claimSelection(c *xgb.Conn, w xproto.Window, a xproto.Atom, expected xproto.Window) bool {
	if xproto.GrabServerChecked(c).Check() != nil {
		return false
	}
	defer xproto.UngrabServer(c)
	owner, err := selectionOwner(c, a)
	if err != nil || owner != expected {
		return false
	}
	if xproto.SetSelectionOwnerChecked(c, w, a, 0).Check() != nil {
		return false
	}
	owner, err = selectionOwner(c, a)
	return err == nil && owner == w
}

// restoreSelection changes state only if the exact claim is still current.
func (p *Adapter) restoreSelection(s snapshot, claim selectionStamp) bool {
	if xproto.GrabServerChecked(p.c).Check() != nil {
		return false
	}
	defer func() { _ = xproto.UngrabServerChecked(p.c).Check() }()
	current, ok := p.stampGrabbed(context.Background())
	if !ok || current != claim || current.owner != p.window {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.restoreGrabbedLocked(s)
}

// The server must be grabbed and ownership verified by the caller.
func (p *Adapter) restoreGrabbedLocked(s snapshot) bool {
	if s.owner == 0 {
		if xproto.SetSelectionOwnerChecked(p.c, 0, p.a.clipboard, 0).Check() != nil {
			return false
		}
		owner, err := selectionOwner(p.c, p.a.clipboard)
		if err != nil || owner != 0 {
			return false
		}
		p.owns = false
		p.serving = nil
		return true
	}
	p.serving = append([]byte(nil), s.text...)
	p.owns = true
	return s.owner == p.window
}
func (p *Adapter) serveLocked(e xproto.SelectionRequestEvent) {
	prop := e.Property
	if prop == 0 {
		prop = e.Target
	}
	var err error
	switch e.Target {
	case p.a.targets:
		data := make([]byte, 8)
		binary.LittleEndian.PutUint32(data, uint32(p.a.targets))
		binary.LittleEndian.PutUint32(data[4:], uint32(p.a.utf8))
		err = xproto.ChangePropertyChecked(p.c, xproto.PropModeReplace, e.Requestor, prop, p.a.atom, 32, 2, data).Check()
	case p.a.utf8:
		err = xproto.ChangePropertyChecked(p.c, xproto.PropModeReplace, e.Requestor, prop, p.a.utf8, 8, uint32(len(p.serving)), p.serving).Check()
	default:
		err = platform.ErrUnsupported
	}
	if err != nil {
		prop = 0
	}
	reply := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: prop}
	_ = xproto.SendEventChecked(p.c, false, e.Requestor, 0, string(reply.Bytes())).Check()
}
