//go:build linux

package linux

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"

	"pasteslot/internal/platform"
)

func assertClipboardIdle(t *testing.T, p *Adapter) {
	t.Helper()
	// Fence the event consumer so queued notifications cannot hide an idle
	// subscription in the local state check.
	if !p.barrier(context.Background()) {
		t.Fatal("idle fence failed")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.clipWatching || p.clipKnown || p.clip != (selectionStamp{}) {
		t.Fatal("clipboard state retained while idle")
	}
}

func TestPrivateClipboardSubscriptionScope(t *testing.T) {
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
		t.Fatal("owner unavailable")
	}
	assertClipboardIdle(t, p)
	if !p.beginClipboard() {
		t.Fatal("subscription failed")
	}
	stamp, ok := p.stamp(context.Background())
	if !ok || stamp.owner != f.w {
		t.Fatal("initial owner missing")
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("reacquisition failed")
	}
	next, ok := p.stamp(context.Background())
	if !ok || next.generation <= stamp.generation {
		t.Fatal("reacquisition missed")
	}
	if !p.endClipboard() {
		t.Fatal("unsubscribe failed")
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("idle owner change failed")
	}
	assertClipboardIdle(t, p)

	// Refusal and cancellation must both unsubscribe.
	f.extra.Store(true)
	if _, err = p.PasteText(context.Background(), token, "synthetic"); err == nil {
		t.Fatal("unsupported selection accepted")
	}
	assertClipboardIdle(t, p)
	f.extra.Store(false)
	f.stall.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	_, err = p.PasteText(ctx, token, "synthetic")
	cancel()
	if err == nil {
		t.Fatal("stalled selection accepted")
	}
	assertClipboardIdle(t, p)
	f.stall.Store(false)
	if xproto.SetSelectionOwnerChecked(f.c, 0, f.a.clipboard, 0).Check() != nil {
		t.Fatal("owner release failed")
	}
	if _, err = p.PasteText(context.Background(), token, "synthetic"); err != nil {
		t.Fatal(err)
	}
	assertClipboardIdle(t, p)
	// An external owner's text can be reoffered while idle without keeping
	// the clipboard subscription active.
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("owner unavailable")
	}
	result, err := p.PasteText(context.Background(), token, "synthetic")
	if err == nil || result.ClipboardRestored || !result.TextDeliveryAmbiguous {
		t.Fatal("external restoration misreported")
	}
	assertClipboardIdle(t, p)
	v, ok := p.readSelection(context.Background(), f.a.clipboard, f.a.utf8)
	if !ok || !bytes.Equal(v.data, []byte("synthetic previous")) {
		t.Fatal("idle reoffer unavailable")
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("competing owner failed")
	}
	waitState(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return !p.owns && p.serving == nil })
	assertClipboardIdle(t, p)
}

func TestPrivateBoundedResources(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var allocations atomic.Int32
	p.allocateWindow = func() (xproto.Window, bool) {
		if allocations.Add(1) > 2 {
			return 0, false
		}
		w, err := xproto.NewWindowId(p.c)
		if err != nil {
			return 0, false
		}
		return w, true
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("owner unavailable")
	}
	for i := 0; i < 100; i++ {
		if !p.barrier(context.Background()) {
			t.Fatal("barrier failed", i)
		}
		v, ok := p.readSelection(context.Background(), f.a.clipboard, f.a.utf8)
		if !ok || !bytes.Equal(v.data, []byte("synthetic previous")) {
			t.Fatal("conversion failed", i)
		}
	}
	token, err := p.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if xproto.SetSelectionOwnerChecked(f.c, 0, f.a.clipboard, 0).Check() != nil {
		t.Fatal("owner release failed")
	}
	for i := 0; i < 5; i++ {
		if _, err := p.PasteText(context.Background(), token, "synthetic"); err != nil {
			t.Fatal("paste failed", i, err)
		}
	}
	if allocations.Load() != 2 {
		t.Fatal("resource budget exceeded")
	}
}

