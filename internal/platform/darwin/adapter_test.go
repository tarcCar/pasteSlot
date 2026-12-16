package darwin

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"pasteslot/internal/config"
	"pasteslot/internal/platform"
)

type fakeBackend struct {
	calls                               []string
	registered                          map[uint32]chord
	registerErr, unregisterErr, trayErr error
	permission                          Permissions
	frontProcess                        process
	focusOK, postOK                     bool
	layoutOK                            bool
	key                                 uint16
	board                               snapshot
	readErr                             error
	writeErr                            error
	writeCount                          int
	afterPost                           func()
	afterWrite                          func()
	closed                              bool
}

func newFakeAdapter() (*Adapter, *fakeBackend) {
	p := process{pid: 42, launch: 10}
	f := &fakeBackend{registered: map[uint32]chord{}, permission: Permissions{true, true}, frontProcess: p, focusOK: true, postOK: true, layoutOK: true, key: 9, board: snapshot{"original", true, 5}}
	a := &Adapter{ops: f, bindings: map[platform.HotkeyAction]chord{}, hotEvents: make(chan platform.HotkeyEvent, 16), targets: map[platform.TargetToken]process{}}
	return a, f
}
func (f *fakeBackend) register(id, key, mods uint32) error {
	f.calls = append(f.calls, "register")
	if f.registerErr != nil {
		return f.registerErr
	}
	f.registered[id] = chord{key, mods}
	return nil
}
func (f *fakeBackend) unregister(id uint32) error {
	f.calls = append(f.calls, "unregister")
	if f.unregisterErr != nil {
		return f.unregisterErr
	}
	delete(f.registered, id)
	return nil
}
func (f *fakeBackend) startTray(uint32) error {
	f.calls = append(f.calls, "startTray")
	return f.trayErr
}
func (f *fakeBackend) stopTray() error { f.calls = append(f.calls, "stopTray"); return nil }
func (f *fakeBackend) permissions(request bool) Permissions {
	if request {
		f.calls = append(f.calls, "requestPermission")
	} else {
		f.calls = append(f.calls, "permission")
	}
	return f.permission
}
func (f *fakeBackend) front() (process, bool) {
	f.calls = append(f.calls, "front")
	return f.frontProcess, f.frontProcess.pid > 0
}
func (f *fakeBackend) activate(p process) bool {
	f.calls = append(f.calls, "activate")
	if f.focusOK {
		f.frontProcess = p
	}
	return f.focusOK
}
func (f *fakeBackend) readBoard() (snapshot, error) {
	f.calls = append(f.calls, "read")
	return f.board, f.readErr
}
func (f *fakeBackend) writeBoard(expected int64, text string, present bool) (int64, error) {
	f.calls = append(f.calls, "write")
	if expected != f.board.count {
		return -1, errors.New("stale")
	}
	if f.writeErr != nil {
		return -1, f.writeErr
	}
	f.board = snapshot{text, present, expected + 1}
	if f.afterWrite != nil {
		f.afterWrite()
	}
	f.writeCount++
	return expected + 1, nil
}
func (f *fakeBackend) pasteKey() (uint16, bool) {
	f.calls = append(f.calls, "pasteKey")
	return f.key, f.layoutOK
}
func (f *fakeBackend) postPaste(p process, count int64, key uint16) bool {
	f.calls = append(f.calls, "post")
	if !f.postOK || !f.layoutOK || key != f.key || p != f.frontProcess || count != f.board.count {
		return false
	}
	if f.afterPost != nil {
		f.afterPost()
	}
	return true
}

