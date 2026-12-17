//go:build linux

package linux

import (
	"bytes"
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"

	"pasteslot/internal/config"
	"pasteslot/internal/platform"
)

func TestControlMappingAndPartialInput(t *testing.T) {
	// A left Control keysym exists at 8, but only right Control at 9 is
	// assigned to ControlMask. Mapping it to another modifier is invalid.
	symbols := []uint32{0xffe3, 0xffe4, 'v'}
	mods := make([]xproto.Keycode, 8)
	mods[2] = 9
	if got := controlKey(8, 1, symbols, mods, 1); got != 9 {
		t.Fatal("right Control not selected")
	}
	mods[3] = 9
	if controlKey(8, 1, symbols, mods, 1) != 0 {
		t.Fatal("ambiguous Control accepted")
	}
	mods[3] = 0
	mods[2] = 10
	if controlKey(8, 1, symbols, mods, 1) != 0 {
		t.Fatal("non-Control accepted")
	}
	k := keyboard{first: 8, width: 1, symbols: symbols, control: 9, modMasks: map[config.Modifier]uint16{config.ModifierControl: 4}}
	changed := k
	changed.control = 8
	if k.same(changed) {
		t.Fatal("Control mapping change missed")
	}
	type input struct{ kind, code byte }
	pressC := input{xproto.KeyPress, 9}
	pressV := input{xproto.KeyPress, 10}
	releaseV := input{xproto.KeyRelease, 10}
	releaseC := input{xproto.KeyRelease, 9}
	tests := []struct {
		fail          int
		submitted, ok bool
		want          []input
	}{
		{-1, true, true, []input{pressC, pressV, releaseV, releaseC}},
		{0, false, false, []input{pressC}},
		{1, false, false, []input{pressC, pressV, releaseC}},
		{2, true, false, []input{pressC, pressV, releaseV, releaseV, releaseC}},
		{3, true, false, []input{pressC, pressV, releaseV, releaseC, releaseC}},
	}
	for _, tc := range tests {
		var got []input
		submitted, ok := sendPasteWith(k, func(kind, code byte) bool {
			i := len(got)
			got = append(got, input{kind, code})
			return i != tc.fail
		})
		if submitted != tc.submitted || ok != tc.ok || !slices.Equal(got, tc.want) {
			t.Fatalf("incorrect input cleanup at boundary %d", tc.fail)
		}
	}
}
func TestSelectionGenerationRepeatedTimestamp(t *testing.T) {
	p := Adapter{window: 42, clipWatching: true, a: atoms{clipboard: 7}}
	e := xfixes.SelectionNotifyEvent{Window: 42, Selection: 7, Owner: 9, SelectionTimestamp: 123}
	p.selectionEventLocked(e)
	first := p.clip
	p.selectionEventLocked(e)
	if p.clip.owner != first.owner || p.clip.timestamp != first.timestamp || p.clip.generation != first.generation+1 {
		t.Fatal("same timestamp lost generation")
	}
}
func TestPrivateCommitRejectsQueuedReacquisitionAndFocusChange(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if !p.beginClipboard() {
		t.Fatal("clipboard subscription unavailable")
	}
	defer p.endClipboard()
	token, err := p.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("owner unavailable")
	}
	snap, err := p.snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The same XID reacquires with new content. Do not drain adapter events
	// before commit. The server barrier must account for queued notifications.
	f.text.Store("synthetic replacement")
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("reacquisition failed")
	}
	claim, submitted, _, err := p.commitPaste(context.Background(), token, snap, "synthetic rejected")
	if claim != nil || submitted || !isFailure(err, platform.ErrStale) {
		t.Fatal("same-owner change accepted", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	v, ok := p.readSelection(ctx, f.a.clipboard, f.a.utf8)
	cancel()
	if !ok || !bytes.Equal(v.data, []byte("synthetic replacement")) {
		t.Fatal("newer selection lost")
	}
	snap, err = p.snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	screen := xproto.Setup(f.c).DefaultScreen(f.c)
	w, err := xproto.NewWindowId(f.c)
	if err != nil || xproto.CreateWindowChecked(f.c, screen.RootDepth, w, screen.Root, 250, 100, 100, 100, 0, xproto.WindowClassInputOutput, screen.RootVisual, 0, nil).Check() != nil ||
		xproto.MapWindowChecked(f.c, w).Check() != nil || xproto.SetInputFocusChecked(f.c, xproto.InputFocusParent, w, 0).Check() != nil {
		t.Fatal("alternate focus unavailable")
	}
	defer xproto.DestroyWindow(f.c, w)
	claim, submitted, _, err = p.commitPaste(context.Background(), token, snap, "synthetic rejected")
	if claim != nil || submitted || !isFailure(err, platform.ErrStale) {
		t.Fatal("changed focus accepted", err)
	}
	if owner, _ := selectionOwner(f.c, f.a.clipboard); owner != f.w {
		t.Fatal("focus failure changed clipboard")
	}
	select {
	case <-f.pasted:
		t.Fatal("unexpected input")
	default:
	}
}
func TestPrivateClosePreservesCompetingOwner(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	token, err := p.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.PasteText(context.Background(), token, "synthetic temporary")
	if err != nil {
		t.Fatal(err)
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.clipboard, 0).Check() != nil {
		t.Fatal("competing owner unavailable")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if owner, _ := selectionOwner(f.c, f.a.clipboard); owner != f.w {
		t.Fatal("shutdown cleared competing owner")
	}
	// Exercise the exact conditional release with a different owner present.
	if claimSelection(f.c, 0, f.a.clipboard, p.window) {
		t.Fatal("conditional release accepted competing owner")
	}
	if owner, _ := selectionOwner(f.c, f.a.clipboard); owner != f.w {
		t.Fatal("conditional release changed owner")
	}
}
func TestPrivateTrayStatusAndRetry(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tray := p.Tray()
	source := tray.(platform.TrayStatusSource)
	if source.Status().State != platform.TrayInactive {
		t.Fatal("initial status missing")
	}
	var attempts atomic.Int32
	p.mu.Lock()
	p.trayCtl.dock = func(host xproto.Window) bool {
		if attempts.Add(1) == 1 {
			return false
		}
		return p.dockLocked(host)
	}
	p.mu.Unlock()
	_, err = tray.Start(context.Background(), []platform.TrayAction{platform.TrayQuit})
	if err != nil || source.Status().State != platform.TrayUnavailable {
		t.Fatal("missing unavailable status", err)
	}
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.tray, 0).Check() != nil {
		t.Fatal("host unavailable")
	}
	waitState(t, func() bool { return source.Status().State == platform.TrayFailed })
	waitState(t, func() bool { return source.Status().State == platform.TrayAvailable })
	root := xproto.Setup(f.c).DefaultScreen(f.c).Root
	replacement, e := xproto.NewWindowId(f.c)
	if e != nil || xproto.CreateWindowChecked(f.c, 0, replacement, root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0, 0, nil).Check() != nil {
		t.Fatal("replacement host unavailable")
	}
	defer xproto.DestroyWindow(f.c, replacement)
	if xproto.SetSelectionOwnerChecked(f.c, replacement, f.a.tray, 0).Check() != nil {
		t.Fatal("replacement host failed")
	}
	waitState(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.tray.host == replacement && p.tray.icon != 0 })
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.tray, 0).Check() != nil {
		t.Fatal("original host restore failed")
	}
	waitState(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.tray.host == f.w && p.tray.icon != 0 })
	p.mu.Lock()
	icon := p.tray.icon
	beforeReconcile := attempts.Load()
	p.reconcileTrayLocked()
	same := p.tray.icon == icon
	p.mu.Unlock()
	if !same || attempts.Load() != beforeReconcile || beforeReconcile != 4 {
		t.Fatal("retry duplicated icon")
	}
	if xproto.SetSelectionOwnerChecked(f.c, 0, f.a.tray, 0).Check() != nil {
		t.Fatal("host release failed")
	}
	waitState(t, func() bool { return source.Status().State == platform.TrayUnavailable })
	// Leave the status channel unread through several transitions.
	if xproto.SetSelectionOwnerChecked(f.c, f.w, f.a.tray, 0).Check() != nil {
		t.Fatal("host restart failed")
	}
	waitState(t, func() bool { return source.Status().State == platform.TrayAvailable })
	p.mu.Lock()
	p.trayCtl.dock = func(xproto.Window) bool { attempts.Add(1); return false }
	p.clearTrayResourcesLocked()
	p.reconcileTrayLocked()
	p.mu.Unlock()
	waitState(t, func() bool { return source.Status().State == platform.TrayFailed })
	if err := tray.Close(); err != nil {
		t.Fatal(err)
	}
	before := attempts.Load()
	time.Sleep(250 * time.Millisecond)
	if attempts.Load() != before || source.Status().State != platform.TrayClosed {
		t.Fatal("retry survived close")
	}
	if status, ok := <-source.StatusChanges(); !ok || status.State != platform.TrayClosed {
		t.Fatal("latest status lost")
	}
	if _, ok := <-source.StatusChanges(); ok {
		t.Fatal("status stream not closed")
	}
}