func heldRequest(t *testing.T, f *testClient) xproto.SelectionRequestEvent {
	t.Helper()
	select {
	case e := <-f.held:
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("request not received")
		return xproto.SelectionRequestEvent{}
	}
}
func replySelection(t *testing.T, f *testClient, e xproto.SelectionRequestEvent, kind xproto.Atom, format byte, data []byte) {
	t.Helper()
	if err := xproto.ChangePropertyChecked(f.c, xproto.PropModeReplace, e.Requestor, e.Property, kind, format, uint32(len(data))/(uint32(format)/8), data).Check(); err != nil {
		t.Fatal(err)
	}
	reply := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: e.Property}
	if err := xproto.SendEventChecked(f.c, false, e.Requestor, 0, string(reply.Bytes())).Check(); err != nil {
		t.Fatal(err)
	}
}
func waitDelete(t *testing.T, f *testClient, w xproto.Window) {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case e := <-f.deletes:
			if e.Window == w && e.Atom == f.a.property {
				return
			}
		case <-timer.C:
			t.Fatal("INCR acknowledgement missing")
		}
	}
}
func TestPrivateLateRequestsAndPoolRecovery(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f.holdRequests.Store(true)
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("owner unavailable")
	}

	var held []xproto.SelectionRequestEvent
	for i := 0; i < requestPoolSize; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan bool, 1)
		go func() { _, ok := p.readSelection(ctx, f.a.clipboard, f.a.utf8); done <- ok }()
		held = append(held, heldRequest(t, f))
		cancel()
		if <-done {
			t.Fatal("cancelled conversion succeeded")
		}
	}
	if _, ok := p.readSelection(context.Background(), f.a.clipboard, f.a.utf8); ok {
		t.Fatal("exhausted pool reused a slot")
	}
	first := held[0]
	if err := xproto.ChangeWindowAttributesChecked(f.c, first.Requestor, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check(); err != nil {
		t.Fatal(err)
	}
	size := make([]byte, 4)
	binary.LittleEndian.PutUint32(size, 5)
	replySelection(t, f, first, f.a.incr, 32, size)
	waitDelete(t, f, first.Requestor)
	if err := xproto.ChangePropertyChecked(f.c, xproto.PropModeReplace, first.Requestor, first.Property, f.a.utf8, 8, 5, []byte("stale")).Check(); err != nil {
		t.Fatal(err)
	}
	waitDelete(t, f, first.Requestor)
	if err := xproto.ChangePropertyChecked(f.c, xproto.PropModeReplace, first.Requestor, first.Property, f.a.utf8, 8, 0, nil).Check(); err != nil {
		t.Fatal(err)
	}
	waitState(t, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return !p.requests[first.Requestor].busy
	})

	type answer struct {
		data []byte
		ok   bool
	}
	done := make(chan answer, 1)
	go func() {
		v, ok := p.readSelection(context.Background(), f.a.clipboard, f.a.utf8)
		done <- answer{v.data, ok}
	}()
	current := heldRequest(t, f)
	if current.Requestor != first.Requestor {
		t.Fatal("recovered slot not reused")
	}
	replySelection(t, f, current, f.a.utf8, 8, []byte("current"))
	select {
	case a := <-done:
		if !a.ok || !bytes.Equal(a.data, []byte("current")) {
			t.Fatal("stale data accepted")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("current request did not finish")
	}
	// Complete a delayed non-INCR request as well.
	replySelection(t, f, held[1], f.a.utf8, 8, []byte("late"))
	waitState(t, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return !p.requests[held[1].Requestor].busy
	})
}

func TestPrivateFailedCleanupRetiresWatcher(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if !p.beginClipboard() {
		t.Fatal("subscription failed")
	}
	if _, ok := p.stamp(context.Background()); !ok {
		t.Fatal("initial stamp failed")
	}
	// Simulate a failed fence after unsubscribe.
	p.mu.Lock()
	p.barrierBroken = true
	p.mu.Unlock()
	if p.endClipboard() {
		t.Fatal("failed fence accepted")
	}
	p.mu.Lock()
	invalid := p.clipInvalid && !p.clipWatching && !p.clipKnown && p.clip == (selectionStamp{})
	p.mu.Unlock()
	if !invalid || p.beginClipboard() {
		t.Fatal("unsafe watcher reused")
	}
	// Tray notifications remain independent of clipboard subscription.
	tray := p.Tray()
	if _, err := tray.Start(context.Background(), []platform.TrayAction{platform.TrayQuit}); err != nil {
		t.Fatal(err)
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.tray, 0).Check() != nil {
		t.Fatal("tray host failed")
	}
	waitState(t, func() bool { return tray.(platform.TrayStatusSource).Status().State == platform.TrayAvailable })
}

