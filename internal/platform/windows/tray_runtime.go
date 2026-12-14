//go:build windows

package windows

import (
	"errors"
	"sync"

	contract "pasteslot/internal/platform"
)

// trayOperations is the boundary between the lifecycle coordinator and the
// platform calls that acquire, run, and release tray resources.
type trayOperations interface {
	createWindow() error
	createMenu(dispatch func(contract.TrayAction)) error
	addIcon() error
	run() error
	requestClose() error
	deleteIcon() error
	destroyMenu() error
	destroyWindow() error
}

type trayResources struct {
	ops    trayOperations
	window bool
	menu   bool
	icon   bool
}

func initializeTray(ops trayOperations, dispatch func(contract.TrayAction)) (*trayResources, error) {
	r := &trayResources{ops: ops}
	steps := []struct {
		name string
		call func() error
		set  func()
	}{
		{"create tray window", ops.createWindow, func() { r.window = true }},
		{"create tray menu", func() error { return ops.createMenu(dispatch) }, func() { r.menu = true }},
		{"add tray icon", ops.addIcon, func() { r.icon = true }},
	}
	for _, step := range steps {
		if err := step.call(); err != nil {
			return nil, errors.Join(errors.New(step.name), err, r.close())
		}
		step.set()
	}
	return r, nil
}

func (r *trayResources) close() error {
	var failures []error
	if r.icon {
		if err := r.ops.deleteIcon(); err != nil {
			failures = append(failures, err)
		} else {
			r.icon = false
		}
	}
	if r.menu {
		if err := r.ops.destroyMenu(); err != nil {
			failures = append(failures, err)
		} else {
			r.menu = false
		}
	}
	if r.window {
		if err := r.ops.destroyWindow(); err != nil {
			failures = append(failures, err)
		} else {
			r.window = false
		}
	}
	return errors.Join(failures...)
}

func runTrayLifecycle(ops trayOperations, ready func(error), dispatch func(contract.TrayAction)) error {
	resources, err := initializeTray(ops, dispatch)
	if err != nil {
		ready(err)
		return err
	}
	ready(nil)
	runErr := ops.run()
	return errors.Join(runErr, resources.close())
}

type trayCloseController struct {
	mu        sync.Mutex
	done      <-chan struct{}
	request   func() error
	result    func() error
	requested bool
}

func (c *trayCloseController) close() error {
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return c.result()
	default:
	}
	if !c.requested {
		if err := c.request(); err != nil {
			c.mu.Unlock()
			return err
		}
		c.requested = true
	}
	c.mu.Unlock()
	<-c.done
	return c.result()
}
