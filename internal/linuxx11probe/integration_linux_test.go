//go:build linux

package linuxx11probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

var fixtureText = []byte("Synthetic X11 fixture")

type transfer struct {
	requestor xproto.Window
	property  xproto.Atom
	kind      xproto.Atom
	format    byte
	data      []byte
	step      int
}
type fixture struct {
	c                  *xgb.Conn
	a                  atoms
	window             xproto.Window
	keyboard           keyboard
	shift              byte
	docked             chan struct{}
	pasted             chan bool
	incr               bool
	stall, changeOwner atomic.Bool
	requests           chan struct{}
}

func privateDisplay(t *testing.T) string {
	t.Helper()
	display := os.Getenv("PASTESLOT_X11_TEST_DISPLAY")
	if display == "" {
		t.Skip("requires the private X11 test script")
	}
	if !IsolatedDisplay(display) || os.Getenv("DISPLAY") != display ||
		os.Getenv("PASTESLOT_X11_PRIVATE_TEST") != "1" || os.Getenv("XAUTHORITY") == "" {
		t.Fatal("private X11 test environment required")
	}
	return display
}

func testSymbol(t *testing.T, c *xgb.Conn, sym uint32) byte {
	t.Helper()
	setup := xproto.Setup(c)
	r, err := xproto.GetKeyboardMapping(c, setup.MinKeycode, byte(int(setup.MaxKeycode)-int(setup.MinKeycode)+1)).Reply()
	if err != nil || r == nil {
		t.Fatal("keyboard mapping unavailable")
	}
	symbols := make([]uint32, len(r.Keysyms))
	for i, s := range r.Keysyms {
		symbols[i] = uint32(s)
	}
	code, ok := ResolveSymbol(byte(setup.MinKeycode), int(r.KeysymsPerKeycode), symbols, sym)
	if !ok {
		t.Fatal("ambiguous test key")
	}
	return code
}

func newFixture(t *testing.T, display string, incr bool) *fixture {
	t.Helper()
	c, err := connect(display)
	if err != nil {
		t.Fatal("private X server unavailable:", err)
	}
	a, err := makeAtoms(c)
	if err != nil {
		c.Close()
		t.Fatal("atoms unavailable")
	}
	owner, err := selectionOwner(c, a.clipboard)
	if err != nil || owner != 0 {
		c.Close()
		t.Fatal("private clipboard must be empty")
	}
	k, err := readKeyboard(c)
	if err != nil {
		c.Close()
		t.Fatal("keyboard unavailable")
	}
	f := &fixture{c: c, a: a, keyboard: k, shift: testSymbol(t, c, 0xffe1), docked: make(chan struct{}, 4), pasted: make(chan bool, 4), incr: incr, requests: make(chan struct{}, 8)}
	f.window, err = xproto.NewWindowId(c)
	if err != nil {
		c.Close()
		t.Fatal("window ID unavailable")
	}
	screen := xproto.Setup(c).DefaultScreen(c)
	if xproto.CreateWindowChecked(c, screen.RootDepth, f.window, screen.Root, 200, 200, 160, 80, 0,
		xproto.WindowClassInputOutput, screen.RootVisual, xproto.CwEventMask, []uint32{xproto.EventMaskKeyPress | xproto.EventMaskPropertyChange | xproto.EventMaskStructureNotify}).Check() != nil {
		c.Close()
		t.Fatal("fixture window unavailable")
	}
	if xproto.MapWindowChecked(c, f.window).Check() != nil || !waitMapped(c, f.window) ||
		xproto.SetInputFocusChecked(c, xproto.InputFocusParent, f.window, 0).Check() != nil {
		c.Close()
		t.Fatal("fixture focus unavailable")
	}
	if xtest.Init(c) != nil {
		c.Close()
		t.Fatal("XTEST unavailable")
	}
	go f.serve()
	return f
}

func waitMapped(c *xgb.Conn, window xproto.Window) bool {
	attrs, err := xproto.GetWindowAttributes(c, window).Reply()
	if err == nil && attrs != nil && attrs.MapState == xproto.MapStateViewable {
		return true
	}
	events := make(chan bool, 1)
	go func() {
		for {
			ev, err := c.WaitForEvent()
			if err != nil || ev == nil {
				events <- false
				return
			}
			if e, ok := ev.(xproto.MapNotifyEvent); ok && e.Window == window {
				events <- true
				return
			}
		}
	}()
	select {
	case ok := <-events:
		return ok
	case <-time.After(5 * time.Second):
		return false
	}
}

