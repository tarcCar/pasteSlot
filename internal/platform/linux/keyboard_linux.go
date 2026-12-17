//go:build linux

package linux

import (
	"slices"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"pasteslot/internal/config"
)

type keyboard struct {
	symbols      []uint32
	first, width int
	modMasks     map[config.Modifier]uint16
	locks        uint16
	modCodes     []byte
}

type chord struct {
	key  byte
	mask uint16
}

func resolve(first, width int, symbols []uint32, sym uint32) (byte, bool) {
	if width <= 0 || len(symbols)%width != 0 || sym == 0 {
		return 0, false
	}
	found := 0
	for i := 0; i < len(symbols)/width; i++ {
		if symbols[i*width] != sym {
			continue
		}
		if found != 0 || first+i <= 0 || first+i > 255 {
			return 0, false
		}
		found = first + i
	}
	return byte(found), found != 0
}

func readKeyboard(c *xgb.Conn) (keyboard, bool) {
	setup := xproto.Setup(c)
	count := int(setup.MaxKeycode) - int(setup.MinKeycode) + 1
	if count <= 0 || count > 255 {
		return keyboard{}, false
	}
	m, err := xproto.GetKeyboardMapping(c, setup.MinKeycode, byte(count)).Reply()
	if err != nil || m == nil || m.KeysymsPerKeycode == 0 {
		return keyboard{}, false
	}
	k := keyboard{first: int(setup.MinKeycode), width: int(m.KeysymsPerKeycode), modMasks: make(map[config.Modifier]uint16)}
	for _, s := range m.Keysyms {
		k.symbols = append(k.symbols, uint32(s))
	}
	mods, err := xproto.GetModifierMapping(c).Reply()
	if err != nil || mods == nil || mods.KeycodesPerModifier == 0 || len(mods.Keycodes) != 8*int(mods.KeycodesPerModifier) {
		return keyboard{}, false
	}
	stride := int(mods.KeycodesPerModifier)
	// X11 assigns the first three modifier bits to Shift, Lock and Control.
	// Resolve Alt and Meta from the server map rather than assuming Mod1/Mod4.
	for mod := 0; mod < 8; mod++ {
		bit := uint16(1 << mod)
		for _, code := range mods.Keycodes[mod*stride : (mod+1)*stride] {
			if code == 0 {
				continue
			}
			k.modCodes = append(k.modCodes, byte(code))
			idx := (int(code) - k.first) * k.width
			if idx < 0 || idx+k.width > len(k.symbols) {
				return keyboard{}, false
			}
			for _, sym := range k.symbols[idx : idx+1] {
				switch sym {
				case 0xffe1, 0xffe2:
					if mod == 0 {
						k.modMasks[config.ModifierShift] |= bit
					}
				case 0xffe3, 0xffe4:
					if mod == 2 {
						k.modMasks[config.ModifierControl] |= bit
					}
				case 0xffe9, 0xffea:
					k.modMasks[config.ModifierAlt] |= bit
				case 0xffeb, 0xffec, 0xffe7, 0xffe8:
					k.modMasks[config.ModifierMeta] |= bit
				case 0xffe5, 0xffe6, 0xff7f, 0xff14:
					if mod == 0 || mod == 2 {
						return keyboard{}, false
					}
					k.locks |= bit
				}
			}
		}
	}
	return k, true
}

