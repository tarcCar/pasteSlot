package windows

import (
	"testing"
	"time"
)

func TestAdapterRepeatedActivationAndSaturatedClose(t *testing.T) {
	adapter, queue, native := newTestAdapter(t)
	binding := Binding{Modifiers: modControl | modNoRepeat, Key: 'V'}
	if err := adapter.Rebind(Paste, binding); err != nil {
		t.Fatal(err)
	}
	var id int
	for registeredID := range native.active {
		id = registeredID
	}
	for range 32 {
		queue.emitHotkey(id)
		select {
		case event, ok := <-adapter.Events():
			if !ok || event.Action != Paste {
				t.Fatal("repeated activation did not deliver the expected action")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("repeated activation timed out")
		}
	}

	// Fill the event buffer without consuming it. The message loop must still
	// process commands when additional notifications cannot be delivered.
	for range cap(adapter.events) + 8 {
		queue.emitHotkey(id)
	}
	// The queue is FIFO, so this command also acts as a processing barrier.
	if err := adapter.Rebind(Paste, binding); err != nil {
		t.Fatal(err)
	}
	if got := len(adapter.events); got != cap(adapter.events) {
		t.Fatalf("buffered events = %d, want capacity %d", got, cap(adapter.events))
	}
	if err := adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if len(native.active) != 0 || native.unregisterCalls[id] != 1 {
		t.Fatal("close did not unregister the binding exactly once")
	}
	if _, ok := <-adapter.Events(); ok {
		t.Fatal("event stream was not drained and closed")
	}
	if err := adapter.Close(); err != nil || native.unregisterCalls[id] != 1 {
		t.Fatal("repeated close changed cleanup")
	}
}