func TestPrivateDelayedPasteAndCancellation(t *testing.T) {
	f := newClient(t)
	defer f.close()
	p, err := newAdapter(privateConn(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	token, err := p.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f.delayPaste.Store(int64(100 * time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type outcome struct {
		result platform.PasteResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() { r, e := p.PasteText(ctx, token, "synthetic delayed"); done <- outcome{r, e} }()
	select {
	case <-f.pressed:
		cancel()
	case <-time.After(5 * time.Second):
		t.Fatal("input not submitted")
	}
	select {
	case data := <-f.pasted:
		if !bytes.Equal(data, []byte("synthetic delayed")) {
			t.Fatal("delayed read received incorrect data")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("delayed read missed")
	}
	select {
	case r := <-done:
		if !isFailure(r.err, platform.ErrCancelled) || !r.result.TextDeliveryAmbiguous || !r.result.ClipboardRestored {
			t.Fatal("cancellation result incorrect", r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled paste did not finish")
	}
}
func TestPrivateBarrierTimeoutAndMissingEvidence(t *testing.T) {
	c := privateConn(t)
	defer c.Close()
	a, ok := makeAtoms(c)
	if !ok {
		t.Fatal("atoms unavailable")
	}
	root := xproto.Setup(c).DefaultScreen(c).Root
	// No event consumer acknowledges this barrier.
	p := &Adapter{c: c, root: root, a: a, done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if p.barrier(ctx) {
		t.Fatal("unacknowledged barrier accepted")
	}
	w := p.barrierWindow
	p.mu.Lock()
	p.barrierEventLocked(xproto.PropertyNotifyEvent{Window: w, Atom: a.property, State: xproto.PropertyNewValue})
	p.mu.Unlock()
	if w == 0 || !p.barrierBroken || p.barrier(context.Background()) || p.barrierWindow != w {
		t.Fatal("late acknowledgement reused a failed barrier")
	}
	if _, ok := p.stamp(context.Background()); ok {
		t.Fatal("missing XFixes evidence accepted")
	}
}
