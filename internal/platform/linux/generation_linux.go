//go:build linux

package linux

import (
	"context"
	"time"

	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

// A timestamp can repeat within one server millisecond. The local generation
// counts every notification, including same-window reacquisition.
type selectionStamp struct {
	owner      xproto.Window
	timestamp  xproto.Timestamp
	generation uint64
}

func (p *Adapter) selectionEventLocked(e xfixes.SelectionNotifyEvent) {
	if e.Window != p.window || e.Selection != p.a.clipboard || !p.clipWatching {
		return
	}
	p.clip.generation++
	p.clip.owner = e.Owner
	p.clip.timestamp = e.SelectionTimestamp
	p.clipKnown = true
	if e.Owner == p.window && p.expectOwn {
		p.expectOwn = false
	} else if p.owns {
		p.owns = false
		p.serving = nil
	}
}

// A single private window and one outstanding change provide an ordered fence.
// If an issued change times out, permanently retire the facility. Its late
// event can never acknowledge a subsequent barrier.
func (p *Adapter) barrier(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	p.barrierMu.Lock()
	defer p.barrierMu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	p.mu.Lock()
	if p.closed || p.dead || p.barrierBroken {
		p.mu.Unlock()
		return false
	}
	if p.barrierWindow == 0 {
		w, ok := p.newPrivateWindowLocked()
		if !ok {
			p.mu.Unlock()
			return false
		}
		p.barrierWindow = w
	}
	w := p.barrierWindow
	ch := make(chan struct{}, 1)
	p.barrierReply = ch
	p.mu.Unlock()
	ok := xproto.ChangePropertyChecked(p.c, xproto.PropModeReplace, w, p.a.property, xproto.AtomString, 8, 1, []byte{1}).Check() == nil
	if ok {
		select {
		case <-ch:
		case <-ctx.Done():
			ok = false
		case <-p.done:
			ok = false
		}
	}
	p.mu.Lock()
	p.barrierReply = nil
	if !ok {
		p.barrierBroken = true
	}
	p.mu.Unlock()
	return ok
}

func (p *Adapter) barrierEventLocked(e xproto.PropertyNotifyEvent) {
	if e.Window != p.barrierWindow || e.Atom != p.a.property || e.State != xproto.PropertyNewValue || p.barrierReply == nil {
		return
	}
	select {
	case p.barrierReply <- struct{}{}:
	default:
	}
}

// The caller owns the server grab. The event consumer can process queued
// notifications while the caller waits for the fence without holding p.mu.
func (p *Adapter) stampGrabbed(ctx context.Context) (selectionStamp, bool) {
	p.mu.Lock()
	watching := p.clipWatching
	p.mu.Unlock()
	if !watching || !p.barrier(ctx) {
		return selectionStamp{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.dead || !p.clipWatching {
		return selectionStamp{}, false
	}
	owner, err := selectionOwner(p.c, p.a.clipboard)
	if err != nil {
		return selectionStamp{}, false
	}
	if !p.clipKnown {
		p.clip.owner = owner
		p.clipKnown = true
	}
	return p.clip, p.clip.owner == owner
}

func (p *Adapter) stamp(ctx context.Context) (selectionStamp, bool) {
	if xproto.GrabServerChecked(p.c).Check() != nil {
		return selectionStamp{}, false
	}
	defer func() { _ = xproto.UngrabServerChecked(p.c).Check() }()
	return p.stampGrabbed(ctx)
}

// beginClipboard is called only while the explicit paste owns opMu.
func (p *Adapter) beginClipboard() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.dead || p.clipWatching || p.clipInvalid || !p.fixes {
		return false
	}
	version, err := xfixes.QueryVersion(p.c, 2, 0).Reply()
	if err != nil || version == nil || version.MajorVersion < 1 {
		return false
	}
	mask := uint32(xfixes.SelectionEventMaskSetSelectionOwner | xfixes.SelectionEventMaskSelectionWindowDestroy | xfixes.SelectionEventMaskSelectionClientClose)
	if xfixes.SelectSelectionInputChecked(p.c, p.window, p.a.clipboard, mask).Check() != nil {
		p.clipInvalid = true
		return false
	}
	p.clip = selectionStamp{}
	p.clipKnown = false
	p.clipWatching = true
	return true
}

// endClipboard fences queued notifications before another paste may subscribe.
// Failure permanently disables further subscriptions on this connection.
func (p *Adapter) endClipboard() bool {
	p.mu.Lock()
	if !p.clipWatching {
		p.mu.Unlock()
		return false
	}
	err := xfixes.SelectSelectionInputChecked(p.c, p.window, p.a.clipboard, 0).Check()
	p.clipWatching = false
	p.mu.Unlock()
	ok := err == nil && p.barrier(context.Background())
	p.mu.Lock()
	p.clip = selectionStamp{}
	p.clipKnown = false
	p.expectOwn = false
	if !ok {
		p.clipInvalid = true
	}
	p.mu.Unlock()
	// A failed unsubscribe must not leave an idle server subscription.
	if err != nil {
		p.c.Close()
	}
	return ok
}
