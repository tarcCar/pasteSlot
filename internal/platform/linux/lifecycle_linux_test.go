//go:build linux

package linux

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"

	"pasteslot/internal/platform"
)

func waitState(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("private X11 state did not change")
}
func TestPrivateAdapterTransferAndOwnership(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	token, err := p.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("fixture owner unavailable")
	}
	f.incr.Store(true)
	r, err := p.PasteText(context.Background(), token, "synthetic incremental")
	if !isFailure(err, platform.ErrFailed) || r.ClipboardRestored || !r.TextDeliveryAmbiguous {
		t.Fatal("incremental snapshot result incorrect", err)
	}
	select {
	case data := <-f.pasted:
		if !bytes.Equal(data, []byte("synthetic incremental")) {
			t.Fatal("incorrect paste")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("paste missing")
	}
	f.incr.Store(false)
	// A new owner during the read window must not be overwritten.
	f.steal.Store(true)
	r, err = p.PasteText(context.Background(), token, "synthetic change")
	if err == nil || r.ClipboardRestored || !r.TextDeliveryAmbiguous {
		t.Fatal("ownership loss not reported")
	}
	if owner, _ := selectionOwner(f.c, f.a.clipboard); owner != f.w {
		t.Fatal("new owner overwritten")
	}
	f.steal.Store(false)
	f.change.Store(true)
	_, err = p.PasteText(context.Background(), token, "synthetic rejected")
	if err == nil {
		t.Fatal("changing owner accepted")
	}
	f.change.Store(false)
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("fixture owner unavailable")
	}
	f.stall.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err = p.PasteText(ctx, token, "synthetic cancelled")
	cancel()
	if err == nil {
		t.Fatal("stalled transfer accepted")
	}
	if owner, _ := selectionOwner(f.c, f.a.clipboard); owner != f.w {
		t.Fatal("clipboard changed after cancellation")
	}
}
func TestPrivateAdapterTrayLifecycle(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tray := p.Tray()
	status := tray.(platform.TrayStatusSource)
	events, err := tray.Start(context.Background(), []platform.TrayAction{platform.TrayOpenSettings, platform.TrayQuit})
	if err != nil || status.Status().State != platform.TrayUnavailable {
		t.Fatal("absent host status missing", err)
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.tray, 0).Check() != nil {
		t.Fatal("fixture tray unavailable")
	}
	waitState(t, func() bool { return status.Status().State == platform.TrayAvailable })
	if err != nil {
		t.Fatal(err)
	}
	state := func() (xproto.Window, xproto.Window, xproto.Window) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.tray.icon, p.tray.menu, p.tray.host
	}
	icon, _, host := state()
	if icon == 0 || host != f.w {
		t.Fatal("tray not docked")
	}
	if xproto.SetSelectionOwnerChecked(f.c, 0, f.a.tray, 0).Check() != nil {
		t.Fatal("fixture tray release failed")
	}
	waitState(t, func() bool { icon, _, host := state(); return icon == 0 && host == 0 })
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.tray, 0).Check() != nil {
		t.Fatal("fixture tray reclaim failed")
	}
	waitState(t, func() bool { icon, _, host := state(); return icon != 0 && host == f.w })
	icon, _, _ = state()
	click := func(w xproto.Window, y int16) {
		t.Helper()
		e := xproto.ButtonPressEvent{Detail: 1, Event: w, Root: p.root, EventY: y, RootX: 120, RootY: 120, SameScreen: true}
		if xproto.SendEventChecked(f.c, false, w, xproto.EventMaskButtonPress, string(e.Bytes())).Check() != nil {
			t.Fatal("private tray click failed")
		}
	}
	click(icon, 0)
	waitState(t, func() bool { _, menu, _ := state(); return menu != 0 })
	f.key(t, xproto.KeyPress, f.symbol(t, 0xff1b))
	f.key(t, xproto.KeyRelease, f.symbol(t, 0xff1b))
	waitState(t, func() bool { _, menu, _ := state(); return menu == 0 })
	focus, err := xproto.GetInputFocus(f.c).Reply()
	if err != nil || focus.Focus != f.w {
		t.Fatal("menu cancellation did not restore focus")
	}
	click(icon, 0)
	waitState(t, func() bool { _, menu, _ := state(); return menu != 0 })
	_, menu, _ := state()
	click(menu, 30)
	select {
	case e := <-events:
		if e.Action != platform.TrayQuit {
			t.Fatal("incorrect tray action")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tray action missing")
	}
	if err := p.Tray().Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-events; ok {
		t.Fatal("tray stream not closed")
	}
}