func TestPrivateConnectionLossWithPendingRequest(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	f.holdRequests.Store(true)
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("owner unavailable")
	}
	done := make(chan bool, 1)
	go func() { _, ok := p.readSelection(context.Background(), f.a.clipboard, f.a.utf8); done <- ok }()
	heldRequest(t, f)
	p.c.Close()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("lost connection accepted")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request did not stop")
	}
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("event loop did not stop")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateTrayResourceReuse(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var ids atomic.Int32
	p.mu.Lock()
	p.trayCtl.newWindowID = func() (xproto.Window, bool) {
		if ids.Add(1) > 2 {
			return 0, false
		}
		w, err := xproto.NewWindowId(p.c)
		return w, err == nil
	}
	p.mu.Unlock()
	tray := p.Tray()
	if _, err := tray.Start(context.Background(), []platform.TrayAction{platform.TrayQuit}); err != nil {
		t.Fatal(err)
	}
	status := tray.(platform.TrayStatusSource)
	setHost := func(w xproto.Window) {
		t.Helper()
		if err := xproto.SetSelectionOwnerChecked(f.c, w, f.a.tray, 0).Check(); err != nil {
			t.Fatal(err)
		}
	}
	setHost(f.w)
	waitState(t, func() bool { return status.Status().State == platform.TrayAvailable })
	p.mu.Lock()
	iconID, font, gc := p.tray.iconID, p.tray.font, p.tray.gc
	p.mu.Unlock()
	for i := 0; i < 20; i++ {
		p.mu.Lock()
		icon := p.tray.icon
		p.mu.Unlock()
		click := xproto.ButtonPressEvent{Detail: 1, Event: icon, Root: p.root, RootX: 120, RootY: 120, SameScreen: true}
		if err := xproto.SendEventChecked(f.c, false, icon, xproto.EventMaskButtonPress, string(click.Bytes())).Check(); err != nil {
			t.Fatal(err)
		}
		waitState(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.tray.menu != 0 })
		p.mu.Lock()
		menu := p.tray.menu
		p.closeMenuLocked()
		p.mu.Unlock()
		// A queued focus event from the old visibility interval must be
		// processed before the same window is shown again.
		focusOut := xproto.FocusOutEvent{Event: menu, Mode: xproto.NotifyModeNormal, Detail: xproto.NotifyDetailNonlinear}
		if err := xproto.SendEventChecked(f.c, false, menu, xproto.EventMaskFocusChange, string(focusOut.Bytes())).Check(); err != nil {
			t.Fatal(err)
		}
		setHost(0)
		waitState(t, func() bool { return status.Status().State == platform.TrayUnavailable })
		setHost(f.w)
		waitState(t, func() bool { return status.Status().State == platform.TrayAvailable })
		p.mu.Lock()
		same := p.tray.iconID == iconID && p.tray.icon == iconID && p.tray.menuID == menu && p.tray.font == font && p.tray.gc == gc
		p.mu.Unlock()
		if !same {
			t.Fatal("tray resources changed")
		}
	}
	// A host can destroy the icon. Recreate its allocated ID after a fence.
	if err := xproto.DestroyWindowChecked(f.c, iconID).Check(); err != nil {
		t.Fatal(err)
	}
	waitState(t, func() bool { return status.Status().State == platform.TrayFailed })
	waitState(t, func() bool { return status.Status().State == platform.TrayAvailable })
	if ids.Load() != 2 {
		t.Fatal("tray window budget exceeded")
	}
}

