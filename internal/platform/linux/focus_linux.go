//go:build linux

package linux

import (
	"encoding/binary"
	"strconv"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func itoa(n int) string { return strconv.Itoa(n) }
func propertyWindow(c *xgb.Conn, w xproto.Window, atom xproto.Atom) (xproto.Window, bool) {
	r, err := xproto.GetProperty(c, false, w, atom, xproto.GetPropertyTypeAny, 0, 1).Reply()
	if err != nil || r == nil || r.Format != 32 || len(r.Value) != 4 {
		return 0, false
	}
	return xproto.Window(binary.LittleEndian.Uint32(r.Value)), true
}
func parent(c *xgb.Conn, w xproto.Window) (xproto.Window, bool) {
	if w <= 1 {
		return 0, false
	}
	r, err := xproto.QueryTree(c, w).Reply()
	if err != nil || r == nil || r.Parent == w {
		return 0, false
	}
	return r.Parent, true
}

// ancestor includes equality and bounds traversal for malformed window trees.
func ancestor(c *xgb.Conn, w, above xproto.Window) bool {
	if above <= 1 {
		return false
	}
	for i := 0; i < 32 && w > 1; i++ {
		if w == above {
			return true
		}
		var ok bool
		w, ok = parent(c, w)
		if !ok {
			return false
		}
	}
	return false
}
func ownedByProcess(c *xgb.Conn, w xproto.Window, pidAtom xproto.Atom, pid uint32) bool {
	for i := 0; i < 32 && w > 1; i++ {
		if value, ok := propertyWindow(c, w, pidAtom); ok && uint32(value) == pid {
			return true
		}
		var ok bool
		w, ok = parent(c, w)
		if !ok {
			break
		}
	}
	return false
}
func activate(c *xgb.Conn, root xproto.Window, t target, active xproto.Atom) bool {
	attr, err := xproto.GetWindowAttributes(c, t.client).Reply()
	if err != nil || attr == nil || attr.MapState != xproto.MapStateViewable {
		return false
	}
	// A window manager advertises an active window. Ask it to activate the
	// original client, then let the event loop observe the focus change.
	if _, hasWM := propertyWindow(c, root, active); hasWM {
		msg := xproto.ClientMessageEvent{Format: 32, Window: t.client, Type: active,
			Data: xproto.ClientMessageDataUnionData32New([]uint32{1, xproto.TimeCurrentTime, 0, 0, 0})}
		return xproto.SendEventChecked(c, false, root, xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify, string(msg.Bytes())).Check() == nil
	}
	return xproto.SetInputFocusChecked(c, xproto.InputFocusParent, t.focus, xproto.TimeCurrentTime).Check() == nil
}
