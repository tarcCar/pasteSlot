//go:build windows

package main

import (
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/platform/events"
)

// pickerSelection is owned by the GOUI thread and attached only in paste mode.
type pickerSelection struct {
	widget     gui.Widget
	controller *gui.KeyEventController
	key        gui.Key
	slotID     string
}

func (s *pickerSelection) arm(key gui.Key, slotID string) {
	s.key = key
	s.slotID = slotID
}

func (s *pickerSelection) clear() {
	s.slotID = ""
}

func (s *pickerSelection) release(key gui.Key) string {
	if s.slotID == "" || s.key != key {
		return ""
	}
	slotID := s.slotID
	s.clear()
	return slotID
}

func (s *pickerSelection) attach(widget gui.Widget, commit func(string)) {
	if widget == s.widget {
		return
	}
	s.detach()
	controller := gui.NewKeyEventController()
	controller.SetPhase(gui.PhaseCapture)
	controller.ConnectKeyUp(func(ctx gui.EventContext, event events.KeyEvent) {
		if slotID := s.release(gui.Key(event.Key)); slotID != "" {
			event.PreventDefault()
			ctx.StopPropagation()
			commit(slotID)
		}
	})
	widget.AddEventController(controller)
	s.widget = widget
	s.controller = controller
}

func (s *pickerSelection) detach() {
	s.clear()
	if s.widget != nil {
		s.widget.RemoveEventController(s.controller)
		s.widget = nil
		s.controller = nil
	}
}
