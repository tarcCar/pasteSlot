//go:build linux

package linux

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"pasteslot/internal/config"
	"pasteslot/internal/platform"
)

// Only connect to an authenticated, local Xvfb launched by the private lab
// script. Tests never send input to the user's desktop.
func privateConn(t *testing.T) *xgb.Conn {
	t.Helper()
	display := os.Getenv("PASTESLOT_X11_TEST_DISPLAY")
	if display == "" {
		t.Skip("requires the private X11 lab")
	}
	if display != os.Getenv("DISPLAY") || os.Getenv("PASTESLOT_X11_PRIVATE_TEST") != "1" || !strings.HasPrefix(display, ":") {
		t.Fatal("private display required")
	}
	n, err := strconv.Atoi(strings.TrimPrefix(display, ":"))
	if err != nil || n <= 0 {
		t.Fatal("invalid private display")
	}
	lock, err := os.ReadFile("/tmp/.X" + strconv.Itoa(n) + "-lock")
	if err != nil {
		t.Fatal("private server lock unavailable")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(lock)))
	if err != nil || pid <= 1 {
		t.Fatal("invalid private server")
	}
	args, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		t.Fatal("private server identity unavailable")
	}
	argv := strings.Split(string(args), "\x00")
	auth := os.Getenv("XAUTHORITY")
	if len(argv) < 2 || argv[0] != "Xvfb" && !strings.HasSuffix(argv[0], "/Xvfb") || auth == "" {
		t.Fatal("private Xvfb required")
	}
	info, err := os.Stat(auth)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("private authority required")
	}
	var authOK, local bool
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-ac" || argv[i] == "-listen" && argv[i+1] == "tcp" {
			t.Fatal("unsafe X server")
		}
		if argv[i] == "-auth" {
			other, err := os.Stat(argv[i+1])
			authOK = err == nil && os.SameFile(info, other)
		}
		if argv[i] == "-nolisten" && argv[i+1] == "tcp" {
			local = true
		}
	}
	if !authOK || !local {
		t.Fatal("authenticated local Xvfb required")
	}
	// WSL can expose only the abstract socket. Use the private cookie from
	// xauth without printing it or adding it to command arguments.
	raw, err := exec.Command("xauth", "-f", auth, "list", display).Output()
	if err != nil {
		t.Fatal("private authority unavailable")
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 || fields[len(fields)-2] != "MIT-MAGIC-COOKIE-1" {
		t.Fatal("private cookie unavailable")
	}
	conn, err := net.DialTimeout("unix", "@/tmp/.X11-unix/X"+strconv.Itoa(n), time.Second)
	if err != nil {
		c, err := xgb.NewConnDisplay(display)
		if err != nil {
			t.Fatal("private X connection failed")
		}
		return c
	}
	c, err := xgb.NewConnNetWithCookieHex(conn, fields[len(fields)-1])
	if err != nil {
		conn.Close()
		t.Fatal("private X authentication failed")
	}
	return c
}

type testClient struct {
	c                                 *xgb.Conn
	w                                 xproto.Window
	a                                 atoms
	k                                 keyboard
	pasted                            chan []byte
	extra, stall, change, incr, steal atomic.Bool
	holdRequests                      atomic.Bool
	held                              chan xproto.SelectionRequestEvent
	deletes                           chan xproto.PropertyNotifyEvent
	text                              atomic.Value
	delayPaste                        atomic.Int64
	pressed                           chan struct{}
	done                              chan struct{}
}