func (f *fixture) serve() {
	transfers := map[[2]uint32]*transfer{}
	for {
		ev, err := f.c.WaitForEvent()
		if err != nil || ev == nil {
			return
		}
		switch e := ev.(type) {
		case xproto.ClientMessageEvent:
			if e.Type == f.a.trayOpcode {
				select {
				case f.docked <- struct{}{}:
				default:
				}
			}
		case xproto.SelectionRequestEvent:
			select {
			case f.requests <- struct{}{}:
			default:
			}
			if f.stall.Load() {
				continue
			}
			if f.changeOwner.Load() {
				_ = xproto.SetSelectionOwnerChecked(f.c, 0, f.a.clipboard, 0).Check()
			}
			if !f.incr || (e.Target != f.a.utf8 && e.Target != f.a.targets) {
				sendSelection(f.c, f.a, e, fixtureText)
				continue
			}
			data, kind, format := fixtureText, f.a.utf8, byte(8)
			if e.Target == f.a.targets {
				data, kind, format = make([]byte, 8), f.a.atom, 32
				binary.LittleEndian.PutUint32(data, uint32(f.a.targets))
				binary.LittleEndian.PutUint32(data[4:], uint32(f.a.utf8))
			}
			prop := e.Property
			if prop == 0 {
				prop = e.Target
			}
			if xproto.ChangeWindowAttributesChecked(f.c, e.Requestor, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check() != nil {
				continue
			}
			size := make([]byte, 4)
			binary.LittleEndian.PutUint32(size, uint32(len(data)))
			if xproto.ChangePropertyChecked(f.c, xproto.PropModeReplace, e.Requestor, prop, f.a.incr, 32, 1, size).Check() != nil {
				continue
			}
			transfers[[2]uint32{uint32(e.Requestor), uint32(prop)}] = &transfer{requestor: e.Requestor, property: prop, kind: kind, format: format, data: data}
			reply := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: prop}
			_ = xproto.SendEventChecked(f.c, false, e.Requestor, 0, string(reply.Bytes())).Check()
		case xproto.PropertyNotifyEvent:
			if e.State != xproto.PropertyDelete {
				continue
			}
			id := [2]uint32{uint32(e.Window), uint32(e.Atom)}
			tr := transfers[id]
			if tr == nil {
				continue
			}
			var data []byte
			if tr.step == 0 {
				data = tr.data
				tr.step++
			} else {
				delete(transfers, id)
			}
			_ = xproto.ChangePropertyChecked(f.c, xproto.PropModeReplace, tr.requestor, tr.property, tr.kind, tr.format, uint32(len(data))/(uint32(tr.format)/8), data).Check()
		case xproto.KeyPressEvent:
			if e.State&xproto.ModMaskControl == 0 {
				continue
			}
			if byte(e.Detail) == f.keyboard.copy {
				owner, err := selectionOwner(f.c, f.a.clipboard)
				if err == nil && owner == 0 {
					_ = xproto.SetSelectionOwnerChecked(f.c, f.window, f.a.clipboard, 0).Check()
				}
			}
			if byte(e.Detail) == f.keyboard.paste {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					r, err := readSelection(ctx, os.Getenv("PASTESLOT_X11_TEST_DISPLAY"), f.a.clipboard, f.a.utf8)
					ok := err == nil && bytes.Equal(r.data, []byte("PasteSlot X11 probe"))
					select {
					case f.pasted <- ok:
					default:
					}
				}()
			}
		}
	}
}

func (f *fixture) claim(t *testing.T, selection xproto.Atom) {
	t.Helper()
	if xproto.SetSelectionOwnerChecked(f.c, f.window, selection, 0).Check() != nil {
		t.Fatal("fixture ownership failed")
	}
	owner, err := selectionOwner(f.c, selection)
	if err != nil || owner != f.window {
		t.Fatal("fixture ownership unconfirmed")
	}
}

func (f *fixture) close() {
	for _, selection := range []xproto.Atom{f.a.clipboard, f.a.tray} {
		if owner, err := selectionOwner(f.c, selection); err == nil && owner == f.window {
			_ = xproto.SetSelectionOwnerChecked(f.c, 0, selection, 0).Check()
		}
	}
	f.c.Close()
}

func fakeKey(t *testing.T, c *xgb.Conn, kind byte, key byte) {
	t.Helper()
	if xtest.FakeInputChecked(c, kind, key, 0, 0, 0, 0, 0).Check() != nil {
		t.Fatal("test input failed")
	}
}