func TestPasteKeyForLayout(t *testing.T) {
	for _, tc := range []struct {
		name  string
		codes map[int]uint16
		key   uint16
		ok    bool
	}{
		{"QWERTY", map[int]uint16{9: 'v'}, 9, true},
		{"Dvorak", map[int]uint16{47: 'v'}, 47, true},
		{"Dvorak QWERTY Command", map[int]uint16{9: 'v'}, 9, true},
		{"no mapping", nil, 0, false},
		{"ambiguous", map[int]uint16{9: 'v', 47: 'V'}, 0, false},
		{"zero key code", map[int]uint16{0: 'v'}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var chars [128]uint16
			for code, char := range tc.codes {
				chars[code] = char
			}
			key, ok := pasteKeyForLayout(chars)
			if key != tc.key || ok != tc.ok {
				t.Fatalf("key=%d ok=%v", key, ok)
			}
		})
	}
}

func TestPasteRejectsUnknownOrChangedLayout(t *testing.T) {
	for _, changed := range []bool{false, true} {
		a, f := newFakeAdapter()
		token, _ := a.Capture(nil)
		if changed {
			f.afterWrite = func() { f.key = 47 }
		} else {
			f.layoutOK = false
		}
		r, err := a.PasteText(nil, token, "private text")
		if err == nil || r.TextDeliveryAmbiguous || f.board.text != "original" {
			t.Fatalf("changed=%v result=%+v error=%v", changed, r, err)
		}
		if !changed && f.writeCount != 0 {
			t.Fatal("unresolved layout mutated clipboard")
		}
		if changed && !r.ClipboardRestored {
			t.Fatal("clipboard not restored")
		}
	}
}
func (f *fakeBackend) close() { f.calls = append(f.calls, "close"); f.closed = true }

