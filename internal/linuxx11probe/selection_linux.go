//go:build linux

package linuxx11probe

import (
	"context"
	"encoding/binary"
	"errors"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

var errProtocol = errors.New("X11 operation unavailable")

type atoms struct {
	clipboard, targets, utf8, incr, property, tray, trayOpcode, xembedInfo, atom xproto.Atom
}

func intern(c *xgb.Conn, name string) (xproto.Atom, error) {
	r, err := xproto.InternAtom(c, false, uint16(len(name)), name).Reply()
	if err != nil || r == nil || r.Atom == 0 {
		return 0, errProtocol
	}
	return r.Atom, nil
}

func makeAtoms(c *xgb.Conn) (atoms, error) {
	var a atoms
	names := []struct {
		name string
		dst  *xproto.Atom
	}{
		{"CLIPBOARD", &a.clipboard}, {"TARGETS", &a.targets}, {"UTF8_STRING", &a.utf8},
		{"INCR", &a.incr}, {"PASTESLOT_PROBE_SELECTION", &a.property},
		{"_NET_SYSTEM_TRAY_S" + itoa(c.DefaultScreen), &a.tray},
		{"_NET_SYSTEM_TRAY_OPCODE", &a.trayOpcode}, {"_XEMBED_INFO", &a.xembedInfo}, {"ATOM", &a.atom},
	}
	for _, n := range names {
		v, err := intern(c, n.name)
		if err != nil {
			return atoms{}, err
		}
		*n.dst = v
	}
	return a, nil
}

func selectionOwner(c *xgb.Conn, selection xproto.Atom) (xproto.Window, error) {
	r, err := xproto.GetSelectionOwner(c, selection).Reply()
	if err != nil || r == nil {
		return 0, errProtocol
	}
	return r.Owner, nil
}

type representation struct {
	data   []byte
	format byte
	kind   xproto.Atom
}

func readProperty(c *xgb.Conn, w xproto.Window, prop xproto.Atom, remove bool) (representation, error) {
	r, err := xproto.GetProperty(c, remove, w, prop, xproto.GetPropertyTypeAny, 0, maxSelectionBytes/4).Reply()
	if err != nil || r == nil || r.BytesAfter != 0 || len(r.Value) > maxSelectionBytes {
		return representation{}, errTransfer
	}
	return representation{data: r.Value, format: r.Format, kind: r.Type}, nil
}

// readSelection uses a separate requestor window and connection. Destroying the
// window on timeout also stops an unfinished INCR transfer.
func readSelection(ctx context.Context, display string, selection, target xproto.Atom) (representation, error) {
	if ctx.Err() != nil {
		return representation{}, errTransfer
	}
	c, err := connect(display)
	if err != nil {
		return representation{}, errProtocol
	}
	defer c.Close()
	a, err := makeAtoms(c)
	if err != nil {
		return representation{}, err
	}
	initial, err := selectionOwner(c, selection)
	if err != nil || initial == 0 {
		return representation{}, errTransfer
	}
	w, err := xproto.NewWindowId(c)
	if err != nil {
		return representation{}, errProtocol
	}
	root := xproto.Setup(c).DefaultScreen(c).Root
	err = xproto.CreateWindowChecked(c, 0, w, root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check()
	if err != nil {
		return representation{}, errProtocol
	}
	defer xproto.DestroyWindow(c, w)
	if xproto.ConvertSelectionChecked(c, w, selection, target, a.property, 0).Check() != nil {
		return representation{}, errTransfer
	}
	events := make(chan xgb.Event, 1)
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
	var incremental bool
	var result representation
	for {
		select {
		case <-ctx.Done():
			return representation{}, errTransfer
		case ev, ok := <-events:
			if !ok {
				return representation{}, errTransfer
			}
			switch e := ev.(type) {
			case xproto.SelectionNotifyEvent:
				if e.Requestor != w || e.Selection != selection || e.Target != target {
					continue
				}
				if e.Property != a.property || incremental {
					return representation{}, errTransfer
				}
				p, err := readProperty(c, w, a.property, false)
				if err != nil {
					return representation{}, err
				}
				if p.kind == a.incr {
					if p.format != 32 || len(p.data) != 4 || binary.LittleEndian.Uint32(p.data) > maxSelectionBytes {
						return representation{}, errTransfer
					}
					incremental = true
					if xproto.DeletePropertyChecked(c, w, a.property).Check() != nil {
						return representation{}, errTransfer
					}
					continue
				}
				current, err := selectionOwner(c, selection)
				if err != nil || current != initial || p.kind == 0 {
					return representation{}, errTransfer
				}
				return p, nil
			case xproto.PropertyNotifyEvent:
				if !incremental || e.Window != w || e.Atom != a.property || e.State != xproto.PropertyNewValue {
					continue
				}
				p, err := readProperty(c, w, a.property, true)
				if err != nil {
					return representation{}, err
				}
				if p.kind == 0 {
					continue
				}
				expected := target
				if target == a.targets {
					expected = a.atom
				}
				if p.kind != expected || (p.format != 8 && p.format != 32) {
					return representation{}, errTransfer
				}
				if result.kind != 0 && (result.kind != p.kind || result.format != p.format) {
					return representation{}, errTransfer
				}
				result.kind, result.format = p.kind, p.format
				if len(p.data) == 0 {
					current, err := selectionOwner(c, selection)
					if err != nil || current != initial {
						return representation{}, errTransfer
					}
					return result, nil
				}
				result.data, err = AppendChunk(result.data, p.data)
				if err != nil {
					return representation{}, err
				}
			}
		}
	}
}

func sendSelection(c *xgb.Conn, a atoms, e xproto.SelectionRequestEvent, data []byte) {
	prop := e.Property
	if prop == 0 {
		prop = e.Target
	}
	var err error
	switch e.Target {
	case a.targets:
		buf := make([]byte, 8)
		binary.LittleEndian.PutUint32(buf, uint32(a.targets))
		binary.LittleEndian.PutUint32(buf[4:], uint32(a.utf8))
		err = xproto.ChangePropertyChecked(c, xproto.PropModeReplace, e.Requestor, prop, a.atom, 32, 2, buf).Check()
	case a.utf8:
		err = xproto.ChangePropertyChecked(c, xproto.PropModeReplace, e.Requestor, prop, a.utf8, 8, uint32(len(data)), data).Check()
	default:
		err = errTransfer
	}
	if err != nil {
		prop = 0
	}
	reply := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: prop}
	_ = xproto.SendEventChecked(c, false, e.Requestor, 0, string(reply.Bytes())).Check()
}
