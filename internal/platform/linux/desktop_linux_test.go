//go:build linux

package linux

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"pasteslot/internal/platform"
)

// This test runs only inside the isolated desktop sessions created by the lab
// scripts. Mousepad and its clipboard are private to that display.
func TestPrivateDesktopAdapter(t *testing.T) {
	if os.Getenv("PASTESLOT_X11_DESKTOP") == "" {
		t.Skip("requires private Xfce or Plasma")
	}
	c := privateConn(t)
	defer c.Close()
	a, ok := makeAtoms(c)
	if !ok {
		t.Fatal("atoms unavailable")
	}
	root := xproto.Setup(c).DefaultScreen(c).Root
	if owner, err := selectionOwner(c, a.clipboard); err != nil || owner != 0 {
		t.Fatal("private clipboard must be empty")
	}
	file := filepath.Join(t.TempDir(), "synthetic.txt")
	if os.WriteFile(file, nil, 0600) != nil {
		t.Fatal("fixture file unavailable")
	}
	editor := exec.Command("mousepad", "--disable-server", file)
	editor.Stdout, editor.Stderr = io.Discard, io.Discard
	if editor.Start() != nil {
		t.Fatal("editor launch failed")
	}
	defer func() { _ = editor.Process.Kill(); _ = editor.Wait() }()
	active, ok := intern(c, "_NET_ACTIVE_WINDOW")
	clients, cok := intern(c, "_NET_CLIENT_LIST")
	if !ok || !cok {
		t.Fatal("window manager unavailable")
	}
	var client xproto.Window
	requested := false
	waitState(t, func() bool {
		list, err := xproto.GetProperty(c, false, root, clients, xproto.GetPropertyTypeAny, 0, 4096).Reply()
		if err != nil || list == nil || list.Format != 32 {
			return false
		}
		for i := 0; i+4 <= len(list.Value); i += 4 {
			w := xproto.Window(uint32(list.Value[i]) | uint32(list.Value[i+1])<<8 | uint32(list.Value[i+2])<<16 | uint32(list.Value[i+3])<<24)
			pid, ok := propertyWindow(c, w, a.pid)
			if !ok || int(pid) != editor.Process.Pid {
				continue
			}
			client = w
			if !requested {
				msg := xproto.ClientMessageEvent{Format: 32, Window: w, Type: active,
					Data: xproto.ClientMessageDataUnionData32New([]uint32{2, 0, 0, 0, 0})}
				_ = xproto.SendEventChecked(c, false, root, xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify, string(msg.Bytes())).Check()
				requested = true
			}
		}
		focus, err := xproto.GetInputFocus(c).Reply()
		return err == nil && focus != nil && client != 0 && ancestor(c, focus.Focus, client)
	})
	p, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	registerPaste(t, p)
	var events <-chan platform.TrayEvent
	waitState(t, func() bool { host, err := selectionOwner(c, a.tray); return err == nil && host != 0 })
	events, err = p.Tray().Start(context.Background(), []platform.TrayAction{platform.TrayOpenSettings, platform.TrayQuit})
	if err != nil || events == nil {
		t.Fatal("desktop tray start failed", err)
	}
	waitState(t, func() bool {
		p.mu.Lock()
		icon := p.tray.icon
		p.mu.Unlock()
		if icon == 0 {
			return false
		}
		r, err := xproto.QueryTree(c, icon).Reply()
		return err == nil && r != nil && r.Parent != root && r.Parent != 0
	})
	ensureEditor := func() {
		requested := false
		waitState(t, func() bool {
			focus, err := xproto.GetInputFocus(c).Reply()
			if err == nil && focus != nil && ancestor(c, focus.Focus, client) {
				return true
			}
			if !requested {
				msg := xproto.ClientMessageEvent{Format: 32, Window: client, Type: active, Data: xproto.ClientMessageDataUnionData32New([]uint32{2, 0, 0, 0, 0})}
				_ = xproto.SendEventChecked(c, false, root, xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify, string(msg.Bytes())).Check()
				requested = true
			}
			return false
		})
	}
	ensureEditor()
	k, ok := readKeyboard(c)
	if !ok || xtest.Init(c) != nil {
		t.Fatal("desktop input unavailable")
	}
	key := func(typ, code byte) {
		t.Helper()
		if xtest.FakeInputChecked(c, typ, code, 0, 0, 0, 0, 0).Check() != nil {
			t.Fatal("private input failed")
		}
	}
	symbol := func(sym uint32) byte {
		t.Helper()
		code, ok := resolve(k.first, k.width, k.symbols, sym)
		if !ok {
			t.Fatal("private key unavailable")
		}
		return code
	}
	ctrl, shift, v := symbol(0xffe3), symbol(0xffe1), symbol('v')
	key(xproto.KeyPress, ctrl)
	key(xproto.KeyPress, shift)
	key(xproto.KeyPress, v)
	var event platform.HotkeyEvent
	select {
	case event = <-p.Hotkeys().Events():
	case <-time.After(5 * time.Second):
		t.Fatal("desktop hotkey missing")
	}
	p.mu.Lock()
	target, valid := p.targetLocked(event.Target)
	p.mu.Unlock()
	if !valid || !ancestor(c, target.focus, client) {
		t.Fatal("hotkey did not capture editor")
	}
	key(xproto.KeyRelease, v)
	key(xproto.KeyRelease, shift)
	key(xproto.KeyRelease, ctrl)
	result, err := p.PasteText(context.Background(), event.Target, "synthetic desktop paste")
	if err != nil || !result.TextDeliveryAmbiguous || !result.ClipboardRestored {
		var f *platform.Failure
		errors.As(err, &f)
		t.Fatalf("desktop paste failed: %v (%+v)", err, f)
	}
	ensureEditor()
	// The private editor explicitly copies the synthetic document once.
	key(xproto.KeyPress, ctrl)
	key(xproto.KeyPress, symbol('a'))
	key(xproto.KeyRelease, symbol('a'))
	key(xproto.KeyRelease, ctrl)
	key(xproto.KeyPress, ctrl)
	key(xproto.KeyPress, symbol('c'))
	key(xproto.KeyRelease, symbol('c'))
	key(xproto.KeyRelease, ctrl)
	time.Sleep(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	data, ok := p.readSelection(ctx, a.clipboard, a.utf8)
	cancel()
	if !ok || !bytes.Equal(data.data, []byte("synthetic desktop paste")) {
		t.Fatalf("desktop paste delivery unconfirmed: transfer=%t length=%d", ok, len(data.data))
	}
}
