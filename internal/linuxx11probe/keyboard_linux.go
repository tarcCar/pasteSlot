//go:build linux

package linuxx11probe

import (
	"slices"
	"strconv"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

func itoa(n int) string { return strconv.Itoa(n) }

type keyboard struct {
	paste, copy, control byte
	locks                uint16
	modifiers            []byte
}

func sameKeyboard(a, b keyboard) bool {
	return a.paste == b.paste && a.copy == b.copy && a.control == b.control &&
		a.locks == b.locks && slices.Equal(a.modifiers, b.modifiers)
}

func readKeyboard(c *xgb.Conn) (keyboard, error) {
	setup := xproto.Setup(c)
	count := int(setup.MaxKeycode) - int(setup.MinKeycode) + 1
	if count <= 0 || count > 255 {
		return keyboard{}, errProtocol
	}
	m, err := xproto.GetKeyboardMapping(c, setup.MinKeycode, byte(count)).Reply()
	if err != nil || m == nil || m.KeysymsPerKeycode == 0 {
		return keyboard{}, errProtocol
	}
	syms := make([]uint32, len(m.Keysyms))
	for i, s := range m.Keysyms {
		syms[i] = uint32(s)
	}
	width := int(m.KeysymsPerKeycode)
	find := func(sym uint32) (byte, bool) { return ResolveSymbol(byte(setup.MinKeycode), width, syms, sym) }
	paste, pok := find('v')
	copyKey, cok := find('c')
	ctrl, ctrlOK := find(0xffe3)
	if !pok || !cok || !ctrlOK {
		return keyboard{}, errProtocol
	}
	mods, err := xproto.GetModifierMapping(c).Reply()
	if err != nil || mods == nil || mods.KeycodesPerModifier == 0 {
		return keyboard{}, errProtocol
	}
	stride := int(mods.KeycodesPerModifier)
	if len(mods.Keycodes) != 8*stride {
		return keyboard{}, errProtocol
	}
	k := keyboard{paste: paste, copy: copyKey, control: ctrl}
	ctrlMapped := false
	for mod := 0; mod < 8; mod++ {
		for _, code := range mods.Keycodes[mod*stride : (mod+1)*stride] {
			if code == 0 {
				continue
			}
			k.modifiers = append(k.modifiers, byte(code))
			if byte(code) == ctrl && mod == 2 {
				ctrlMapped = true
			}
			idx := (int(code) - int(setup.MinKeycode)) * width
			if idx < 0 || idx+width > len(syms) {
				return keyboard{}, errProtocol
			}
			for _, sym := range syms[idx : idx+width] {
				if sym == 0xffe5 || sym == 0xffe6 || sym == 0xff7f {
					if mod == 0 || mod == 2 {
						return keyboard{}, errProtocol
					}
					k.locks |= 1 << mod
				}
			}
		}
	}
	if !ctrlMapped {
		return keyboard{}, errProtocol
	}
	k.modifiers = append(k.modifiers, paste, copyKey)
	return k, nil
}

func released(c *xgb.Conn, k keyboard) bool {
	r, err := xproto.QueryKeymap(c).Reply()
	return err == nil && r != nil && KeysReleased(r.Keys, k.modifiers)
}

func focused(c *xgb.Conn) (xproto.Window, error) {
	r, err := xproto.GetInputFocus(c).Reply()
	if err != nil || r == nil || r.Focus <= 1 {
		return 0, errProtocol
	}
	return r.Focus, nil
}

// restoreFocus only changes focus when our own menu owns it.
func restoreFocus(c *xgb.Conn, target, menu, icon xproto.Window) bool {
	current, err := focused(c)
	if err != nil {
		return false
	}
	if current == target {
		return true
	}
	if current != menu && current != icon {
		return false
	}
	a, err := xproto.GetWindowAttributes(c, target).Reply()
	if err != nil || a == nil || a.MapState != xproto.MapStateViewable {
		return false
	}
	if xproto.SetInputFocusChecked(c, xproto.InputFocusParent, target, xproto.TimeCurrentTime).Check() != nil {
		return false
	}
	current, err = focused(c)
	return err == nil && current == target
}

// sendChord releases only keys whose press was successfully submitted here.
func sendChord(c *xgb.Conn, k keyboard, key byte) bool {
	if !released(c, k) {
		return false
	}
	pressed := make([]byte, 0, 2)
	defer func() {
		for i := len(pressed) - 1; i >= 0; i-- {
			_ = xtest.FakeInputChecked(c, xproto.KeyRelease, pressed[i], 0, 0, 0, 0, 0).Check()
		}
	}()
	for _, code := range []byte{k.control, key} {
		if code == 0 || xtest.FakeInputChecked(c, xproto.KeyPress, code, 0, 0, 0, 0, 0).Check() != nil {
			return false
		}
		pressed = append(pressed, code)
	}
	for len(pressed) > 0 {
		i := len(pressed) - 1
		if xtest.FakeInputChecked(c, xproto.KeyRelease, pressed[i], 0, 0, 0, 0, 0).Check() != nil {
			return false
		}
		pressed = pressed[:i]
	}
	return true
}