func newClient(t *testing.T) *testClient {
	t.Helper()
	c := privateConn(t)
	a, ok := makeAtoms(c)
	if !ok {
		c.Close()
		t.Fatal("atoms unavailable")
	}
	k, ok := readKeyboard(c)
	if !ok {
		c.Close()
		t.Fatal("keyboard unavailable")
	}
	w, err := xproto.NewWindowId(c)
	screen := xproto.Setup(c).DefaultScreen(c)
	if err != nil || xproto.CreateWindowChecked(c, screen.RootDepth, w, screen.Root, 100, 100, 100, 100, 0, xproto.WindowClassInputOutput, screen.RootVisual,
		xproto.CwEventMask, []uint32{xproto.EventMaskKeyPress | xproto.EventMaskKeyRelease | xproto.EventMaskPropertyChange | xproto.EventMaskStructureNotify}).Check() != nil ||
		xproto.MapWindowChecked(c, w).Check() != nil || xproto.SetInputFocusChecked(c, xproto.InputFocusParent, w, 0).Check() != nil || xtest.Init(c) != nil {
		c.Close()
		t.Fatal("private fixture window unavailable")
	}
	f := &testClient{c: c, w: w, a: a, k: k, pasted: make(chan []byte, 8), done: make(chan struct{})}
	f.pressed = make(chan struct{}, 8)
	f.held = make(chan xproto.SelectionRequestEvent, 16)
	f.deletes = make(chan xproto.PropertyNotifyEvent, 32)
	f.text.Store("synthetic previous")
	go f.run()
	return f
}
func (f *testClient) close() { f.c.Close(); <-f.done }
func (f *testClient) run() {
	defer close(f.done)
	type transfer struct {
		kind   xproto.Atom
		format byte
		data   []byte
		sent   bool
	}
	transfers := make(map[[2]uint32]*transfer)
	for {
		ev, err := f.c.WaitForEvent()
		if err != nil || ev == nil {
			return
		}
		switch e := ev.(type) {
		case xproto.KeyPressEvent:
			v, ok := resolve(f.k.first, f.k.width, f.k.symbols, 'v')
			if ok && e.Detail == xproto.Keycode(v) && e.State&xproto.ModMaskControl != 0 && e.State&xproto.ModMaskShift == 0 {
				if f.steal.Load() {
					_ = xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check()
				} else {
					select {
					case f.pressed <- struct{}{}:
					default:
					}
					if delay := time.Duration(f.delayPaste.Load()); delay > 0 {
						go func() {
							time.Sleep(delay)
							_ = xproto.ConvertSelectionChecked(f.c, f.w, f.a.clipboard, f.a.utf8, f.a.property, 0).Check()
						}()
					} else {
						_ = xproto.ConvertSelectionChecked(f.c, f.w, f.a.clipboard, f.a.utf8, f.a.property, 0).Check()
					}
				}
			}
		case xproto.SelectionNotifyEvent:
			if e.Requestor == f.w && e.Property == f.a.property {
				v, ok := readProperty(f.c, f.w, f.a.property, true)
				if ok {
					select {
					case f.pasted <- v.data:
					default:
					}
				}
			}
		case xproto.PropertyNotifyEvent:
			if e.State == xproto.PropertyDelete {
				select {
				case f.deletes <- e:
				default:
				}
			}
			if e.State != xproto.PropertyDelete {
				continue
			}
			id := [2]uint32{uint32(e.Window), uint32(e.Atom)}
			tr := transfers[id]
			if tr == nil {
				continue
			}
			var data []byte
			if !tr.sent {
				data = tr.data
				tr.sent = true
			} else {
				delete(transfers, id)
			}
			_ = xproto.ChangePropertyChecked(f.c, xproto.PropModeReplace, e.Window, e.Atom, tr.kind, tr.format, uint32(len(data))/(uint32(tr.format)/8), data).Check()
		case xproto.SelectionRequestEvent:
			if f.holdRequests.Load() && e.Selection == f.a.clipboard && e.Owner == f.w {
				select {
				case f.held <- e:
				default:
				}
				continue
			}
			if e.Selection != f.a.clipboard || e.Owner != f.w || f.stall.Load() {
				continue
			}
			if f.change.Load() {
				_ = xproto.SetSelectionOwnerChecked(f.c, 0, f.a.clipboard, 0).Check()
			}
			prop := e.Property
			if prop == 0 {
				prop = e.Target
			}
			var err error
			var data []byte
			var kind xproto.Atom
			var format byte
			switch e.Target {
			case f.a.targets:
				n := 2
				if f.extra.Load() {
					n = 3
				}
				data = make([]byte, n*4)
				binary.LittleEndian.PutUint32(data, uint32(f.a.targets))
				binary.LittleEndian.PutUint32(data[4:], uint32(f.a.utf8))
				if n == 3 {
					binary.LittleEndian.PutUint32(data[8:], uint32(xproto.AtomString))
				}
				kind, format = f.a.atom, 32
			case f.a.utf8:
				data = []byte(f.text.Load().(string))
				kind, format = f.a.utf8, 8
			default:
				err = platform.ErrUnsupported
			}
			if err == nil && f.incr.Load() {
				mask := []uint32{xproto.EventMaskPropertyChange}
				err = xproto.ChangeWindowAttributesChecked(f.c, e.Requestor, xproto.CwEventMask, mask).Check()
				if err == nil {
					size := make([]byte, 4)
					binary.LittleEndian.PutUint32(size, uint32(len(data)))
					err = xproto.ChangePropertyChecked(f.c, xproto.PropModeReplace, e.Requestor, prop, f.a.incr, 32, 1, size).Check()
					if err == nil {
						transfers[[2]uint32{uint32(e.Requestor), uint32(prop)}] = &transfer{kind: kind, format: format, data: data}
					}
				}
			} else if err == nil {
				err = xproto.ChangePropertyChecked(f.c, xproto.PropModeReplace, e.Requestor, prop, kind, format, uint32(len(data))/(uint32(format)/8), data).Check()
			}
			if err != nil {
				prop = 0
			}
			reply := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: prop}
			_ = xproto.SendEventChecked(f.c, false, e.Requestor, 0, string(reply.Bytes())).Check()
		}
	}
}
func (f *testClient) key(t *testing.T, typ, code byte) {
	t.Helper()
	if xtest.FakeInputChecked(f.c, typ, code, 0, 0, 0, 0, 0).Check() != nil {
		t.Fatal("private input failed")
	}
}
func (f *testClient) symbol(t *testing.T, sym uint32) byte {
	t.Helper()
	code, ok := resolve(f.k.first, f.k.width, f.k.symbols, sym)
	if !ok {
		t.Fatal("test key unavailable")
	}
	return code
}
func registerPaste(t *testing.T, p *Adapter) {
	t.Helper()
	if err := p.Hotkeys().Register(context.Background(), platform.ShortcutBinding{Action: platform.HotkeyPaste, Shortcut: config.Defaults().Shortcuts.Paste}); err != nil {
		t.Fatal(err)
	}
}
func TestPrivateAdapterHotkeyAndPaste(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	registerPaste(t, p)
	other, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	binding := platform.ShortcutBinding{Action: platform.HotkeyPaste, Shortcut: config.Defaults().Shortcuts.Paste}
	if err := other.Hotkeys().Register(context.Background(), binding); err == nil {
		t.Fatal("conflicting grab accepted")
	}
	ctrl, shift, v := f.symbol(t, 0xffe3), f.symbol(t, 0xffe1), f.symbol(t, 'v')
	f.key(t, xproto.KeyPress, ctrl)
	f.key(t, xproto.KeyPress, shift)
	f.key(t, xproto.KeyPress, v)
	var event platform.HotkeyEvent
	select {
	case event = <-p.Hotkeys().Events():
	case <-time.After(5 * time.Second):
		t.Fatal("hotkey not received")
	}
	if event.Action != platform.HotkeyPaste || event.Target == "" {
		t.Fatal("invalid hotkey event")
	}
	done := make(chan struct {
		r   platform.PasteResult
		err error
	}, 1)
	go func() {
		r, err := p.PasteText(context.Background(), event.Target, "synthetic new")
		done <- struct {
			r   platform.PasteResult
			err error
		}{r, err}
	}()
	f.key(t, xproto.KeyRelease, v)
	select {
	case <-done:
		t.Fatal("paste completed with held modifiers")
	case <-time.After(50 * time.Millisecond):
	}
	owner, err := selectionOwner(f.c, f.a.clipboard)
	if err != nil || owner != 0 {
		t.Fatal("clipboard changed before key release")
	}
	f.key(t, xproto.KeyRelease, shift)
	f.key(t, xproto.KeyRelease, ctrl)
	select {
	case result := <-done:
		if result.err != nil || !result.r.TextDeliveryAmbiguous || result.r.TextDelivered || !result.r.ClipboardRestored {
			t.Fatal("incorrect paste result", result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("paste timed out")
	}
	select {
	case data := <-f.pasted:
		if !bytes.Equal(data, []byte("synthetic new")) {
			t.Fatal("incorrect paste")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fixture did not receive paste")
	}
	if err := p.Hotkeys().Close(); err != nil {
		t.Fatal(err)
	}
	if err := other.Hotkeys().Register(context.Background(), binding); err != nil {
		t.Fatal("grab not released", err)
	}
}
func TestPrivateAdapterClipboardAndFocusFailures(t *testing.T) {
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
	for _, consent := range []bool{false, true} {
		r, err := p.CaptureSelectedText(context.Background(), token, platform.CaptureOptions{AllowClipboardReplacement: consent})
		if err != platform.ErrUnsupported && !isFailure(err, platform.ErrUnsupported) || r.Text != "" || r.ClipboardMayHaveChanged {
			t.Fatal("capture did not fail closed")
		}
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("fixture ownership failed")
	}
	f.extra.Store(true)
	_, err = p.PasteText(context.Background(), token, "synthetic")
	if !isFailure(err, platform.ErrClipboardNotPreservable) {
		t.Fatal("unsupported format accepted", err)
	}
	if owner, _ := selectionOwner(f.c, f.a.clipboard); owner != f.w {
		t.Fatal("clipboard changed on refusal")
	}
	f.extra.Store(false)
	// Snapshot and reoffer supported text without claiming to restore its owner.
	r, err := p.PasteText(context.Background(), token, "synthetic new")
	if !isFailure(err, platform.ErrFailed) || r.ClipboardRestored || !r.TextDeliveryAmbiguous {
		t.Fatal("external text snapshot result incorrect", err)
	}
	select {
	case <-f.pasted:
	case <-time.After(2 * time.Second):
		t.Fatal("paste transfer missing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	v, ok := p.readSelection(ctx, f.a.clipboard, f.a.utf8)
	cancel()
	if !ok || !bytes.Equal(v.data, []byte("synthetic previous")) {
		t.Fatal("reoffered text unavailable")
	}
	// A different focus must never receive input.
	screen := xproto.Setup(f.c).DefaultScreen(f.c)
	w, err := xproto.NewWindowId(f.c)
	if err != nil || xproto.CreateWindowChecked(f.c, screen.RootDepth, w, screen.Root, 250, 100, 100, 100, 0, xproto.WindowClassInputOutput, screen.RootVisual, 0, nil).Check() != nil ||
		xproto.MapWindowChecked(f.c, w).Check() != nil || xproto.SetInputFocusChecked(f.c, xproto.InputFocusParent, w, 0).Check() != nil {
		t.Fatal("alternate focus unavailable")
	}
	defer xproto.DestroyWindow(f.c, w)
	_, err = p.PasteText(context.Background(), token, "synthetic")
	if !isFailure(err, platform.ErrStale) {
		t.Fatal("changed focus accepted", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.PasteText(cancelled, token, "synthetic")
	if !isFailure(err, platform.ErrCancelled) {
		t.Fatal("cancel not surfaced", err)
	}
}
func isFailure(err, kind error) bool {
	for err != nil {
		if err == kind {
			return true
		}
		if f, ok := err.(*platform.Failure); ok {
			return f.Is(kind)
		}
		return false
	}
	return false
}