func hotkey(t *testing.T, f *fixture, key byte) {
	t.Helper()
	fakeKey(t, f.c, xproto.KeyPress, f.keyboard.control)
	fakeKey(t, f.c, xproto.KeyPress, f.shift)
	fakeKey(t, f.c, xproto.KeyPress, key)
	// Give the probe a chance to acquire the keyboard before modifiers are released.
	time.Sleep(100 * time.Millisecond)
	fakeKey(t, f.c, xproto.KeyRelease, key)
	fakeKey(t, f.c, xproto.KeyRelease, f.shift)
	fakeKey(t, f.c, xproto.KeyRelease, f.keyboard.control)
}

func awaitReport(t *testing.T, reports <-chan string, want string) {
	t.Helper()
	var observed []string
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	for {
		select {
		case msg := <-reports:
			if msg == want {
				return
			}
			observed = append(observed, msg)
		case <-timer.C:
			t.Fatalf("missing probe status %s; observed %v", want, observed)
		}
	}
}

func TestPrivateX11Workflow(t *testing.T) {
	display := privateDisplay(t)
	f := newFixture(t, display, true)
	defer f.close()
	f.claim(t, f.a.tray)
	f.claim(t, f.a.clipboard)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	r, err := readSelection(ctx, display, f.a.clipboard, f.a.utf8)
	cancel()
	if err != nil || !bytes.Equal(r.data, fixtureText) {
		t.Fatal("incremental selection transfer failed")
	}
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	r, err = readSelection(ctx, display, f.a.clipboard, f.a.targets)
	cancel()
	if err != nil || r.kind != f.a.atom || r.format != 32 || len(r.data) != 8 || !SafeTargets([]uint32{binary.LittleEndian.Uint32(r.data), binary.LittleEndian.Uint32(r.data[4:])}, uint32(f.a.targets), uint32(f.a.utf8)) {
		t.Fatal("selection targets unavailable")
	}
	runCtx, stop := context.WithCancel(context.Background())
	reports := make(chan string, 64)
	finished := make(chan error, 1)
	go func() {
		finished <- Run(runCtx, Options{Display: display, AllowTextSnapshot: true, Report: func(s string) { reports <- s }})
	}()
	defer stop()
	awaitReport(t, reports, "Shortcuts registered")
	select {
	case <-f.docked:
	case <-time.After(5 * time.Second):
		t.Fatal("tray docking request missing")
	}
	if err := Run(context.Background(), Options{Display: display}); err == nil {
		t.Fatal("conflicting shortcut accepted")
	}
	hotkey(t, f, f.keyboard.paste)
	awaitReport(t, reports, "Synthetic paste submitted; delivery unconfirmed")
	select {
	case ok := <-f.pasted:
		if !ok {
			t.Fatal("synthetic paste not delivered")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("synthetic paste timed out")
	}
	awaitReport(t, reports, "Clipboard text reoffered while probe runs; original owner cannot be restored")
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	r, err = readSelection(ctx, display, f.a.clipboard, f.a.utf8)
	cancel()
	if err != nil || !bytes.Equal(r.data, fixtureText) {
		t.Fatal("clipboard text was not reoffered")
	}
	// Reclaim the fixture selection before terminating the probe.
	f.claim(t, f.a.clipboard)
	if xproto.SetSelectionOwnerChecked(f.c, 0, f.a.clipboard, 0).Check() != nil {
		t.Fatal("fixture release failed")
	}
	if owner, err := selectionOwner(f.c, f.a.clipboard); err != nil || owner != 0 {
		t.Fatal("fixture selection was not released")
	}
	hotkey(t, f, f.keyboard.copy)
	awaitReport(t, reports, "Fresh selection transfer observed; writer unverified, capture refused")
	stop()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal("probe failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("probe shutdown timed out")
	}
	// Registration must be released after shutdown.
	restart, stopRestart := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(restart, Options{Display: display, Report: func(s string) { reports <- s }}) }()
	awaitReport(t, reports, "Shortcuts registered")
	defer stopRestart()
	root := xproto.Setup(f.c).DefaultScreen(f.c).Root
	click := func(x, y int16) {
		t.Helper()
		if xtest.FakeInputChecked(f.c, xproto.MotionNotify, 0, 0, root, x, y, 0).Check() != nil {
			t.Fatal("test pointer movement failed")
		}
		fakeKey(t, f.c, xproto.ButtonPress, 1)
		fakeKey(t, f.c, xproto.ButtonRelease, 1)
	}
	click(10, 10)
	awaitReport(t, reports, "Tray menu opened")
	fakeKey(t, f.c, xproto.KeyPress, testSymbol(t, f.c, 0xff1b))
	fakeKey(t, f.c, xproto.KeyRelease, testSymbol(t, f.c, 0xff1b))
	awaitReport(t, reports, "Tray menu closed")
	if target, err := focused(f.c); err != nil || target != f.window {
		t.Fatal("tray focus was not restored")
	}
	click(10, 10)
	awaitReport(t, reports, "Tray menu opened")
	click(20, 20)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("tray quit failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tray quit timed out")
	}
}

