//go:build linux

package linux

import (
	"context"

	"github.com/jezek/xgb/xproto"

	"pasteslot/internal/platform"
)

// pasteReadyLocked checks the target and keyboard without activating windows
// or asking another client to respond. The caller owns the server grab.
func (p *Adapter) pasteReadyLocked(token platform.TargetToken) bool {
	t, ok := p.targetLocked(token)
	if !ok {
		return false
	}
	k, ok := readKeyboard(p.c)
	if !ok || !p.keyboard.same(k) {
		return false
	}
	codes, ok := p.keyboard.pasteCodes()
	if !ok {
		return false
	}
	keys, err := xproto.QueryKeymap(p.c).Reply()
	if err != nil || keys == nil || !keysReleased(keys.Keys, append(p.releaseCodesLocked(), codes...)) {
		return false
	}
	focus, err := xproto.GetInputFocus(p.c).Reply()
	return err == nil && focus != nil && ancestor(p.c, focus.Focus, t.focus)
}

// commitPaste keeps the final ownership, focus and input checks in one
// server-grabbed interval. No external selection conversion is performed here.
func (p *Adapter) commitPaste(ctx context.Context, token platform.TargetToken, s snapshot, text string) (*selectionStamp, bool, bool, error) {
	fail := func(kind platform.FailureKind) error { return failure(platform.CapabilityPaste, "commit", kind) }
	if err := contextError(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return nil, false, false, err
	}
	if xproto.GrabServerChecked(p.c).Check() != nil {
		return nil, false, false, fail(platform.FailureFailed)
	}
	defer func() { _ = xproto.UngrabServerChecked(p.c).Check() }()
	current, ok := p.stampGrabbed(ctx)
	if !ok || current != s.stamp {
		return nil, false, false, fail(platform.FailureStale)
	}
	p.mu.Lock()
	if !p.pasteReadyLocked(token) {
		p.mu.Unlock()
		return nil, false, false, fail(platform.FailureStale)
	}
	if err := contextError(ctx, platform.CapabilityPaste, "paste"); err != nil {
		p.mu.Unlock()
		return nil, false, false, err
	}
	p.expectOwn = true
	if xproto.SetSelectionOwnerChecked(p.c, p.window, p.a.clipboard, 0).Check() != nil {
		p.expectOwn = false
		p.mu.Unlock()
		return nil, false, false, fail(platform.FailureFailed)
	}
	owner, err := selectionOwner(p.c, p.a.clipboard)
	if err != nil || owner != p.window {
		p.mu.Unlock()
		return nil, false, false, fail(platform.FailureFailed)
	}
	p.owns = true
	p.serving = []byte(text)
	p.mu.Unlock()
	claim, ok := p.stampGrabbed(ctx)
	if !ok || claim.owner != p.window {
		// No other client can run while this connection holds the server.
		p.mu.Lock()
		if owner, err := selectionOwner(p.c, p.a.clipboard); err == nil && owner == p.window {
			_ = p.restoreGrabbedLocked(s)
		}
		p.mu.Unlock()
		return nil, false, false, fail(platform.FailureFailed)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := contextError(ctx, platform.CapabilityPaste, "paste"); err != nil {
		return &claim, false, false, err
	}
	if !p.pasteReadyLocked(token) {
		return &claim, false, false, fail(platform.FailureStale)
	}
	submitted, sent := sendPaste(p.c, p.keyboard)
	if !sent {
		return &claim, submitted, false, fail(platform.FailureFailed)
	}
	return &claim, submitted, true, nil
}