func shortcut(key string) config.Shortcut {
	return config.Shortcut{Key: key, Modifiers: []config.Modifier{config.ModifierControl, config.ModifierShift}}
}
func TestMapChord(t *testing.T) {
	for _, tt := range []struct {
		key     string
		keyCode uint32
		valid   bool
	}{
		{"V", 9, true}, {"c", 8, true}, {"0", 29, true}, {"F20", 90, true}, {"PageUp", 116, true}, {"F24", 0, false}, {"", 0, false}, {"☃", 0, false},
	} {
		got, ok := mapChord(shortcut(tt.key))
		if ok != tt.valid || ok && (got.key != tt.keyCode || got.modifiers != (1<<12|1<<9)) {
			t.Errorf("%q: %+v %v", tt.key, got, ok)
		}
	}
	for _, mods := range [][]config.Modifier{nil, {config.ModifierControl, config.ModifierControl}, {config.Modifier("unknown")}} {
		if _, ok := mapChord(config.Shortcut{Key: "V", Modifiers: mods}); ok {
			t.Error("invalid modifiers accepted")
		}
	}
}
func TestRegistrationAndLifecycle(t *testing.T) {
	a, f := newFakeAdapter()
	h := a.Hotkeys()
	paste := platform.ShortcutBinding{Action: platform.HotkeyPaste, Shortcut: shortcut("V")}
	if err := h.Register(nil, paste); err != nil {
		t.Fatal(err)
	}
	if err := h.Register(nil, paste); err != nil || len(f.calls) != 1 {
		t.Fatal("registration was not idempotent")
	}
	if err := h.Register(nil, platform.ShortcutBinding{Action: platform.HotkeySave, Shortcut: shortcut("V")}); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("collision: %v", err)
	}
	f.registerErr = failure(platform.CapabilityHotkeys, "register", platform.FailureConflict)
	paste.Shortcut = shortcut("X")
	if err := h.Register(nil, paste); !errors.Is(err, platform.ErrConflict) {
		t.Fatal(err)
	}
	old, _ := mapChord(shortcut("V"))
	if a.bindings[platform.HotkeyPaste] != old || f.registered[1] != old {
		t.Fatal("failed replacement changed prior registration")
	}
	f.registerErr = nil
	if err := h.Register(nil, paste); err != nil {
		t.Fatal(err)
	}
	a.hotEvent(1, process{42, 10})
	e := <-h.Events()
	if e.Action != platform.HotkeyPaste || e.Target == "" {
		t.Fatal("missing target")
	}
	f.unregisterErr = failure(platform.CapabilityHotkeys, "unregister", platform.FailureFailed)
	if err := h.Close(); !errors.Is(err, platform.ErrFailed) {
		t.Fatal(err)
	}
	a.hotEvent(1, process{42, 10}) // Late callback must not send on a closed channel.
	if _, ok := <-h.Events(); ok {
		t.Fatal("events not closed")
	}
	if err := a.Close(); err != nil || !f.closed {
		t.Fatal("close failed")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
}
func TestTrayAndPermissionReporting(t *testing.T) {
	a, f := newFakeAdapter()
	tr := a.Tray()
	if _, err := tr.Start(nil, []platform.TrayAction{platform.TrayToggleStartup}); !errors.Is(err, platform.ErrUnsupported) {
		t.Fatal(err)
	}
	ch, err := tr.Start(nil, []platform.TrayAction{platform.TrayOpenSettings, platform.TrayQuit})
	if err != nil {
		t.Fatal(err)
	}
	a.trayEvent(8)
	if e := <-ch; e.Action != platform.TrayQuit {
		t.Fatal("wrong tray event")
	}
	if _, err := tr.Start(nil, []platform.TrayAction{platform.TrayQuit}); !errors.Is(err, platform.ErrConflict) {
		t.Fatal(err)
	}
	f.permission = Permissions{AccessibilityTrusted: true}
	p, err := a.PermissionState(nil)
	if err != nil || p != f.permission {
		t.Fatal("incorrect permissions")
	}
	if _, err = a.RequestPermissions(nil); err != nil {
		t.Fatal(err)
	}
	if f.calls[len(f.calls)-1] != "requestPermission" {
		t.Fatal("request not explicit")
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	a.trayEvent(8)
	if _, ok := <-ch; ok {
		t.Fatal("tray stream not closed")
	}
	_ = a.Close()
}
func TestCaptureFailsBeforeAnyClipboardOrInputAccess(t *testing.T) {
	a, f := newFakeAdapter()
	for _, allow := range []bool{false, true} {
		r, err := a.CaptureSelectedText(nil, "target", platform.CaptureOptions{AllowClipboardReplacement: allow})
		if !errors.Is(err, platform.ErrUnsupported) || r != (platform.CaptureResult{}) {
			t.Fatal("capture was not closed")
		}
	}
	if len(f.calls) != 0 {
		t.Fatal("capture accessed native operations")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.CaptureSelectedText(ctx, "", platform.CaptureOptions{}); !errors.Is(err, platform.ErrCancelled) {
		t.Fatal(err)
	}
}
func TestTargetRegistryAndCancellation(t *testing.T) {
	a, _ := newFakeAdapter()
	first := a.remember(process{1, 1})
	for i := 0; i < 64; i++ {
		a.remember(process{int32(i + 2), 2})
	}
	if _, ok := a.resolve(first); ok {
		t.Fatal("old target was not evicted")
	}
	if a.remember(process{}) != "" {
		t.Fatal("invalid target accepted")
	}
	if err := a.Restore(nil, first); !errors.Is(err, platform.ErrStale) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.Capture(ctx); !errors.Is(err, platform.ErrCancelled) {
		t.Fatal(err)
	}
	_ = a.Close()
}
func TestPastePreflightAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*fakeBackend)
		want   error
		writes int
	}{
		{"permission", func(f *fakeBackend) { f.permission.InputPostingAllowed = false }, platform.ErrPermissionRequired, 0},
		{"snapshot", func(f *fakeBackend) { f.readErr = errors.New("secret") }, platform.ErrClipboardNotPreservable, 0},
		{"activation", func(f *fakeBackend) { f.focusOK = false }, platform.ErrFailed, 0},
		{"write", func(f *fakeBackend) { f.writeErr = errors.New("secret") }, platform.ErrFailed, 0},
		{"post", func(f *fakeBackend) { f.postOK = false }, platform.ErrFailed, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, f := newFakeAdapter()
			token, _ := a.Capture(nil)
			tc.setup(f)
			r, err := a.PasteText(nil, token, "private text")
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "private text") || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unexpected error: %v", err)
			}
			if r.TextDeliveryAmbiguous || r.TextDelivered || f.writeCount != tc.writes {
				t.Fatalf("unexpected result: %+v writes=%d", r, f.writeCount)
			}
		})
	}
}
func TestPasteReportsAmbiguityAndDoesNotOverwriteNewerClipboard(t *testing.T) {
	a, f := newFakeAdapter()
	token, _ := a.Capture(nil)
	f.afterPost = func() { f.board = snapshot{"newer", true, 99} }
	r, err := a.PasteText(nil, token, "private text")
	if err == nil || !r.TextDeliveryAmbiguous || r.TextDelivered || r.ClipboardRestored || f.board.text != "newer" {
		t.Fatalf("result=%+v error=%v", r, err)
	}
}
func TestPasteRestoresOwnedClipboard(t *testing.T) {
	a, f := newFakeAdapter()
	token, _ := a.Capture(nil)
	r, err := a.PasteText(nil, token, "private text")
	if err != nil || !r.TextDeliveryAmbiguous || r.TextDelivered || !r.ClipboardRestored || f.board.text != "original" {
		t.Fatalf("result=%+v error=%v", r, err)
	}
}
func TestCancellationAfterWriteRestores(t *testing.T) {
	a, f := newFakeAdapter()
	token, _ := a.Capture(nil)
	ctx, cancel := context.WithCancel(context.Background())
	f.afterWrite = cancel
	r, err := a.PasteText(ctx, token, "private text")
	if !errors.Is(err, platform.ErrCancelled) || !r.ClipboardRestored || r.TextDeliveryAmbiguous || f.board.text != "original" {
		t.Fatalf("result=%+v error=%v", r, err)
	}
}