func TestPrivateWindowCreationFailureBudget(t *testing.T) {
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var allocations, creations int
	var pending xproto.Window
	fail := true
	p.allocateWindow = func() (xproto.Window, bool) {
		allocations++
		if allocations > 2 {
			return 0, false
		}
		w, err := xproto.NewWindowId(p.c)
		return w, err == nil
	}
	p.createPrivateWindow = func(w xproto.Window) error {
		creations++
		if pending != 0 && pending != w {
			t.Fatal("failed ID was discarded")
		}
		pending = w
		if fail {
			// A checked request with an invalid parent returns a confirmed
			// protocol error without creating the allocated window.
			return xproto.CreateWindowChecked(p.c, 0, w, 0, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0,
				xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check()
		}
		return p.createPrivateWindowOnServer(w)
	}
	for i := 0; i < 50; i++ {
		if p.barrier(context.Background()) {
			t.Fatal("failed barrier accepted")
		}
	}
	if allocations != 1 || creations != 50 || p.barrierWindow != 0 || len(p.requests) != 0 || p.privateWindowRetired {
		t.Fatal("failed barrier allocation accounting incorrect")
	}
	fail = false
	if !p.barrier(context.Background()) || p.barrierWindow != pending || allocations != 1 || p.pendingPrivateWindow != 0 {
		t.Fatal("barrier did not recover with retained ID")
	}
	pending = 0
	fail = true
	for i := 0; i < 50; i++ {
		p.mu.Lock()
		slot := p.acquireRequestLocked(p.a.clipboard, p.a.utf8)
		p.mu.Unlock()
		if slot != nil {
			t.Fatal("failed requestor entered pool")
		}
	}
	if allocations != 2 || creations != 101 || len(p.requests) != 0 || p.privateWindowRetired {
		t.Fatal("failed requestor allocation accounting incorrect")
	}
	fail = false
	p.mu.Lock()
	slot := p.acquireRequestLocked(p.a.clipboard, p.a.utf8)
	p.mu.Unlock()
	if slot == nil || slot.window != pending || allocations != 2 || p.pendingPrivateWindow != 0 {
		t.Fatal("requestor did not recover with retained ID")
	}
}

func TestPrivateWindowAmbiguousCreationRetiresFacility(t *testing.T) {
	for _, useBarrier := range []bool{true, false} {
		name := "requestor"
		if useBarrier {
			name = "barrier"
		}
		t.Run(name, func(t *testing.T) {
			observer := privateConn(t)
			defer observer.Close()
			p, err := newAdapter(privateConn(t))
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			var allocations, creations int
			var unknown xproto.Window
			p.allocateWindow = func() (xproto.Window, bool) {
				allocations++
				if allocations > 1 {
					return 0, false
				}
				w, err := xproto.NewWindowId(p.c)
				return w, err == nil
			}
			p.createPrivateWindow = func(w xproto.Window) error {
				creations++
				unknown = w
				if err := p.createPrivateWindowOnServer(w); err != nil {
					t.Fatal(err)
				}
				// Model a connection failure after the server may have created
				// the window, before the client can establish the result.
				return io.EOF
			}
			for i := 0; i < 50; i++ {
				if useBarrier {
					if p.barrier(context.Background()) {
						t.Fatal("ambiguous barrier accepted")
					}
				} else {
					p.mu.Lock()
					slot := p.acquireRequestLocked(p.a.clipboard, p.a.utf8)
					p.mu.Unlock()
					if slot != nil {
						t.Fatal("ambiguous requestor entered pool")
					}
				}
			}
			// Both callers share the retired facility.
			if p.barrier(context.Background()) {
				t.Fatal("retired barrier reused")
			}
			p.mu.Lock()
			slot := p.acquireRequestLocked(p.a.clipboard, p.a.utf8)
			p.mu.Unlock()
			if slot != nil || allocations != 1 || creations != 1 || !p.privateWindowRetired || p.barrierWindow != 0 || len(p.requests) != 0 {
				t.Fatal("ambiguous creation retried")
			}
			if _, err := xproto.GetWindowAttributes(observer, unknown).Reply(); err != nil {
				t.Fatal("unknown window was destroyed")
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			waitState(t, func() bool {
				_, err := xproto.GetWindowAttributes(observer, unknown).Reply()
				return err != nil
			})
		})
	}
}
