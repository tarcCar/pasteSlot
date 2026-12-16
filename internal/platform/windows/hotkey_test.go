//go:build windows

package windows

import (
	"errors"
	"sync"
	"syscall"
	"testing"
	"time"

	"pasteslot/internal/config"
)

func TestBindingForPortableShortcut(t *testing.T) {
	tests := []struct {
		name     string
		shortcut config.Shortcut
		want     Binding
	}{
		{"ctrl shift letter", config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierShift}, Key: "V"}, Binding{Modifiers: modControl | modShift | modNoRepeat, Key: 'V'}},
		{"alt digit", config.Shortcut{Modifiers: []config.Modifier{config.ModifierAlt}, Key: "7"}, Binding{Modifiers: modAlt | modNoRepeat, Key: '7'}},
		{"meta function key", config.Shortcut{Modifiers: []config.Modifier{config.ModifierMeta}, Key: "F8"}, Binding{Modifiers: modWin | modNoRepeat, Key: 0x77}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BindingForShortcut(tt.shortcut)
			if err != nil {
				t.Fatalf("BindingForShortcut() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("BindingForShortcut() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestBindingForPortableShortcutRejectsUnsupportedValues(t *testing.T) {
	for _, shortcut := range []config.Shortcut{
		{Modifiers: []config.Modifier{config.ModifierControl}, Key: ""},
		{Modifiers: []config.Modifier{config.ModifierControl}, Key: "F12"},
		{Modifiers: []config.Modifier{config.Modifier("hyper")}, Key: "V"},
	} {
		if _, err := BindingForShortcut(shortcut); err == nil {
			t.Fatalf("BindingForShortcut(%+v) unexpectedly succeeded", shortcut)
		}
	}
}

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
	native := newFakeRegistrar()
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

func TestRegistryRetainsReplacementWhenRollbackFails(t *testing.T) {
	native := newFakeRegistrar()
	registry := newRegistry(native)
	old := Binding{Modifiers: modControl, Key: 'V'}
	replacement := Binding{Modifiers: modAlt, Key: 'F'}
	if err := registry.rebind(Paste, old); err != nil {
		t.Fatal(err)
	}
	oldID := registry.byAction[Paste].id
	oldUnregisterErr := errors.New("old unregister failed")
	replacementUnregisterErr := errors.New("replacement rollback failed")
	native.failUnregister[oldID] = oldUnregisterErr
	var replacementID int
	native.onRegister = func(id int, binding Binding) {
		if binding == replacement {
			replacementID = id
			native.failUnregister[id] = replacementUnregisterErr
		}
	}

	err := registry.rebind(Paste, replacement)
	if err == nil || !errors.Is(err, oldUnregisterErr) || !errors.Is(err, replacementUnregisterErr) || !errors.Is(err, ErrRebindRollback) {
		t.Fatalf("rebind error = %v, want both unregister errors", err)
	}
	if _, ok := registry.owned[replacementID]; !ok {
		t.Fatalf("replacement ID %d is not tracked after registration succeeded", replacementID)
	}
	if _, ok := registry.actionForID(replacementID); ok {
		t.Fatal("failed rollback replacement became an active action")
	}
	if action, ok := registry.actionForID(oldID); !ok || action != Paste {
		t.Fatalf("active old mapping = %q, %v; want paste", action, ok)
	}
	if len(registry.owned) != 2 || len(native.active) != 2 {
		t.Fatalf("dual unregister failure lost ownership: owned=%v active=%v", registry.owned, native.active)
	}

	delete(native.failUnregister, oldID)
	delete(native.failUnregister, replacementID)
	if err := registry.close(); err != nil {
		t.Fatal(err)
	}
	if len(registry.owned) != 0 || len(registry.byAction) != 0 || len(native.active) != 0 {
		t.Fatalf("close left registrations: owned=%v active=%v actions=%v", registry.owned, native.active, registry.byAction)
	}
	if native.unregisterCalls[oldID] != 2 || native.unregisterCalls[replacementID] != 2 {
		t.Fatalf("close did not retry both IDs: unregister calls=%v", native.unregisterCalls)
	}
}

func TestRegistryRejectsDuplicateActionChords(t *testing.T) {
	native := newFakeRegistrar()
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
	native := newFakeRegistrar()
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
	if len(native.active) != 0 || len(registry.byAction) != 0 || len(registry.owned) != 0 {
		t.Fatalf("registrations remain after close: native=%v owned=%v registry=%v", native.active, registry.owned, registry.byAction)
	}
}

func TestRegistryRemoveUnregistersKnownActionAndIgnoresAbsentAction(t *testing.T) {
	native := newFakeRegistrar()
	registry := newRegistry(native)
	if err := registry.rebind(Paste, Binding{Modifiers: modControl, Key: 'V'}); err != nil {
		t.Fatal(err)
	}
	if err := registry.rebind(Save, Binding{Modifiers: modControl, Key: 'C'}); err != nil {
		t.Fatal(err)
	}
	var pasteID int
	for id, binding := range native.active {
		if binding.Key == 'V' {
			pasteID = id
		}
	}
	if err := registry.remove(Paste); err != nil {
		t.Fatalf("remove paste: %v", err)
	}
	if _, ok := registry.byAction[Paste]; ok || native.unregisterCalls[pasteID] != 1 {
		t.Fatal("remove did not unregister and forget active paste binding")
	}
	if err := registry.remove(Paste); err != nil {
		t.Fatalf("repeat remove paste: %v", err)
	}
	if native.unregisterCalls[pasteID] != 1 {
		t.Fatalf("repeat removal retried native unregister: calls=%d", native.unregisterCalls[pasteID])
	}
	if err := registry.close(); err != nil {
		t.Fatal(err)
	}
	if len(native.active) != 0 {
		t.Fatalf("native registrations remain after close: %v", native.active)
	}
}

func TestAdapterRemoveRunsOnMessageThread(t *testing.T) {
	adapter, _, native := newTestAdapter(t)
	if err := adapter.Rebind(Paste, Binding{Modifiers: modControl, Key: 'V'}); err != nil {
		t.Fatal(err)
	}
	if len(native.active) != 1 {
		t.Fatalf("active native registrations = %d, want 1", len(native.active))
	}
	if err := adapter.Remove(Paste); err != nil {
		t.Fatalf("Adapter.Remove() error = %v", err)
	}
	if len(native.active) != 0 {
		t.Fatalf("Adapter.Remove() left native registrations: %v", native.active)
	}
}

func TestAdapterCloseClosesEventsAndIsIdempotent(t *testing.T) {
	adapter, queue, native := newTestAdapter(t)
	binding := Binding{Modifiers: modControl, Key: 'V'}
	if err := adapter.Rebind(Paste, binding); err != nil {
		t.Fatal(err)
	}
	var id int
	for registeredID := range native.active {
		id = registeredID
	}
	queue.emitHotkey(id)
	select {
	case event := <-adapter.Events():
		if event.Action != Paste {
			t.Fatalf("event action = %q, want paste", event.Action)
		}
	case <-time.After(time.Second):
		t.Fatal("adapter did not deliver queued hotkey event")
	}
	queue.emitHotkey(id)
	deadline := time.Now().Add(time.Second)
	for len(adapter.events) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(adapter.events) != 1 {
		t.Fatalf("queued event count before Close = %d, want 1", len(adapter.events))
	}

	if err := adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if len(native.active) != 0 {
		t.Fatalf("native registrations remain after close: %v", native.active)
	}
	if err := adapter.Close(); err != nil {
		t.Fatalf("second Close() error = %v, want nil", err)
	}
	select {
	case _, ok := <-adapter.Events():
		if ok {
			t.Fatal("event channel remained open after Close")
		}
	default:
		t.Fatal("event channel was not closed before Close returned")
	}

	queue.emitHotkey(id)
	select {
	case _, ok := <-adapter.Events():
		if ok {
			t.Fatal("adapter delivered an event after Close")
		}
	case <-time.After(time.Second):
		t.Fatal("closed event channel did not return promptly")
	}
}

func TestAdapterCloseRetriesAfterPostFailure(t *testing.T) {
	adapter, queue, native := newTestAdapter(t)
	if err := adapter.Rebind(Paste, Binding{Modifiers: modControl, Key: 'V'}); err != nil {
		t.Fatal(err)
	}

	postErr := errors.New("temporary close post failure")
	queue.failNextClosePost(postErr)
	if err := adapter.Close(); !errors.Is(err, postErr) {
		t.Fatalf("first Close() error = %v, want %v", err, postErr)
	}
	select {
	case <-adapter.done:
		t.Fatal("adapter stopped after the close post failed")
	default:
	}

	if err := adapter.Rebind(Save, Binding{Modifiers: modControl, Key: 'C'}); err != nil {
		t.Fatalf("Rebind after failed Close() = %v, want success", err)
	}
	if len(native.active) != 2 {
		t.Fatalf("active registrations after failed Close() = %d, want 2", len(native.active))
	}

	if err := adapter.Close(); err != nil {
		t.Fatalf("retry Close() error = %v", err)
	}
	if len(native.active) != 0 {
		t.Fatalf("native registrations remain after retry: %v", native.active)
	}
	if attempts, accepted := queue.closePostCounts(); attempts != 2 || accepted != 1 {
		t.Fatalf("close post attempts/accepted = %d/%d, want 2/1", attempts, accepted)
	}
}

func TestAdapterConcurrentCloseSerializesRetry(t *testing.T) {
	adapter, queue, native := newTestAdapter(t)
	if err := adapter.Rebind(Paste, Binding{Modifiers: modControl, Key: 'V'}); err != nil {
		t.Fatal(err)
	}

	postErr := errors.New("temporary close post failure")
	queue.failNextClosePost(postErr)

	const callers = 8
	start := make(chan struct{})
	results := make(chan error, callers)
	for range callers {
		go func() {
			<-start
			results <- adapter.Close()
		}()
	}
	close(start)

	failedPosts := 0
	for range callers {
		select {
		case err := <-results:
			if errors.Is(err, postErr) {
				failedPosts++
			} else if err != nil {
				t.Fatalf("Close() error = %v, want nil or injected post error", err)
			}
		case <-time.After(time.Second):
			t.Fatal("concurrent Close() caller blocked")
		}
	}
	if failedPosts != 1 {
		t.Fatalf("callers receiving the injected post error = %d, want 1", failedPosts)
	}
	if len(native.active) != 0 {
		t.Fatalf("native registrations remain after concurrent close: %v", native.active)
	}
	if attempts, accepted := queue.closePostCounts(); attempts != 2 || accepted != 1 {
		t.Fatalf("close post attempts/accepted = %d/%d, want 2/1", attempts, accepted)
	}
	select {
	case _, ok := <-adapter.Events():
		if ok {
			t.Fatal("event channel remained open after concurrent Close")
		}
	default:
		t.Fatal("event channel was not closed before Close callers returned")
	}
}

func TestAdapterCloseReturnsCleanupError(t *testing.T) {
	adapter, queue, native := newTestAdapter(t)
	if err := adapter.Rebind(Paste, Binding{Modifiers: modControl, Key: 'V'}); err != nil {
		t.Fatal(err)
	}
	var id int
	for registeredID := range native.active {
		id = registeredID
	}
	wantErr := errors.New("unregister failed")
	native.failUnregister[id] = wantErr
	firstErr := adapter.Close()
	if !errors.Is(firstErr, wantErr) {
		t.Fatalf("first Close() error = %v, want wrapped %v", firstErr, wantErr)
	}
	select {
	case <-adapter.done:
	default:
		t.Fatal("adapter did not stop after cleanup error")
	}
	secondErr := adapter.Close()
	if !errors.Is(secondErr, wantErr) {
		t.Fatalf("second Close() error = %v, want wrapped %v", secondErr, wantErr)
	}
	if attempts, accepted := queue.closePostCounts(); attempts != 1 || accepted != 1 {
		t.Fatalf("close post attempts/accepted = %d/%d, want 1/1", attempts, accepted)
	}
}

func TestAdapterCloseFailsPendingRequestWhenLoopExits(t *testing.T) {
	adapter, queue, native := newTestAdapter(t)
	if err := adapter.Rebind(Paste, Binding{Modifiers: modControl, Key: 'V'}); err != nil {
		t.Fatal(err)
	}
	native.unregisterEntered = make(chan struct{})
	native.releaseUnregister = make(chan struct{})

	closeResult := make(chan error, 1)
	go func() { closeResult <- adapter.Close() }()
	select {
	case <-native.unregisterEntered:
	case <-time.After(time.Second):
		t.Fatal("close did not reach unregister")
	}
	// Drain earlier posts so the next observation must belong to Rebind.
drainPosts:
	for {
		select {
		case <-queue.posts:
		default:
			break drainPosts
		}
	}

	rebindResult := make(chan error, 1)
	go func() { rebindResult <- adapter.Rebind(Save, Binding{Modifiers: modControl, Key: 'C'}) }()
	select {
	case <-queue.posts:
	case <-time.After(time.Second):
		t.Fatal("pending Rebind command was not posted")
	}
	close(native.releaseUnregister)

	select {
	case err := <-closeResult:
		if err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close blocked after the loop exited")
	}
	select {
	case err := <-rebindResult:
		if err == nil {
			t.Fatal("pending Rebind unexpectedly succeeded after the loop exited")
		}
	case <-time.After(time.Second):
		t.Fatal("pending Rebind blocked after the loop exited")
	}
}

func newTestAdapter(t *testing.T) (*Adapter, *fakeMessageQueue, *fakeRegistrar) {
	t.Helper()
	queue := &fakeMessageQueue{
		messages: make(chan queuedMessage, 16),
		posts:    make(chan message, 16),
	}
	native := newFakeRegistrar()
	adapter, err := startAdapter(queue, native)
	if err != nil {
		t.Fatal(err)
	}
	queue.adapter = adapter
	t.Cleanup(func() { _ = adapter.Close() })
	return adapter, queue, native
}

func TestAdapterSaveHotkeyTokenCarriesRegisteredBinding(t *testing.T) {
	queue := &fakeMessageQueue{messages: make(chan queuedMessage, 16), posts: make(chan message, 16)}
	native := newFakeRegistrar()
	foreground, _ := newTestForeground(&fakePasteOps{})
	adapter, err := startAdapterWithForeground(queue, native, foreground, func() uintptr { return 42 })
	if err != nil {
		t.Fatal(err)
	}
	queue.adapter = adapter
	t.Cleanup(func() { _ = adapter.Close() })

	binding := Binding{Modifiers: modAlt | modNoRepeat, Key: 0x77}
	if err := adapter.Rebind(Save, binding); err != nil {
		t.Fatal(err)
	}
	var registeredID int
	for id := range native.active {
		registeredID = id
	}
	queue.emitHotkey(registeredID)
	select {
	case event := <-adapter.Events():
		if event.Action != Save || event.Target == "" {
			t.Fatalf("save event = %+v", event)
		}
		if got, ok := foreground.takeSaveBinding(event.Target); !ok || got != binding {
			t.Fatalf("event token binding = %+v, %v; want registered binding %+v", got, ok, binding)
		}
	case <-time.After(time.Second):
		t.Fatal("adapter did not deliver save hotkey event")
	}
}

type queuedMessage struct {
	message message
	ok      bool
	err     error
}

type fakeMessageQueue struct {
	messages           chan queuedMessage
	posts              chan message
	adapter            *Adapter
	mu                 sync.Mutex
	failNextClose      error
	closePostAttempts  int
	closePostsAccepted int
}

func (q *fakeMessageQueue) prepare() error { return nil }

func (q *fakeMessageQueue) receive() (message, bool, error) {
	item := <-q.messages
	return item.message, item.ok, item.err
}

func (q *fakeMessageQueue) post(msg message) error {
	closeRequest := false
	if msg.message == wmApp && q.adapter != nil {
		if value, ok := q.adapter.requests.Load(uint64(msg.wParam)); ok {
			closeRequest = value.(request).close
		}
	}

	q.mu.Lock()
	if closeRequest {
		q.closePostAttempts++
		if q.failNextClose != nil {
			err := q.failNextClose
			q.failNextClose = nil
			q.mu.Unlock()
			return err
		}
		q.closePostsAccepted++
	}
	q.mu.Unlock()

	q.messages <- queuedMessage{message: msg, ok: true}
	q.posts <- msg
	return nil
}

func (q *fakeMessageQueue) failNextClosePost(err error) {
	q.mu.Lock()
	q.failNextClose = err
	q.mu.Unlock()
}

func (q *fakeMessageQueue) closePostCounts() (attempts, accepted int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.closePostAttempts, q.closePostsAccepted
}

func (q *fakeMessageQueue) emitHotkey(id int) {
	q.messages <- queuedMessage{
		message: message{message: wmHotkey, wParam: uintptr(id)},
		ok:      true,
	}
}

type fakeRegistrar struct {
	active            map[int]Binding
	fail              map[Binding]error
	failUnregister    map[int]error
	unregisterCalls   map[int]int
	unregisterEntered chan struct{}
	releaseUnregister chan struct{}
	onRegister        func(id int, binding Binding)
}

func newFakeRegistrar() *fakeRegistrar {
	return &fakeRegistrar{
		active:          make(map[int]Binding),
		fail:            make(map[Binding]error),
		failUnregister:  make(map[int]error),
		unregisterCalls: make(map[int]int),
	}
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
	if f.onRegister != nil {
		f.onRegister(id, binding)
	}
	return nil
}

func (f *fakeRegistrar) UnregisterHotKey(id int) error {
	f.unregisterCalls[id]++
	if f.unregisterEntered != nil {
		close(f.unregisterEntered)
		<-f.releaseUnregister
	}
	if err := f.failUnregister[id]; err != nil {
		return err
	}
	delete(f.active, id)
	return nil
}