func keySymbol(name string) (uint32, bool) {
	name = strings.ToUpper(name)
	if len(name) == 1 {
		b := name[0]
		if b >= 'A' && b <= 'Z' {
			return uint32(b - 'A' + 'a'), true
		}
		if b >= '0' && b <= '9' {
			return uint32(b), true
		}
	}
	keys := map[string]uint32{"SPACE": 0x20, "TAB": 0xff09, "ENTER": 0xff0d, "RETURN": 0xff0d, "ESC": 0xff1b, "ESCAPE": 0xff1b,
		"BACKSPACE": 0xff08, "DELETE": 0xffff, "DEL": 0xffff, "HOME": 0xff50, "END": 0xff57, "PAGEUP": 0xff55, "PAGEDOWN": 0xff56,
		"LEFT": 0xff51, "UP": 0xff52, "RIGHT": 0xff53, "DOWN": 0xff54}
	if sym, ok := keys[name]; ok {
		return sym, true
	}
	if strings.HasPrefix(name, "F") && len(name) > 1 && len(name) <= 3 {
		n := 0
		for _, b := range name[1:] {
			if b < '0' || b > '9' {
				return 0, false
			}
			n = n*10 + int(b-'0')
		}
		if n >= 1 && n <= 24 {
			return uint32(0xffbe + n - 1), true
		}
	}
	return 0, false
}

func (k keyboard) chord(s config.Shortcut) (chord, bool) {
	sym, ok := keySymbol(s.Key)
	if !ok || len(s.Modifiers) == 0 {
		return chord{}, false
	}
	key, ok := resolve(k.first, k.width, k.symbols, sym)
	if !ok {
		return chord{}, false
	}
	var mask uint16
	for _, mod := range s.Modifiers {
		bit := k.modMasks[mod]
		// A modifier mapped to multiple masks or sharing another modifier
		// is ambiguous and cannot be safely registered.
		if bit == 0 || bit&(bit-1) != 0 || bit&mask != 0 || bit&k.locks != 0 {
			return chord{}, false
		}
		for other, otherMask := range k.modMasks {
			if other != mod && otherMask&bit != 0 {
				return chord{}, false
			}
		}
		mask |= bit
	}
	return chord{key, mask}, true
}

func lockVariants(base, locks uint16) []uint16 {
	variants := []uint16{base}
	for bit := uint16(1); bit <= 128; bit <<= 1 {
		if locks&bit == 0 || base&bit != 0 {
			continue
		}
		n := len(variants)
		for _, v := range variants[:n] {
			variants = append(variants, v|bit)
		}
	}
	return variants
}

func keysReleased(bitmap []byte, codes []byte) bool {
	if len(bitmap) != 32 {
		return false
	}
	for _, code := range codes {
		if code == 0 || bitmap[code/8]&(1<<(code%8)) != 0 {
			return false
		}
	}
	return true
}

func (k keyboard) same(other keyboard) bool {
	if k.first != other.first || k.width != other.width || k.locks != other.locks || !slices.Equal(k.symbols, other.symbols) || !slices.Equal(k.modCodes, other.modCodes) || len(k.modMasks) != len(other.modMasks) {
		return false
	}
	for m, v := range k.modMasks {
		if other.modMasks[m] != v {
			return false
		}
	}
	return true
}

// sendPaste releases only keys successfully pressed by this operation.
// A successful XTEST request does not prove that a client consumed the text.
func sendPaste(c *xgb.Conn, k keyboard) (submitted bool, ok bool) {
	ctrl, cok := resolve(k.first, k.width, k.symbols, 0xffe3)
	v, vok := resolve(k.first, k.width, k.symbols, 'v')
	if !cok || !vok || k.modMasks[config.ModifierControl] == 0 {
		return false, false
	}
	pressed := make([]byte, 0, 2)
	defer func() {
		for i := len(pressed) - 1; i >= 0; i-- {
			_ = xtest.FakeInputChecked(c, xproto.KeyRelease, pressed[i], 0, 0, 0, 0, 0).Check()
		}
	}()
	for _, code := range []byte{ctrl, v} {
		if xtest.FakeInputChecked(c, xproto.KeyPress, code, 0, 0, 0, 0, 0).Check() != nil {
			return submitted, false
		}
		pressed = append(pressed, code)
		if code == v {
			submitted = true
		}
	}
	for len(pressed) > 0 {
		i := len(pressed) - 1
		if xtest.FakeInputChecked(c, xproto.KeyRelease, pressed[i], 0, 0, 0, 0, 0).Check() != nil {
			return submitted, false
		}
		pressed = pressed[:i]
	}
	return submitted, true
}
