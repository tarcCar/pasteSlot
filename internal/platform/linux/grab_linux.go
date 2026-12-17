//go:build linux

package linux

import (
	"time"

	"github.com/jezek/xgb/xproto"
)

// A passive GrabKey ends when its trigger is released, even if modifiers
// remain down. Replace it with a bounded active grab so releases remain
// observable. Never inject input while a modifier or trigger is held.
func (p *Adapter) startGrabLocked() bool {
	if p.grabbed {
		return true
	}
	r, err := xproto.GrabKeyboard(p.c, false, p.root, xproto.TimeCurrentTime, xproto.GrabModeAsync, xproto.GrabModeAsync).Reply()
	if err != nil || r == nil || r.Status != xproto.GrabStatusSuccess {
		return false
	}
	p.grabbed = true
	p.grabGeneration++
	generation := p.grabGeneration
	time.AfterFunc(3*time.Second, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.grabbed && p.grabGeneration == generation {
			p.endGrabLocked()
			p.signalLocked()
		}
	})
	return true
}
func (p *Adapter) endGrabLocked() {
	if !p.grabbed {
		return
	}
	_ = xproto.UngrabKeyboardChecked(p.c, xproto.TimeCurrentTime).Check()
	p.grabbed = false
}
func (p *Adapter) releaseCodesLocked() []byte {
	codes := append([]byte(nil), p.keyboard.modCodes...)
	for _, b := range p.bindings {
		codes = append(codes, b.chord.key)
	}
	return codes
}
func (p *Adapter) finishGrabIfReleasedLocked() {
	if !p.grabbed {
		return
	}
	r, err := xproto.QueryKeymap(p.c).Reply()
	if err == nil && r != nil && keysReleased(r.Keys, p.releaseCodesLocked()) {
		p.endGrabLocked()
	}
}
