//go:build linux

package linuxx11probe

import (
	"encoding/binary"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

type tray struct {
	icon, menu, host, target xproto.Window
	gc                       xproto.Gcontext
	font                     xproto.Font
	screen                   *xproto.ScreenInfo
	quit                     bool
}

func (t *tray) dock(p *probe, host xproto.Window, screen *xproto.ScreenInfo) {
	if host == 0 || t.icon != 0 {
		return
	}
	t.screen = screen
	w, err := xproto.NewWindowId(p.c)
	if err != nil {
		return
	}
	mask := uint32(xproto.EventMaskExposure | xproto.EventMaskButtonPress | xproto.EventMaskStructureNotify)
	if xproto.CreateWindowChecked(p.c, screen.RootDepth, w, p.root, 0, 0, 24, 24, 0, xproto.WindowClassInputOutput, screen.RootVisual,
		xproto.CwBackPixel|xproto.CwEventMask, []uint32{screen.WhitePixel, mask}).Check() != nil {
		return
	}
	t.icon = w
	name, err := intern(p.c, "WM_NAME")
	if err != nil {
		t.close(p)
		return
	}
	label := []byte("PasteSlot X11 probe")
	if xproto.ChangePropertyChecked(p.c, xproto.PropModeReplace, w, name, xproto.AtomString, 8, uint32(len(label)), label).Check() != nil {
		t.close(p)
		return
	}
	info := make([]byte, 8)
	binary.LittleEndian.PutUint32(info[4:], 1)
	if xproto.ChangePropertyChecked(p.c, xproto.PropModeReplace, w, p.a.xembedInfo, p.a.xembedInfo, 32, 2, info).Check() != nil {
		t.close(p)
		return
	}
	t.gc, err = xproto.NewGcontextId(p.c)
	if err != nil {
		t.close(p)
		return
	}
	if xproto.CreateGCChecked(p.c, t.gc, xproto.Drawable(p.root), xproto.GcForeground|xproto.GcBackground,
		[]uint32{screen.BlackPixel, screen.WhitePixel}).Check() != nil {
		t.gc = 0
		t.close(p)
		return
	}
	t.host = host
	msg := xproto.ClientMessageEvent{Format: 32, Window: host, Type: p.a.trayOpcode,
		Data: xproto.ClientMessageDataUnionData32New([]uint32{0, 0, uint32(w), 0, 0})}
	if xproto.SendEventChecked(p.c, false, host, 0, string(msg.Bytes())).Check() != nil ||
		xproto.MapWindowChecked(p.c, w).Check() != nil {
		t.close(p)
		return
	}
	p.report("Tray docking requested")
}

func (t *tray) hostChanged(p *probe, host xproto.Window) {
	if host == t.host {
		return
	}
	screen := t.screen
	if screen == nil {
		screen = xproto.Setup(p.c).DefaultScreen(p.c)
	}
	t.close(p)
	if host != 0 {
		t.dock(p, host, screen)
	} else {
		p.report("Tray host unavailable")
	}
}

func (t *tray) closeMenu(p *probe) {
	if t.menu == 0 {
		return
	}
	if t.target != 0 {
		_ = restoreFocus(p.c, t.target, t.menu, t.icon)
	}
	_ = xproto.DestroyWindowChecked(p.c, t.menu).Check()
	t.menu, t.target = 0, 0
	p.report("Tray menu closed")
}

func (t *tray) close(p *probe) {
	t.closeMenu(p)
	if t.icon != 0 {
		_ = xproto.DestroyWindowChecked(p.c, t.icon).Check()
	}
	if t.gc != 0 {
		_ = xproto.FreeGCChecked(p.c, t.gc).Check()
	}
	if t.font != 0 {
		_ = xproto.CloseFontChecked(p.c, t.font).Check()
	}
	t.icon, t.host, t.gc, t.font = 0, 0, 0, 0
}

func (t *tray) openMenu(p *probe, x, y int16) {
	if t.menu != 0 {
		t.closeMenu(p)
		return
	}
	target, err := focused(p.c)
	if err != nil || target == t.icon {
		p.report("Tray target unavailable")
		return
	}
	w, err := xproto.NewWindowId(p.c)
	if err != nil {
		return
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if int(x)+100 > int(t.screen.WidthInPixels) {
		x = int16(int(t.screen.WidthInPixels) - 100)
	}
	if int(y)+28 > int(t.screen.HeightInPixels) {
		y = int16(int(t.screen.HeightInPixels) - 28)
	}
	mask := uint32(xproto.EventMaskExposure | xproto.EventMaskButtonPress | xproto.EventMaskKeyPress | xproto.EventMaskFocusChange)
	if xproto.CreateWindowChecked(p.c, t.screen.RootDepth, w, p.root, x, y, 100, 28, 1, xproto.WindowClassInputOutput, t.screen.RootVisual,
		xproto.CwBackPixel|xproto.CwOverrideRedirect|xproto.CwEventMask, []uint32{t.screen.WhitePixel, 1, mask}).Check() != nil {
		return
	}
	if xproto.MapWindowChecked(p.c, w).Check() != nil {
		_ = xproto.DestroyWindowChecked(p.c, w).Check()
		return
	}
	if xproto.SetInputFocusChecked(p.c, xproto.InputFocusParent, w, 0).Check() != nil {
		_ = xproto.DestroyWindowChecked(p.c, w).Check()
		return
	}
	t.menu, t.target = w, target
	p.report("Tray menu opened")
}

func (t *tray) key(p *probe, e xproto.KeyPressEvent) bool {
	if t.menu == 0 || e.Event != t.menu {
		return false
	}
	// Escape is resolved from the current map, never assumed to be a fixed keycode.
	setup := xproto.Setup(p.c)
	m, err := xproto.GetKeyboardMapping(p.c, setup.MinKeycode, byte(int(setup.MaxKeycode)-int(setup.MinKeycode)+1)).Reply()
	if err == nil && m != nil {
		syms := make([]uint32, len(m.Keysyms))
		for i, s := range m.Keysyms {
			syms[i] = uint32(s)
		}
		esc, ok := ResolveSymbol(byte(setup.MinKeycode), int(m.KeysymsPerKeycode), syms, 0xff1b)
		if ok && byte(e.Detail) == esc {
			t.closeMenu(p)
		}
	}
	return true
}

func (t *tray) event(p *probe, ev xgb.Event) {
	switch e := ev.(type) {
	case xproto.ExposeEvent:
		if e.Count != 0 || t.gc == 0 {
			return
		}
		if e.Window == t.icon {
			_ = xproto.ImageText8Checked(p.c, 1, xproto.Drawable(t.icon), t.gc, 8, 16, "P").Check()
		}
		if e.Window == t.menu && t.menu != 0 {
			_ = xproto.ImageText8Checked(p.c, 4, xproto.Drawable(t.menu), t.gc, 10, 18, "Quit").Check()
		}
	case xproto.ButtonPressEvent:
		if e.Event == t.icon && t.icon != 0 && p.op == nil {
			t.openMenu(p, e.RootX, e.RootY)
		}
		if e.Event == t.menu && t.menu != 0 {
			t.quit = true
		}
	case xproto.FocusOutEvent:
		if e.Event == t.menu && t.menu != 0 {
			t.closeMenu(p)
		}
	case xproto.DestroyNotifyEvent:
		if e.Window == t.icon {
			t.icon = 0
			t.host = 0
			t.close(p)
			p.report("Tray icon destroyed")
		}
	}
}
