//go:build linux

package linux

import (
	"context"
	"time"

	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

// A timestamp can repeat within one server millisecond. The local generation
// counts every XFixes notification, including same-window reacquisition.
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
		// An unexpected notification can represent reacquisition by another
		// client even when the owner window is unchanged.
		p.owns = false
		p.serving = nil
	}
}

// barrier waits for the single event consumer to process all events preceding
// this property change. A fresh window prevents a late acknowledgement from
// satisfying a later barrier. It can run while this connection owns a server grab.
func (p *Adapter) barrier(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	p.mu.Lock()
	if p.closed || p.dead {
		p.mu.Unlock()
		return false
	}
	w, err := xproto.NewWindowId(p.c)
	if err != nil || xproto.CreateWindowChecked(p.c, 0, w, p.root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check() != nil {
		p.mu.Unlock()
		return false
	}
	ch := make(chan struct{}, 1)
	p.barriers[w] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.barriers, w)
		if !p.closed && !p.dead {
			_ = xproto.DestroyWindowChecked(p.c, w).Check()
		}
		p.mu.Unlock()
	}()
	if xproto.ChangePropertyChecked(p.c, xproto.PropModeReplace, w, p.a.property, xproto.AtomString, 8, 1, []byte{1}).Check() != nil {
		return false
	}
	select {
	case <-ch:
		return true
	case <-ctx.Done():
		return false
	case <-p.done:
		return false
	}
}
func (p *Adapter) barrierEventLocked(e xproto.PropertyNotifyEvent) {
	if e.Atom != p.a.property || e.State != xproto.PropertyNewValue {
		return
	}
	if ch := p.barriers[e.Window]; ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// The caller owns the server grab. The barrier does not hold p.mu, so the
// event consumer can process queued XFixes notifications.
func (p *Adapter) stampGrabbed(ctx context.Context) (selectionStamp, bool) {
	if !p.clipWatching || !p.barrier(ctx) {
		return selectionStamp{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.dead {
		return selectionStamp{}, false
	}
	owner, err := selectionOwner(p.c, p.a.clipboard)
	if err != nil {
		return selectionStamp{}, false
	}
	if !p.clipKnown {
		// Subscription preceded this server-grabbed initial observation.
		p.clip.owner = owner
		p.clipKnown = true
	}
	return p.clip, p.clip.owner == owner
}
func (p *Adapter) stamp(ctx context.Context) (selectionStamp, bool) {
	if !p.clipWatching || xproto.GrabServerChecked(p.c).Check() != nil {
		return selectionStamp{}, false
	}
	defer func() { _ = xproto.UngrabServerChecked(p.c).Check() }()
	return p.stampGrabbed(ctx)
}
func (p *Adapter) watchClipboard() bool {
	if !p.fixes {
		return false
	}
	version, err := xfixes.QueryVersion(p.c, 2, 0).Reply()
	if err != nil || version == nil || version.MajorVersion < 1 {
		return false
	}
	mask := uint32(xfixes.SelectionEventMaskSetSelectionOwner | xfixes.SelectionEventMaskSelectionWindowDestroy | xfixes.SelectionEventMaskSelectionClientClose)
	return xfixes.SelectSelectionInputChecked(p.c, p.window, p.a.clipboard, mask).Check() == nil
}
