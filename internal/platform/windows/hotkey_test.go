//go:build windows

package windows

import (
	"errors"
	"syscall"
	"testing"
)

func TestParseBinding(t *testing.T) {
	got, err := ParseBinding(" ctrl + shift + f11 ")
	if err != nil {
		t.Fatal(err)
	}
	want := Binding{Modifiers: modControl | modShift | modNoRepeat, Key: 0x7A}
	if got != want {
		t.Fatalf("ParseBinding() = %#v, want %#v", got, want)
	}
}

func TestParseBindingRejectsInvalidChords(t *testing.T) {
	for _, input := range []string{"V", "CTRL+", "CTRL+CTRL+V", "CTRL+CONTROL+V", "CTRL+V+C", "CTRL+F12", "CTRL+F25", "META+V"} {
		t.Run(input, func(t *testing.T) {
			if _, err := ParseBinding(input); err == nil {
				t.Fatalf("ParseBinding(%q) unexpectedly succeeded", input)
			}
		})
	}
}

func TestRegistryKeepsOldBindingOnFailedReplacement(t *testing.T) {
	native := &fakeRegistrar{active: make(map[int]Binding), fail: make(map[Binding]error), failUnregister: make(map[int]error)}
	registry := newRegistry(native)
	old := Binding{Modifiers: modControl, Key: 'V'}
	newBinding := Binding{Modifiers: modAlt, Key: 'F'}
	if err := registry.rebind(Paste, old); err != nil {
		t.Fatal(err)
	}
	native.fail[newBinding] = syscall.Errno(1409)
	if err := registry.rebind(Paste, newBinding); !errors.Is(err, syscall.Errno(1409)) {
		t.Fatalf("rebind error = %v, want hotkey conflict", err)
	}
	if action, ok := registry.actionForID(registry.byAction[Paste].id); !ok || action != Paste {
		t.Fatalf("old registration was not retained: action=%q, ok=%v", action, ok)
	}
	if got := native.active[registry.byAction[Paste].id]; got != old {
		t.Fatalf("active binding = %#v, want old binding %#v", got, old)
	}
}

func TestRegistryRejectsDuplicateActionChords(t *testing.T) {
	native := &fakeRegistrar{active: make(map[int]Binding), fail: make(map[Binding]error), failUnregister: make(map[int]error)}
	registry := newRegistry(native)
	binding := Binding{Modifiers: modControl, Key: 'V'}
	if err := registry.rebind(Paste, binding); err != nil {
		t.Fatal(err)
	}
	if err := registry.rebind(Save, binding); err == nil {
		t.Fatal("duplicate action chord unexpectedly succeeded")
	}
	if len(native.active) != 1 {
		t.Fatalf("active registrations = %d, want 1", len(native.active))
	}
}

func TestRegistryCloseUnregistersEveryActiveBinding(t *testing.T) {
	native := &fakeRegistrar{active: make(map[int]Binding), fail: make(map[Binding]error), failUnregister: make(map[int]error)}
	registry := newRegistry(native)
	if err := registry.rebind(Paste, Binding{Modifiers: modControl, Key: 'V'}); err != nil {
		t.Fatal(err)
	}
	if err := registry.rebind(Save, Binding{Modifiers: modControl, Key: 'C'}); err != nil {
		t.Fatal(err)
	}
	if err := registry.close(); err != nil {
		t.Fatal(err)
	}
	if len(native.active) != 0 || len(registry.byAction) != 0 {
		t.Fatalf("registrations remain after close: native=%v registry=%v", native.active, registry.byAction)
	}
}

type fakeRegistrar struct {
	active         map[int]Binding
	fail           map[Binding]error
	failUnregister map[int]error
}

func (f *fakeRegistrar) RegisterHotKey(id int, binding Binding) error {
	if err := f.fail[binding]; err != nil {
		return err
	}
	for _, active := range f.active {
		if active == binding {
			return syscall.Errno(1409)
		}
	}
	f.active[id] = binding
	return nil
}

func (f *fakeRegistrar) UnregisterHotKey(id int) error {
	if err := f.failUnregister[id]; err != nil {
		return err
	}
	delete(f.active, id)
	return nil
}
