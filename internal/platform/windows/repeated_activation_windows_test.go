package windows

import (
	"testing"
	"time"
)

func TestAdapterRepeatedActivationAndSaturatedClose(t *testing.T) {
	const timeout = 2 * time.Second
	queue := &fakeMessageQueue{messages: make(chan queuedMessage, 16), posts: make(chan message, 16)}
	native := newFakeRegistrar()
	foreground, _ := newTestForeground(&fakePasteOps{})
	adapter, err := startAdapterWithForeground(queue, native, foreground, func() uintptr { return 42 })
	if err != nil {
		t.Fatal(err)
	}
	queue.adapter = adapter

	stopping := make(chan struct{})
	t.Cleanup(func() {
		close(stopping)
		// Unblock a regressed event send before waiting for Close's mutex.
		go func() {
			for range adapter.Events() {
			}
		}()
		result := make(chan error, 1)
		go func() { result <- adapter.Close() }()
		select {
		case err := <-result:
			if err != nil {
				t.Errorf("adapter cleanup failed: %v", err)
			}
		case <-time.After(timeout):
			t.Error("adapter cleanup timed out")
		}
	})

	run := func(name string, operation func() error) {
		t.Helper()
		result := make(chan error, 1)
		go func() { result <- operation() }()
		select {
		case err := <-result:
			if err != nil {
				t.Fatalf("%s failed: %v", name, err)
			}
		case <-time.After(timeout):
			t.Fatalf("%s timed out", name)
		}
	}
	inject := func(id int, count int) {
		t.Helper()
		run("hotkey injection", func() error {
			for range count {
				select {
				case queue.messages <- queuedMessage{message: message{message: wmHotkey, wParam: uintptr(id)}, ok: true}:
				case <-stopping:
					return nil
				}
			}
			return nil
		})
	}

	binding := Binding{Modifiers: modControl | modNoRepeat, Key: 'V'}
	run("initial registration", func() error { return adapter.Rebind(Paste, binding) })
	var id int
	for registeredID := range native.active {
		id = registeredID
	}
	if id == 0 {
		t.Fatal("missing registration")
	}
	for range 32 {
		inject(id, 1)
		select {
		case event, ok := <-adapter.Events():
			if !ok || event.Action != Paste || event.Target == "" || event.TargetFailure != "" {
				t.Fatal("repeated activation did not deliver the expected target and action")
			}
		case <-time.After(timeout):
			t.Fatal("repeated activation timed out")
		}
	}

	// FIFO delivery makes the rebind a processing barrier for the burst.
	// No event consumer runs until after the saturation assertion.
	inject(id, cap(adapter.events)+8)
	run("saturation barrier", func() error { return adapter.Rebind(Paste, binding) })
	if got := len(adapter.events); got != cap(adapter.events) {
		t.Fatalf("buffered events = %d, want capacity %d", got, cap(adapter.events))
	}
	run("adapter close", adapter.Close)
	if len(native.active) != 0 || native.unregisterCalls[id] != 1 {
		t.Fatal("close did not unregister the binding exactly once")
	}
	select {
	case _, ok := <-adapter.Events():
		if ok {
			t.Fatal("event stream was not drained and closed")
		}
	case <-time.After(timeout):
		t.Fatal("event stream did not close")
	}
	run("repeated close", adapter.Close)
	if native.unregisterCalls[id] != 1 {
		t.Fatal("repeated close changed cleanup")
	}
}
