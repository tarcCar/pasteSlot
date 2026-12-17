//go:build linux

package linuxx11probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func windowProperty(c *xgb.Conn, w xproto.Window, a xproto.Atom) (uint32, bool) {
	r, err := xproto.GetProperty(c, false, w, a, xproto.GetPropertyTypeAny, 0, 1).Reply()
	if err != nil || r == nil || r.Format != 32 || len(r.Value) != 4 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(r.Value), true
}

func descendant(c *xgb.Conn, w, ancestor xproto.Window) bool {
	for i := 0; i < 32 && w > 1; i++ {
		if w == ancestor {
			return true
		}
		tree, err := xproto.QueryTree(c, w).Reply()
		if err != nil || tree == nil || tree.Parent == w {
			return false
		}
		w = tree.Parent
	}
	return false
}

func requestEditorActivation(c *xgb.Conn, root xproto.Window, active, process, clients xproto.Atom, pid int, requested map[xproto.Window]bool) {
	r, err := xproto.GetProperty(c, false, root, clients, xproto.GetPropertyTypeAny, 0, 4096).Reply()
	if err != nil || r == nil || r.Format != 32 || len(r.Value)%4 != 0 {
		return
	}
	for i := 0; i < len(r.Value); i += 4 {
		w := xproto.Window(binary.LittleEndian.Uint32(r.Value[i : i+4]))
		owner, ok := windowProperty(c, w, process)
		if !ok || int(owner) != pid || requested[w] {
			continue
		}
		// Ask the window manager to activate the test editor. Some managers
		// suppress focus for applications launched without an activation token.
		msg := xproto.ClientMessageEvent{Format: 32, Window: w, Type: active,
			Data: xproto.ClientMessageDataUnionData32New([]uint32{2, xproto.TimeCurrentTime, 0, 0, 0})}
		if xproto.SendEventChecked(c, false, root, xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify, string(msg.Bytes())).Check() == nil {
			requested[w] = true
		}
	}
}

// These bounded waits observe window-manager startup, never the clipboard.
func waitWindow(t *testing.T, c *xgb.Conn, root xproto.Window, pid int) xproto.Window {
	t.Helper()
	active, err := intern(c, "_NET_ACTIVE_WINDOW")
	if err != nil {
		t.Fatal("active window atom unavailable")
	}
	process, err := intern(c, "_NET_WM_PID")
	if err != nil {
		t.Fatal("window process atom unavailable")
	}
	clients, err := intern(c, "_NET_CLIENT_LIST")
	if err != nil {
		t.Fatal("window list atom unavailable")
	}
	requested := make(map[xproto.Window]bool)
	deadline := time.Now().Add(15 * time.Second)
	var lastActive, lastPID, lastFocus uint32
	for time.Now().Before(deadline) {
		id, ok := windowProperty(c, root, active)
		lastActive = id
		if ok && id > 1 {
			owner, ok := windowProperty(c, xproto.Window(id), process)
			focus, err := focused(c)
			lastPID, lastFocus = owner, uint32(focus)
			if ok && int(owner) == pid && err == nil && descendant(c, focus, xproto.Window(id)) {
				return xproto.Window(id)
			}
		}
		requestEditorActivation(c, root, active, process, clients, pid, requested)
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("editor did not become active (expected pid %d, active window %d, pid %d, focus %d)", pid, lastActive, lastPID, lastFocus)
	return 0
}

func waitEmbedded(t *testing.T, c *xgb.Conn, root xproto.Window) {
	t.Helper()
	name, err := intern(c, "WM_NAME")
	if err != nil {
		t.Fatal("window name atom unavailable")
	}
	var find func(xproto.Window, int) bool
	find = func(w xproto.Window, depth int) bool {
		if depth > 12 {
			return false
		}
		tree, err := xproto.QueryTree(c, w).Reply()
		if err != nil || tree == nil {
			return false
		}
		for _, child := range tree.Children {
			r, err := xproto.GetProperty(c, false, child, name, xproto.GetPropertyTypeAny, 0, 16).Reply()
			if err == nil && r != nil && bytes.Equal(r.Value, []byte("PasteSlot X11 probe")) && w != root {
				return true
			}
			if find(child, depth+1) {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if find(root, 0) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("Xfce tray did not embed the probe icon")
}

func TestPrivateXfceDesktop(t *testing.T) {
	if os.Getenv("PASTESLOT_X11_DESKTOP") != "xfce" {
		t.Skip("requires the private Xfce session")
	}
	testPrivateDesktop(t)
}

func TestPrivatePlasmaDesktop(t *testing.T) {
	if os.Getenv("PASTESLOT_X11_DESKTOP") != "plasma" {
		t.Skip("requires the private Plasma session")
	}
	testPrivateDesktop(t)
}

func testPrivateDesktop(t *testing.T) {
	display := privateDisplay(t)
	f := newFixture(t, display, false)
	defer f.close()
	deadline := time.Now().Add(15 * time.Second)
	trayAvailable := false
	for {
		host, err := selectionOwner(f.c, f.a.tray)
		if err == nil && host != 0 {
			trayAvailable = true
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !trayAvailable && os.Getenv("PASTESLOT_X11_DESKTOP") == "xfce" {
		t.Fatal("Xfce XEmbed tray host unavailable")
	}
	t.Logf("XEmbed tray host available: %t", trayAvailable)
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
	root := xproto.Setup(f.c).DefaultScreen(f.c).Root
	waitWindow(t, f.c, root, editor.Process.Pid)
	runCtx, stop := context.WithCancel(context.Background())
	reports := make(chan string, 64)
	done := make(chan error, 1)
	go func() { done <- Run(runCtx, Options{Display: display, Report: func(s string) { reports <- s }}) }()
	defer stop()
	awaitReport(t, reports, "Shortcuts registered")
	if trayAvailable {
		waitEmbedded(t, f.c, root)
	}
	waitWindow(t, f.c, root, editor.Process.Pid)
	hotkey(t, f, f.keyboard.paste)
	awaitReport(t, reports, "Synthetic paste submitted; delivery unconfirmed")
	awaitReport(t, reports, "Clipboard released after paste")
	waitWindow(t, f.c, root, editor.Process.Pid)
	if !sendChord(f.c, f.keyboard, testSymbol(t, f.c, 'a')) || !sendChord(f.c, f.keyboard, f.keyboard.copy) {
		t.Fatal("editor verification input failed")
	}
	// Allow the editor to process its explicit copy before requesting the selection.
	time.Sleep(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	r, err := readSelection(ctx, display, f.a.clipboard, f.a.utf8)
	cancel()
	if err != nil || !bytes.Equal(r.data, []byte("PasteSlot X11 probe")) {
		t.Fatal("editor paste delivery unconfirmed")
	}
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