func TestPrivateX11TransferFailures(t *testing.T) {
	display := privateDisplay(t)
	f := newFixture(t, display, false)
	defer f.close()
	f.claim(t, f.a.clipboard)
	unsupported, err := intern(f.c, "PASTESLOT_UNSUPPORTED_TEST")
	if err != nil {
		t.Fatal("test atom unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_, err = readSelection(ctx, display, f.a.clipboard, unsupported)
	cancel()
	if err == nil {
		t.Fatal("refused target accepted")
	}
	f.stall.Store(true)
	ctx, cancel = context.WithTimeout(context.Background(), 250*time.Millisecond)
	_, err = readSelection(ctx, display, f.a.clipboard, f.a.utf8)
	cancel()
	if err == nil {
		t.Fatal("stalled transfer accepted")
	}
	f.stall.Store(false)
	f.changeOwner.Store(true)
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	_, err = readSelection(ctx, display, f.a.clipboard, f.a.utf8)
	cancel()
	if err == nil {
		t.Fatal("changed owner accepted")
	}
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if _, err = readSelection(ctx, display, f.a.clipboard, f.a.utf8); err == nil {
		t.Fatal("canceled transfer accepted")
	}
}

func TestPrivateX11InputFailures(t *testing.T) {
	display := privateDisplay(t)
	f := newFixture(t, display, false)
	defer f.close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	reports := make(chan string, 64)
	done := make(chan error, 1)
	go func() { done <- Run(ctx, Options{Display: display, Report: func(s string) { reports <- s }}) }()
	awaitReport(t, reports, "Shortcuts registered")
	root := xproto.Setup(f.c).DefaultScreen(f.c).Root
	other, err := xproto.NewWindowId(f.c)
	if err != nil || xproto.CreateWindowChecked(f.c, 0, other, root, 400, 200, 10, 10, 0, xproto.WindowClassInputOnly, 0, 0, nil).Check() != nil ||
		xproto.MapWindowChecked(f.c, other).Check() != nil || !waitMapped(f.c, other) {
		t.Fatal("alternate focus target unavailable")
	}
	defer xproto.DestroyWindow(f.c, other)
	press := func() {
		fakeKey(t, f.c, xproto.KeyPress, f.keyboard.control)
		fakeKey(t, f.c, xproto.KeyPress, f.shift)
		fakeKey(t, f.c, xproto.KeyPress, f.keyboard.paste)
	}
	release := func() {
		fakeKey(t, f.c, xproto.KeyRelease, f.keyboard.paste)
		fakeKey(t, f.c, xproto.KeyRelease, f.shift)
		fakeKey(t, f.c, xproto.KeyRelease, f.keyboard.control)
	}
	press()
	time.Sleep(100 * time.Millisecond)
	if xproto.SetInputFocusChecked(f.c, xproto.InputFocusParent, other, 0).Check() != nil {
		t.Fatal("focus change failed")
	}
	release()
	awaitReport(t, reports, "Focus or keyboard changed; input declined")
	if xproto.SetInputFocusChecked(f.c, xproto.InputFocusParent, f.window, 0).Check() != nil {
		t.Fatal("fixture focus failed")
	}
	press()
	awaitReport(t, reports, "Operation timed out; cleanup requested")
	release()
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("probe shutdown failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("probe shutdown timed out")
	}
}

func TestPrivateX11TrayHostLifecycle(t *testing.T) {
	display := privateDisplay(t)
	f := newFixture(t, display, false)
	defer f.close()
	f.claim(t, f.a.tray)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	reports := make(chan string, 64)
	done := make(chan error, 1)
	go func() { done <- Run(ctx, Options{Display: display, Report: func(s string) { reports <- s }}) }()
	awaitReport(t, reports, "Shortcuts registered")
	waitDock := func() {
		t.Helper()
		select {
		case <-f.docked:
		case <-time.After(5 * time.Second):
			t.Fatal("tray docking timed out")
		}
	}
	waitDock()
	if xproto.SetSelectionOwnerChecked(f.c, 0, f.a.tray, 0).Check() != nil {
		t.Fatal("tray host release failed")
	}
	awaitReport(t, reports, "Tray host unavailable")
	f.claim(t, f.a.tray)
	waitDock()
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("probe shutdown failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("probe shutdown timed out")
	}
}
