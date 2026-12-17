//go:build linux

package linux

import (
	"context"
	"errors"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const requestPoolSize = 4

// A slot remains reserved until the old conversion has completed and its
// queued events have crossed the barrier. Unresponsive owners consume a slot.
type requestSlot struct {
	window                                   xproto.Window
	events                                   chan xgb.Event
	busy, quarantine, finishing, incremental bool
	selection, target                        xproto.Atom
}

// createPrivateWindowOnServer returns the checked protocol result.
func (p *Adapter) createPrivateWindowOnServer(w xproto.Window) error {
	return xproto.CreateWindowChecked(p.c, 0, w, p.root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0,
		xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check()
}

// newPrivateWindowLocked retains the allocated ID after a confirmed protocol
// error. An indeterminate result may have created the window, so the facility
// is retired rather than retrying or destroying an unknown resource.
func (p *Adapter) newPrivateWindowLocked() (xproto.Window, bool) {
	if p.privateWindowRetired {
		return 0, false
	}
	if p.pendingPrivateWindow == 0 {
		var w xproto.Window
		var ok bool
		if p.allocateWindow != nil {
			w, ok = p.allocateWindow()
		} else {
			var err error
			w, err = xproto.NewWindowId(p.c)
			ok = err == nil
		}
		if !ok || w == 0 {
			p.privateWindowRetired = true
			return 0, false
		}
		p.pendingPrivateWindow = w
	}
	w := p.pendingPrivateWindow
	create := p.createPrivateWindow
	if create == nil {
		create = p.createPrivateWindowOnServer
	}
	if err := create(w); err != nil {
		var protocolErr xgb.Error
		if !errors.As(err, &protocolErr) {
			p.privateWindowRetired = true
			p.pendingPrivateWindow = 0
		}
		return 0, false
	}
	p.pendingPrivateWindow = 0
	return w, true
}

func (p *Adapter) acquireRequestLocked(selection, target xproto.Atom) *requestSlot {
	for _, s := range p.requests {
		if !s.busy {
			s.busy = true
			s.selection, s.target = selection, target
			return s
		}
	}
	if len(p.requests) >= requestPoolSize {
		return nil
	}
	w, ok := p.newPrivateWindowLocked()
	if !ok {
		return nil
	}
	s := &requestSlot{window: w, events: make(chan xgb.Event, 128), busy: true, selection: selection, target: target}
	p.requests[w] = s
	return s
}

func (p *Adapter) routeRequestLocked(ev xgb.Event) {
	var w xproto.Window
	switch e := ev.(type) {
	case xproto.SelectionNotifyEvent:
		w = e.Requestor
	case xproto.PropertyNotifyEvent:
		w = e.Window
	default:
		return
	}
	s := p.requests[w]
	if s == nil || !s.busy || s.finishing {
		return
	}
	if s.quarantine {
		p.drainRequestEventLocked(s, ev)
		return
	}
	select {
	case s.events <- ev:
	default:
	}
}

// propertySize reads only the type and byte count, so a cancelled INCR can
// be acknowledged even if a peer sends a chunk larger than our read limit.
func (p *Adapter) propertySize(w xproto.Window) (xproto.Atom, uint32, bool) {
	r, err := xproto.GetProperty(p.c, false, w, p.a.property, xproto.GetPropertyTypeAny, 0, 0).Reply()
	if err != nil || r == nil {
		return 0, 0, false
	}
	return r.Type, r.BytesAfter, true
}

// Drain a cancelled conversion without retaining its data. INCR owners wait
// for property deletion before sending each next chunk.
func (p *Adapter) drainRequestEventLocked(s *requestSlot, ev xgb.Event) {
	if s.finishing {
		return
	}
	complete := false
	switch e := ev.(type) {
	case xproto.SelectionNotifyEvent:
		if e.Requestor != s.window || e.Selection != s.selection || e.Target != s.target || s.incremental {
			return
		}
		if e.Property == 0 {
			complete = true
			break
		}
		if e.Property != p.a.property {
			return
		}
		kind, _, ok := p.propertySize(s.window)
		if !ok || kind == 0 {
			return
		}
		if xproto.DeletePropertyChecked(p.c, s.window, p.a.property).Check() != nil {
			return
		}
		if kind == p.a.incr {
			s.incremental = true
		} else {
			complete = true
		}
	case xproto.PropertyNotifyEvent:
		if !s.incremental || e.Window != s.window || e.Atom != p.a.property || e.State != xproto.PropertyNewValue {
			return
		}
		kind, size, ok := p.propertySize(s.window)
		if !ok || kind == 0 {
			return
		}
		if xproto.DeletePropertyChecked(p.c, s.window, p.a.property).Check() != nil {
			return
		}
		complete = size == 0
	}
	if complete {
		s.finishing = true
		go p.finishRequest(s)
	}
}

// finishRequest fences all prior notifications before making the slot reusable.
// A failed fence leaves the slot quarantined until connection close.
func (p *Adapter) finishRequest(s *requestSlot) {
	p.mu.Lock()
	if p.closed || p.dead {
		p.mu.Unlock()
		return
	}
	err := xproto.DeletePropertyChecked(p.c, s.window, p.a.property).Check()
	p.mu.Unlock()
	ok := err == nil && p.barrier(context.Background())
	p.mu.Lock()
	defer p.mu.Unlock()
	if !ok || p.closed || p.dead {
		return
	}
	for {
		select {
		case <-s.events:
		default:
			s.busy, s.quarantine, s.finishing, s.incremental = false, false, false, false
			s.selection, s.target = 0, 0
			return
		}
	}
}

func (p *Adapter) releaseRequest(s *requestSlot, complete, incremental bool) {
	p.mu.Lock()
	s.quarantine = true
	s.incremental = incremental
	if complete {
		s.finishing = true
		p.mu.Unlock()
		p.finishRequest(s)
		return
	}
	// Events already routed before cancellation belong to this conversion.
	for {
		select {
		case ev := <-s.events:
			p.drainRequestEventLocked(s, ev)
		default:
			p.mu.Unlock()
			return
		}
	}
}

// Closing the connection also releases these windows if the server is gone.
func (p *Adapter) closeResourcesLocked() {
	if !p.dead {
		if p.barrierWindow != 0 {
			_ = xproto.DestroyWindowChecked(p.c, p.barrierWindow).Check()
		}
		for w := range p.requests {
			_ = xproto.DestroyWindowChecked(p.c, w).Check()
		}
	}
	p.barrierWindow = 0
	clear(p.requests)
}
