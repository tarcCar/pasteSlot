package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
	"pasteslot/internal/linuxx11probe"
)

func atom(c *xgb.Conn, s string) xproto.Atom {
	r, e := xproto.InternAtom(c, false, uint16(len(s)), s).Reply()
	if e != nil {
		return 0
	}
	return r.Atom
}
func owner(c *xgb.Conn, a xproto.Atom) xproto.Window {
	r, e := xproto.GetSelectionOwner(c, a).Reply()
	if e != nil {
		return 0
	}
	return r.Owner
}
func focus(c *xgb.Conn) xproto.Window {
	r, e := xproto.GetInputFocus(c).Reply()
	if e != nil {
		return 0
	}
	return r.Focus
}
func key(c *xgb.Conn, sym xproto.Keysym) xproto.Keycode {
	s := xproto.Setup(c)
	r, e := xproto.GetKeyboardMapping(c, s.MinKeycode, byte(s.MaxKeycode-s.MinKeycode+1)).Reply()
	if e != nil || r.KeysymsPerKeycode == 0 {
		return 0
	}
	var found xproto.Keycode
	for i := 0; i < int(s.MaxKeycode-s.MinKeycode+1); i++ {
		if r.Keysyms[i*int(r.KeysymsPerKeycode)] == sym {
			if found != 0 {
				return 0
			}
			found = s.MinKeycode + xproto.Keycode(i)
		}
	}
	return found
}
func chord(c *xgb.Conn, k xproto.Keycode) bool {
	ctrl := key(c, 0xffe3)
	if ctrl == 0 || k == 0 {
		return false
	}
	for _, v := range []struct {
		t byte
		k xproto.Keycode
	}{{xproto.KeyPress, ctrl}, {xproto.KeyPress, k}, {xproto.KeyRelease, k}, {xproto.KeyRelease, ctrl}} {
		if xtest.FakeInputChecked(c, v.t, byte(v.k), 0, 0, 0, 0, 0).Check() != nil {
			return false
		}
	}
	return true
}
func main() {
	c, e := xgb.NewConn()
	if e != nil {
		fmt.Println("X11 connection unavailable")
		return
	}
	defer c.Close()
	screen := xproto.Setup(c).DefaultScreen(c)
	root := screen.Root
	w, e := xproto.NewWindowId(c)
	if e != nil {
		return
	}
	if xproto.CreateWindowChecked(c, screen.RootDepth, w, root, 0, 0, 24, 24, 0, xproto.WindowClassInputOutput, screen.RootVisual, xproto.CwEventMask, []uint32{xproto.EventMaskButtonPress | xproto.EventMaskStructureNotify | xproto.EventMaskPropertyChange}).Check() != nil {
		return
	}
	defer xproto.DestroyWindow(c, w)
	clip := atom(c, "CLIPBOARD")
	utf := atom(c, "UTF8_STRING")
	targets := atom(c, "TARGETS")
	prop := atom(c, "PASTESLOT_PROBE")
	tray := atom(c, "_NET_SYSTEM_TRAY_S0")
	if host := owner(c, tray); host != 0 {
		info := make([]byte, 8)
		binary.LittleEndian.PutUint32(info, 0)
		binary.LittleEndian.PutUint32(info[4:], 1)
		xproto.ChangeProperty(c, xproto.PropModeReplace, w, atom(c, "_XEMBED_INFO"), atom(c, "_XEMBED_INFO"), 32, 2, info)
		msg := xproto.ClientMessageEvent{Format: 32, Window: host, Type: atom(c, "_NET_SYSTEM_TRAY_OPCODE"), Data: xproto.ClientMessageDataUnionData32New([]uint32{0, 0, uint32(w), 0, 0})}
		xproto.SendEvent(c, false, host, 0, string(msg.Bytes()))
		xproto.MapWindow(c, w)
		fmt.Println("Tray docking requested")
	} else {
		fmt.Println("No X11 tray host")
	}
	xt := xtest.Init(c) == nil
	if !xt {
		fmt.Println("XTEST unavailable")
	}
	v := key(c, 'v')
	copyKey := key(c, 'c')
	if v == 0 || copyKey == 0 {
		fmt.Println("Shortcut mapping unavailable")
		return
	}
	masks := linuxx11probe.LockVariants(xproto.ModMaskControl|xproto.ModMaskShift, xproto.ModMaskLock, xproto.ModMask2)
	for _, k := range []xproto.Keycode{v, copyKey} {
		for _, m := range masks {
			if e := xproto.GrabKeyChecked(c, false, root, m, k, xproto.GrabModeAsync, xproto.GrabModeAsync).Check(); e != nil {
				fmt.Println("Shortcut conflict")
				return
			}
			defer xproto.UngrabKey(c, k, root, m)
		}
	}
	fmt.Println("Shortcuts registered. Ctrl+Shift+V requests synthetic paste; Ctrl+Shift+C requests copy. Ctrl+C in this console quits.")
	events := make(chan xgb.Event, 32)
	go func() {
		defer close(events)
		for {
			ev, err := c.WaitForEvent()
			if err != nil {
				return
			}
			if ev != nil {
				events <- ev
			}
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	var timer <-chan time.Time
	var active bool
	var before xproto.Window
	var mode xproto.Keycode
	cleanup := func() {
		if owner(c, clip) == w {
			xproto.SetSelectionOwner(c, 0, clip, 0)
		}
		active = false
		timer = nil
	}
	defer cleanup()
	for {
		select {
		case <-stop:
			return
		case <-timer:
			if mode == copyKey {
				after := owner(c, clip)
				fmt.Printf("Copy owner changed: %t; writer unverified; capture refused\n", linuxx11probe.FreshOwner(uint32(before), uint32(after)))
			}
			cleanup()
		case ev, ok := <-events:
			if !ok {
				return
			}
			switch t := ev.(type) {
			case xproto.KeyPressEvent:
				k := xproto.Keycode(t.Detail)
				if active || !xt || (k != v && k != copyKey) {
					continue
				}
				target := focus(c)
				if target <= 1 {
					fmt.Println("No usable target")
					continue
				}
				before = owner(c, clip)
				if !linuxx11probe.CanReplace(uint32(before)) {
					fmt.Println("Clipboard occupied; operation declined")
					continue
				}
				mode = k
				if k == v {
					xproto.SetSelectionOwner(c, w, clip, 0)
					if owner(c, clip) != w {
						fmt.Println("Clipboard ownership failed")
						continue
					}
				}
				if focus(c) != target || !chord(c, k) {
					fmt.Println("Input failed")
					cleanup()
					continue
				}
				active = true
				timer = time.After(2 * time.Second)
				if k == v {
					fmt.Println("Synthetic paste submitted; delivery unverified")
				}
			case xproto.SelectionRequestEvent:
				p := t.Property
				if p == 0 {
					p = t.Target
				}
				success := false
				if active && mode == v && t.Selection == clip {
					if t.Target == utf {
						data := []byte("PasteSlot X11 probe")
						xproto.ChangeProperty(c, xproto.PropModeReplace, t.Requestor, p, utf, 8, uint32(len(data)), data)
						success = true
					}
					if t.Target == targets {
						data := make([]byte, 8)
						binary.LittleEndian.PutUint32(data, uint32(targets))
						binary.LittleEndian.PutUint32(data[4:], uint32(utf))
						xproto.ChangeProperty(c, xproto.PropModeReplace, t.Requestor, p, xproto.AtomAtom, 32, 2, data)
						success = true
					}
				}
				if !success {
					p = 0
				}
				reply := xproto.SelectionNotifyEvent{Time: t.Time, Requestor: t.Requestor, Selection: t.Selection, Target: t.Target, Property: p}
				xproto.SendEvent(c, false, t.Requestor, 0, string(reply.Bytes()))
			case xproto.ButtonPressEvent:
				fmt.Println("Tray clicked; press Ctrl+C in console to quit")
			case xproto.SelectionNotifyEvent:
				_ = prop
			}
		}
	}
}