func TestCancellationAfterPostingKeepsPasteboardForGracePeriod(t *testing.T) {
	a, f := newFakeAdapter()
	token, _ := a.Capture(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var posted, restored time.Time
	f.afterPost = func() {
		posted = time.Now()
		cancel()
	}
	f.afterWrite = func() {
		if !posted.IsZero() {
			restored = time.Now()
		}
	}
	r, err := a.PasteText(ctx, token, "private text")
	if !errors.Is(err, platform.ErrCancelled) || !r.TextDeliveryAmbiguous || !r.ClipboardRestored || f.board.text != "original" {
		t.Fatalf("result=%+v error=%v", r, err)
	}
	if posted.IsZero() || restored.IsZero() || restored.Sub(posted) < 200*time.Millisecond {
		t.Fatal("clipboard restored before the paste grace period")
	}
}

func TestFocusChangeAfterWritePreventsPosting(t *testing.T) {
	a, f := newFakeAdapter()
	token, _ := a.Capture(nil)
	f.afterWrite = func() { f.frontProcess = process{pid: 77, launch: 20} }
	r, err := a.PasteText(nil, token, "private text")
	if !errors.Is(err, platform.ErrStale) || !r.ClipboardRestored || r.TextDeliveryAmbiguous || f.board.text != "original" {
		t.Fatalf("result=%+v error=%v", r, err)
	}
	for _, call := range f.calls {
		if call == "post" {
			t.Fatal("posted to changed foreground")
		}
	}
}

func TestConcurrentClipboardChangeBeforePostingIsPreserved(t *testing.T) {
	a, f := newFakeAdapter()
	token, _ := a.Capture(nil)
	f.afterWrite = func() { f.board = snapshot{"newer", true, 90} }
	r, err := a.PasteText(nil, token, "private text")
	if err == nil || r.ClipboardRestored || r.TextDeliveryAmbiguous || f.board.text != "newer" {
		t.Fatalf("result=%+v error=%v", r, err)
	}
}
