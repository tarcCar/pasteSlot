package main

import (
	"errors"
	"reflect"
	"testing"

	contract "pasteslot/internal/platform"
	platform "pasteslot/internal/platform/windows"
)

type orderedInstance struct {
	order *[]string
	err   error
}

func (i orderedInstance) Close() error {
	*i.order = append(*i.order, "instance")
	return i.err
}

func TestTrayQuitReleasesAllResourcesAndReportsErrors(t *testing.T) {
	var order []string
	trayErr := errors.New("tray close failed")
	hotkeyErr := errors.New("hotkeys close failed")
	instanceErr := errors.New("instance close failed")
	tray := &testTrayRuntime{events: make(chan contract.TrayEvent), order: &order, closeErr: trayErr}
	hotkeys := &testHotkeyRuntime{events: make(chan platform.Event), order: &order, closeErr: hotkeyErr}
	err := withSingleInstance(
		func() (instanceOwnership, error) { return orderedInstance{order: &order, err: instanceErr}, nil },
		func() error { t.Fatal("unexpected duplicate"); return nil },
		func() error {
			return withPlatformResources(
				func() (hotkeyRuntime, error) { return hotkeys, nil },
				func() (trayRuntime, error) { return tray, nil },
				func(hotkeyRuntime, trayRuntime) error {
					routeTrayAction(contract.TrayQuit, trayActionHandlers{quit: func() { order = append(order, "quit") }})
					return nil
				},
			)
		},
	)
	if !errors.Is(err, trayErr) || !errors.Is(err, hotkeyErr) || !errors.Is(err, instanceErr) {
		t.Fatal("quit did not propagate all cleanup errors")
	}
	if want := []string{"quit", "tray", "hotkeys", "instance"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("cleanup order = %v, want %v", order, want)
	}
}
