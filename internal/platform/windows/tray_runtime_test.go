//go:build windows

package windows

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	contract "pasteslot/internal/platform"
)

type fakeTrayOperations struct {
	calls        []string
	failAt       string
	dispatch     func(contract.TrayAction)
	waitForClose bool
	closeSignal  chan struct{}
	closeOnce    sync.Once
}

func (f *fakeTrayOperations) call(name string) error {
	f.calls = append(f.calls, name)
	if f.failAt == name {
		return errors.New(name + " failed")
	}
	return nil
}
func (f *fakeTrayOperations) createWindow() error { return f.call("create-window") }
func (f *fakeTrayOperations) createMenu(dispatch func(contract.TrayAction)) error {
	f.dispatch = dispatch
	return f.call("create-menu")
}
func (f *fakeTrayOperations) addIcon() error { return f.call("add-icon") }
func (f *fakeTrayOperations) run() error {
	if err := f.call("run"); err != nil {
		return err
	}
	dispatchTrayCommand(menuSettings, f.dispatch)
	dispatchTrayCommand(menuPaste, f.dispatch)
	dispatchTrayCommand(menuQuit, f.dispatch)
	if f.waitForClose {
		<-f.closeSignal
	}
	return nil
}
func (f *fakeTrayOperations) requestClose() error {
	if err := f.call("request-close"); err != nil {
		return err
	}
	if f.waitForClose {
		f.closeOnce.Do(func() { close(f.closeSignal) })
	}
	return nil
}
func (f *fakeTrayOperations) deleteIcon() error    { return f.call("delete-icon") }
func (f *fakeTrayOperations) destroyMenu() error   { return f.call("destroy-menu") }
func (f *fakeTrayOperations) destroyWindow() error { return f.call("destroy-window") }

func TestTrayLifecycleStartupFailuresCleanAcquiredResources(t *testing.T) {
	tests := []struct {
		failAt string
		want   []string
	}{
		{"create-window", []string{"create-window"}},
		{"create-menu", []string{"create-window", "create-menu", "destroy-window"}},
		{"add-icon", []string{"create-window", "create-menu", "add-icon", "destroy-menu", "destroy-window"}},
	}
	for _, test := range tests {
		t.Run(test.failAt, func(t *testing.T) {
			ops := &fakeTrayOperations{failAt: test.failAt}
			readyCalls := 0
			err := runTrayLifecycle(ops, func(err error) {
				readyCalls++
				if err == nil {
					t.Error("startup failure reported as success")
				}
			}, func(contract.TrayAction) {})
			if err == nil {
				t.Fatal("expected startup failure")
			}
			if readyCalls != 1 {
				t.Fatalf("ready called %d times, want once", readyCalls)
			}
			if !reflect.DeepEqual(ops.calls, test.want) {
				t.Fatalf("calls = %v, want %v", ops.calls, test.want)
			}
		})
	}
}

func TestTrayLifecycleRoutesEventsAndCleansInOrder(t *testing.T) {
	ops := &fakeTrayOperations{}
	var readyErr error
	var events []contract.TrayAction
	err := runTrayLifecycle(ops, func(err error) { readyErr = err }, func(a contract.TrayAction) { events = append(events, a) })
	if err != nil {
		t.Fatal(err)
	}
	if readyErr != nil {
		t.Fatalf("ready error: %v", readyErr)
	}
	wantEvents := []contract.TrayAction{contract.TrayOpenSettings, contract.TrayOpenPaste, contract.TrayQuit}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Fatalf("events = %v, want %v", events, wantEvents)
	}
	wantCalls := []string{"create-window", "create-menu", "add-icon", "run", "delete-icon", "destroy-menu", "destroy-window"}
	if !reflect.DeepEqual(ops.calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", ops.calls, wantCalls)
	}
}

func TestTrayStartFakeRoutesQuitAndRepeatedCloseCleansOnce(t *testing.T) {
	ops := &fakeTrayOperations{waitForClose: true, closeSignal: make(chan struct{})}
	tray, err := startTray(ops)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []contract.TrayAction{contract.TrayOpenSettings, contract.TrayOpenPaste, contract.TrayQuit} {
		if got := (<-tray.Events()).Action; got != want {
			t.Fatalf("event = %q, want %q", got, want)
		}
	}
	if err := tray.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tray.Close(); err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{"create-window", "create-menu", "add-icon", "run", "request-close", "delete-icon", "destroy-menu", "destroy-window"}
	if !reflect.DeepEqual(ops.calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", ops.calls, wantCalls)
	}
}

func TestTrayCloseControllerRequestsQuitOnlyOnce(t *testing.T) {
	done := make(chan struct{})
	var calls atomic.Int32
	c := &trayCloseController{done: done, request: func() error {
		if calls.Add(1) == 1 {
			close(done)
		}
		return nil
	}, result: func() error { return nil }}
	if err := c.close(); err != nil {
		t.Fatal(err)
	}
	if err := c.close(); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("close requests = %d, want 1", got)
	}
}

func TestTrayCloseControllerAllowsRetryAfterRequestFailure(t *testing.T) {
	done := make(chan struct{})
	calls := 0
	c := &trayCloseController{done: done, request: func() error {
		calls++
		if calls == 1 {
			return errors.New("post failed")
		}
		close(done)
		return nil
	}, result: func() error { return nil }}
	if err := c.close(); err == nil {
		t.Fatal("first close request should fail")
	}
	if err := c.close(); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("close requests = %d, want 2", calls)
	}
}
