//go:build linux

package linux

import (
	"encoding/binary"
	"testing"

	"pasteslot/internal/config"
	"pasteslot/internal/platform"
)

func TestKeyboardPolicy(t *testing.T) {
	k := keyboard{first: 8, width: 2, symbols: []uint32{'v', 'V', 'c', 'C', 'v', 'V'},
		modMasks: map[config.Modifier]uint16{config.ModifierControl: 4, config.ModifierShift: 1, config.ModifierAlt: 8}, locks: 16}
	if _, ok := resolve(k.first, k.width, k.symbols, 'v'); ok {
		t.Fatal("ambiguous mapping accepted")
	}
	k.symbols = k.symbols[:4]
	ch, ok := k.chord(config.Shortcut{Key: "V", Modifiers: []config.Modifier{config.ModifierControl, config.ModifierShift}})
	if !ok || ch != (chord{8, 5}) {
		t.Fatal("configured chord not resolved")
	}
	if _, ok := k.chord(config.Shortcut{Key: "V", Modifiers: []config.Modifier{config.ModifierControl, config.ModifierControl}}); ok {
		t.Fatal("duplicate modifier accepted")
	}
	k.modMasks[config.ModifierAlt] = 16
	if _, ok := k.chord(config.Shortcut{Key: "V", Modifiers: []config.Modifier{config.ModifierAlt}}); ok {
		t.Fatal("lock modifier accepted")
	}
	if v := lockVariants(5, 16|32); len(v) != 4 || v[0] != 5 || v[3] != 53 {
		t.Fatal("incorrect lock variants")
	}
	var keys [32]byte
	if !keysReleased(keys[:], []byte{8, 24}) {
		t.Fatal("released keys rejected")
	}
	keys[3] = 1
	if keysReleased(keys[:], []byte{24}) || keysReleased(nil, []byte{24}) {
		t.Fatal("held or invalid bitmap accepted")
	}
	for _, name := range []string{"F1", "F24", "ENTER", "1", "V"} {
		if _, ok := keySymbol(name); !ok {
			t.Fatalf("key %s unsupported", name)
		}
	}
	for _, name := range []string{"F0", "F25", "é", ""} {
		if _, ok := keySymbol(name); ok {
			t.Fatalf("key %s accepted", name)
		}
	}
}
func TestSelectionAndTrayPolicy(t *testing.T) {
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint32(buf, 10)
	binary.LittleEndian.PutUint32(buf[4:], 11)
	if !safeTargets(buf, 10, 11) || safeTargets(buf, 10, 12) || safeTargets(buf[:3], 10, 11) {
		t.Fatal("invalid target list accepted")
	}
	if _, ok := trayActions([]platform.TrayAction{platform.TrayQuit, platform.TrayQuit}); ok {
		t.Fatal("duplicate action accepted")
	}
	if _, ok := trayActions([]platform.TrayAction{platform.TrayToggleStartup}); ok {
		t.Fatal("unsupported startup accepted")
	}
	if _, ok := trayActions([]platform.TrayAction{platform.TrayOpenSettings, platform.TrayQuit}); !ok {
		t.Fatal("valid actions rejected")
	}
}

func TestLocalDisplayPolicy(t *testing.T) {
	for _, display := range []string{":0", ":97", ":1.0"} {
		if !localDisplay(display) {
			t.Fatalf("local display rejected: %s", display)
		}
	}
	for _, display := range []string{"", "localhost:10", "tcp/host:1", ":", ":1.", ":1.2.3", ":-1", ":65536"} {
		if localDisplay(display) {
			t.Fatalf("nonlocal display accepted: %s", display)
		}
	}
	t.Setenv("DISPLAY", ":0")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	if _, err := New(); !isFailure(err, platform.ErrUnsupported) {
		t.Fatal("Wayland accepted")
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if _, err := New(); !isFailure(err, platform.ErrUnsupported) {
		t.Fatal("XWayland accepted")
	}
}
