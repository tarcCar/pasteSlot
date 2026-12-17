//go:build linux

package linux

import (
	"context"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"

	"pasteslot/internal/config"
	"pasteslot/internal/platform"
)

func TestPrivateAdapterGrabRollbackAndTokenExpiry(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	binding := platform.ShortcutBinding{Action: platform.HotkeyPaste, Shortcut: config.Defaults().Shortcuts.Paste}
	ch, ok := f.k.chord(binding.Shortcut)
	if !ok {
		t.Fatal("fixture chord unavailable")
	}
	variants := lockVariants(ch.mask, f.k.locks)
	if len(variants) < 2 {
		t.Fatal("fixture lock variants unavailable")
	}
	last := variants[len(variants)-1]
	if xproto.GrabKeyChecked(f.c, false, p.root, last, xproto.Keycode(ch.key), xproto.GrabModeAsync, xproto.GrabModeAsync).Check() != nil {
		t.Fatal("fixture grab failed")
	}
	if err := p.Hotkeys().Register(context.Background(), binding); !isFailure(err, platform.ErrConflict) {
		t.Fatal("partial conflict accepted")
	}
	// The first variants must have been released after the last one failed.
	if xproto.GrabKeyChecked(f.c, false, p.root, variants[0], xproto.Keycode(ch.key), xproto.GrabModeAsync, xproto.GrabModeAsync).Check() != nil {
		t.Fatal("partial grab leaked")
	}
	for _, mask := range variants {
		_ = xproto.UngrabKeyChecked(f.c, xproto.Keycode(ch.key), p.root, mask).Check()
	}
	if err := p.Hotkeys().Register(context.Background(), binding); err != nil {
		t.Fatal(err)
	}
	var first platform.TargetToken
	for i := 0; i < 65; i++ {
		token, err := p.Capture(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = token
		}
	}
	if err := p.Restore(context.Background(), first); !isFailure(err, platform.ErrStale) {
		t.Fatal("expired target accepted")
	}
}
func TestPrivateAdapterConfiguredShortcut(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	binding := platform.ShortcutBinding{Action: platform.HotkeySave, Shortcut: config.Shortcut{Key: "F12", Modifiers: []config.Modifier{config.ModifierAlt}}}
	if err := p.Hotkeys().Register(context.Background(), binding); err != nil {
		t.Fatal(err)
	}
	alt, key := f.symbol(t, 0xffe9), f.symbol(t, 0xffc9)
	f.key(t, xproto.KeyPress, alt)
	f.key(t, xproto.KeyPress, key)
	select {
	case e := <-p.Hotkeys().Events():
		if e.Action != platform.HotkeySave || e.Target == "" {
			t.Fatal("incorrect configured event")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("configured shortcut not received")
	}
	f.key(t, xproto.KeyRelease, key)
	f.key(t, xproto.KeyRelease, alt)
}

func TestPrivateAdapterConnection(t *testing.T) {
	c := privateConn(t)
	c.Close()
	p, err := New()
	if err != nil {
		t.Fatal("local connection failed", err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}
