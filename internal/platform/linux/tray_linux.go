//go:build linux

package linux

import (
	"context"
	"encoding/binary"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"

	"pasteslot/internal/platform"
)

type trayState struct {
	icon, menu, host, previous xproto.Window
	iconID, menuID             xproto.Window
	menuExists                 bool
	gc, gcID                   xproto.Gcontext
	font, fontID               xproto.Font
	actions                    []platform.TrayAction
	selected                   int
}

func actionLabel(action platform.TrayAction) (string, bool) {
	switch action {
	case platform.TrayOpenSettings:
		return "Open Settings", true
	case platform.TrayOpenPaste:
		return "Open Paste", true
	case platform.TrayOpenSave:
		return "Open Save", true
	case platform.TrayQuit:
		return "Quit", true
	default:
		return "", false
	}
}
func trayActions(actions []platform.TrayAction) ([]platform.TrayAction, bool) {
	seen := make(map[platform.TrayAction]bool)
	var out []platform.TrayAction
	for _, a := range actions {
		if _, ok := actionLabel(a); !ok || seen[a] {
			return nil, false
		}
		seen[a] = true
		out = append(out, a)
	}
	return out, len(out) > 0
}

type trayControl struct {
	status               platform.TrayStatus
	changes              chan platform.TrayStatus
	closed               bool
	retry                *time.Timer
	generation           uint64
	attempts             int
	host                 xproto.Window
	docking, menuPending bool
	menuGeneration       uint64
	newWindowID          func() (xproto.Window, bool)
	// Optional test seam for simulating a transient docking failure.
	dock func(xproto.Window) bool
}

func newTrayControl() trayControl {
	s := platform.TrayStatus{State: platform.TrayInactive}
	ch := make(chan platform.TrayStatus, 1)
	ch <- s
	return trayControl{status: s, changes: ch}
}
func (h trayHandle) Status() platform.TrayStatus {
	h.p.mu.Lock()
	defer h.p.mu.Unlock()
	return h.p.trayCtl.status
}
func (h trayHandle) StatusChanges() <-chan platform.TrayStatus { return h.p.trayCtl.changes }
func (p *Adapter) trayStatusLocked(state platform.TrayState, kind platform.FailureKind) {
	t := &p.trayCtl
	s := platform.TrayStatus{State: state, Failure: kind}
	if t.closed || t.status == s {
		return
	}
	t.status = s
	select {
	case <-t.changes:
	default:
	}
	select {
	case t.changes <- s:
	default:
	}
}
func (p *Adapter) finishTrayStatusLocked(state platform.TrayState, kind platform.FailureKind) {
	t := &p.trayCtl
	if t.closed {
		return
	}
	p.trayStatusLocked(state, kind)
	t.closed = true
	close(t.changes)
}
func (p *Adapter) cancelTrayRetryLocked() {
	t := &p.trayCtl
	t.generation++
	t.docking = false
	if t.retry != nil {
		t.retry.Stop()
		t.retry = nil
	}
}
func (p *Adapter) scheduleTrayRetryLocked() {
	t := &p.trayCtl
	if t.retry != nil || t.attempts >= 5 || p.closed || p.dead || p.trayClosed {
		return
	}
	delay := 100 * time.Millisecond << t.attempts
	t.attempts++
	generation := t.generation
	t.retry = time.AfterFunc(delay, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if generation != t.generation || p.closed || p.dead || p.trayClosed || !p.trayStarted {
			return
		}
		t.retry = nil
		p.reconcileTrayLocked()
	})
}
func (p *Adapter) reconcileTrayLocked() {
	t := &p.trayCtl
	host, err := selectionOwner(p.c, p.a.tray)
	if err != nil {
		p.trayStatusLocked(platform.TrayFailed, platform.FailureFailed)
		p.scheduleTrayRetryLocked()
		return
	}
	if host != t.host {
		p.cancelTrayRetryLocked()
		t.host = host
		t.attempts = 0
	}
	if host != 0 && p.tray.host == host && p.tray.icon != 0 {
		p.trayStatusLocked(platform.TrayAvailable, "")
		return
	}
	actions := p.tray.actions
	p.clearTrayResourcesLocked()
	p.tray.actions = actions
	if host == 0 {
		p.trayStatusLocked(platform.TrayUnavailable, platform.FailureUnsupported)
		return
	}
	if t.docking {
		return
	}
	if p.tray.iconID == 0 {
		p.finishDockLocked(host)
		return
	}
	// A destroyed XID can be reused only after earlier destroy/input events
	// have crossed the event fence. The event consumer cannot wait on it.
	t.docking = true
	generation := t.generation
	go func() {
		ok := p.barrier(context.Background())
		p.mu.Lock()
		defer p.mu.Unlock()
		if generation != t.generation || p.closed || p.dead || p.trayClosed {
			return
		}
		t.docking = false
		current, err := selectionOwner(p.c, p.a.tray)
		if !ok || err != nil || current != host {
			p.trayStatusLocked(platform.TrayFailed, platform.FailureFailed)
			p.scheduleTrayRetryLocked()
			return
		}
		p.finishDockLocked(host)
	}()
}
func (h trayHandle) Start(ctx context.Context, actions []platform.TrayAction) (<-chan platform.TrayEvent, error) {
	p := h.p
	if err := contextError(ctx, platform.CapabilityTray, "start"); err != nil {
		return nil, err
	}
	list, ok := trayActions(actions)
	if !ok {
		return nil, failure(platform.CapabilityTray, "start", platform.FailureUnsupported)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.dead || p.trayClosed {
		return nil, failure(platform.CapabilityTray, "start", platform.FailureUnsupported)
	}
	if p.trayStarted {
		return nil, failure(platform.CapabilityTray, "start", platform.FailureConflict)
	}
	if !p.fixes {
		p.trayStatusLocked(platform.TrayFailed, platform.FailureUnsupported)
		return nil, failure(platform.CapabilityTray, "notifications", platform.FailureUnsupported)
	}
	version, err := xfixes.QueryVersion(p.c, 2, 0).Reply()
	if err != nil || version == nil || version.MajorVersion < 1 {
		p.trayStatusLocked(platform.TrayFailed, platform.FailureUnsupported)
		return nil, failure(platform.CapabilityTray, "notifications", platform.FailureUnsupported)
	}
	mask := uint32(xfixes.SelectionEventMaskSetSelectionOwner | xfixes.SelectionEventMaskSelectionWindowDestroy | xfixes.SelectionEventMaskSelectionClientClose)
	if xfixes.SelectSelectionInputChecked(p.c, p.window, p.a.tray, mask).Check() != nil {
		p.trayStatusLocked(platform.TrayFailed, platform.FailureFailed)
		return nil, failure(platform.CapabilityTray, "notifications", platform.FailureFailed)
	}
	p.tray.actions = list
	p.trayEvents = make(chan platform.TrayEvent, 16)
	p.trayStarted = true
	p.reconcileTrayLocked()
	return p.trayEvents, nil
}
func (p *Adapter) finishDockLocked(host xproto.Window) {
	t := &p.trayCtl
	dock := p.dockLocked
	if t.dock != nil {
		dock = t.dock
	}
	if !dock(host) {
		actions := p.tray.actions
		p.clearTrayResourcesLocked()
		p.tray.actions = actions
		p.trayStatusLocked(platform.TrayFailed, platform.FailureFailed)
		p.scheduleTrayRetryLocked()
		return
	}
	p.cancelTrayRetryLocked()
	t.attempts = 0
	p.trayStatusLocked(platform.TrayAvailable, "")
}

func (p *Adapter) newTrayWindowIDLocked() (xproto.Window, bool) {
	if p.trayCtl.newWindowID != nil {
		return p.trayCtl.newWindowID()
	}
	w, err := xproto.NewWindowId(p.c)
	return w, err == nil
}

func (p *Adapter) dockLocked(host xproto.Window) bool {
	if host == 0 || p.tray.icon != 0 {
		return false
	}
	screen := xproto.Setup(p.c).DefaultScreen(p.c)
	if screen == nil {
		return false
	}
	if p.tray.iconID == 0 {
		w, ok := p.newTrayWindowIDLocked()
		if !ok {
			return false
		}
		p.tray.iconID = w
	}
	w := p.tray.iconID
	mask := uint32(xproto.EventMaskExposure | xproto.EventMaskButtonPress | xproto.EventMaskStructureNotify)
	if xproto.CreateWindowChecked(p.c, screen.RootDepth, w, p.root, 0, 0, 24, 24, 0, xproto.WindowClassInputOutput, screen.RootVisual,
		xproto.CwBackPixel|xproto.CwEventMask, []uint32{screen.WhitePixel, mask}).Check() != nil {
		return false
	}
	p.tray.icon = w
	name, ok := intern(p.c, "WM_NAME")
	label := []byte("PasteSlot")
	info := make([]byte, 8)
	binary.LittleEndian.PutUint32(info[4:], 1)
	if !ok || xproto.ChangePropertyChecked(p.c, xproto.PropModeReplace, w, name, xproto.AtomString, 8, uint32(len(label)), label).Check() != nil ||
		xproto.ChangePropertyChecked(p.c, xproto.PropModeReplace, w, p.a.xembedInfo, p.a.xembedInfo, 32, 2, info).Check() != nil {
		return false
	}
	if p.tray.font == 0 {
		if p.tray.fontID == 0 {
			id, err := xproto.NewFontId(p.c)
			if err != nil {
				return false
			}
			p.tray.fontID = id
		}
		if xproto.OpenFontChecked(p.c, p.tray.fontID, 5, "fixed").Check() != nil {
			return false
		}
		p.tray.font = p.tray.fontID
	}
	if p.tray.gc == 0 {
		if p.tray.gcID == 0 {
			id, err := xproto.NewGcontextId(p.c)
			if err != nil {
				return false
			}
			p.tray.gcID = id
		}
		if xproto.CreateGCChecked(p.c, p.tray.gcID, xproto.Drawable(p.root), xproto.GcForeground|xproto.GcBackground|xproto.GcFont,
			[]uint32{screen.BlackPixel, screen.WhitePixel, uint32(p.tray.font)}).Check() != nil {
			return false
		}
		p.tray.gc = p.tray.gcID
	}
	msg := xproto.ClientMessageEvent{Format: 32, Window: host, Type: p.a.trayOpcode,
		Data: xproto.ClientMessageDataUnionData32New([]uint32{0, 0, uint32(w), 0, 0})}
	if xproto.SendEventChecked(p.c, false, host, 0, string(msg.Bytes())).Check() != nil || xproto.MapWindowChecked(p.c, w).Check() != nil {
		return false
	}
	p.tray.host = host
	return true
}
func (p *Adapter) closeMenuLocked() {
	t := &p.tray
	if t.menu == 0 {
		return
	}
	r, err := xproto.GetInputFocus(p.c).Reply()
	if err == nil && r != nil && r.Focus == t.menu && t.previous > 1 {
		attr, err := xproto.GetWindowAttributes(p.c, t.previous).Reply()
		if err == nil && attr != nil && attr.MapState == xproto.MapStateViewable {
			_ = xproto.SetInputFocusChecked(p.c, xproto.InputFocusParent, t.previous, 0).Check()
		}
	}
	_ = xproto.UnmapWindowChecked(p.c, t.menu).Check()
	t.menu, t.previous = 0, 0
}

// Retain the allocated IDs, font and GC across host changes. The host may
// destroy the icon, so redocking recreates it only after an event fence.
func (p *Adapter) clearTrayResourcesLocked() {
	p.trayCtl.menuGeneration++
	p.trayCtl.menuPending = false
	p.closeMenuLocked()
	if p.tray.icon != 0 {
		_ = xproto.DestroyWindowChecked(p.c, p.tray.icon).Check()
	}
	p.tray.icon, p.tray.host = 0, 0
}

func (p *Adapter) destroyTrayResourcesLocked() {
	p.clearTrayResourcesLocked()
	t := &p.tray
	if t.menuExists {
		_ = xproto.DestroyWindowChecked(p.c, t.menuID).Check()
	}
	if t.gc != 0 {
		_ = xproto.FreeGCChecked(p.c, t.gc).Check()
	}
	if t.font != 0 {
		_ = xproto.CloseFontChecked(p.c, t.font).Check()
	}
	p.tray = trayState{}
}
func (p *Adapter) closeTrayLocked() {
	if p.trayClosed {
		return
	}
	p.trayClosed = true
	p.cancelTrayRetryLocked()
	if p.trayStarted {
		_ = xfixes.SelectSelectionInputChecked(p.c, p.window, p.a.tray, 0).Check()
		p.destroyTrayResourcesLocked()
	}
	if p.trayEvents != nil {
		close(p.trayEvents)
		p.trayEvents = nil
	}
	p.finishTrayStatusLocked(platform.TrayClosed, "")
}
func (h trayHandle) Close() error {
	h.p.mu.Lock()
	defer h.p.mu.Unlock()
	h.p.closeTrayLocked()
	return nil
}

// Menu reuse is fenced outside the event consumer. Earlier input and focus
// events for the unmapped menu are drained before it becomes visible again.
func (p *Adapter) openMenuLocked(x, y int16) {
	if p.tray.menu != 0 {
		p.closeMenuLocked()
		return
	}
	ctl := &p.trayCtl
	if ctl.menuPending || p.tray.icon == 0 {
		return
	}
	ctl.menuPending = true
	generation, icon := ctl.menuGeneration, p.tray.icon
	go func() {
		ok := p.barrier(context.Background())
		p.mu.Lock()
		defer p.mu.Unlock()
		if generation != ctl.menuGeneration || p.closed || p.dead || p.trayClosed || p.tray.icon != icon {
			return
		}
		ctl.menuPending = false
		if !ok {
			p.trayStatusLocked(platform.TrayFailed, platform.FailureFailed)
			return
		}
		p.showMenuLocked(x, y)
	}()
}

func (p *Adapter) showMenuLocked(x, y int16) {
	t := &p.tray
	if t.menu != 0 {
		p.closeMenuLocked()
		return
	}
	r, err := xproto.GetInputFocus(p.c).Reply()
	if err != nil || r == nil || r.Focus <= 1 || r.Focus == t.icon {
		return
	}
	screen := xproto.Setup(p.c).DefaultScreen(p.c)
	width, height := uint16(130), uint16(24*len(t.actions))
	if int(x)+int(width) > int(screen.WidthInPixels) {
		x = int16(int(screen.WidthInPixels) - int(width))
	}
	if int(y)+int(height) > int(screen.HeightInPixels) {
		y = int16(int(screen.HeightInPixels) - int(height))
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if t.menuID == 0 {
		w, ok := p.newTrayWindowIDLocked()
		if !ok {
			return
		}
		t.menuID = w
	}
	w := t.menuID
	if !t.menuExists {
		mask := uint32(xproto.EventMaskExposure | xproto.EventMaskButtonPress | xproto.EventMaskKeyPress | xproto.EventMaskFocusChange | xproto.EventMaskStructureNotify)
		if xproto.CreateWindowChecked(p.c, screen.RootDepth, w, p.root, x, y, width, height, 1, xproto.WindowClassInputOutput, screen.RootVisual,
			xproto.CwBackPixel|xproto.CwOverrideRedirect|xproto.CwEventMask, []uint32{screen.WhitePixel, 1, mask}).Check() != nil {
			return
		}
		t.menuExists = true
	} else {
		if xproto.ConfigureWindowChecked(p.c, w, xproto.ConfigWindowX|xproto.ConfigWindowY,
			[]uint32{uint32(int32(x)), uint32(int32(y))}).Check() != nil {
			return
		}
	}
	if xproto.MapWindowChecked(p.c, w).Check() != nil || xproto.SetInputFocusChecked(p.c, xproto.InputFocusParent, w, 0).Check() != nil {
		_ = xproto.UnmapWindowChecked(p.c, w).Check()
		return
	}
	t.menu, t.previous, t.selected = w, r.Focus, 0
}
func (p *Adapter) drawMenuLocked() {
	t := &p.tray
	if t.menu == 0 || t.gc == 0 {
		return
	}
	for i, a := range t.actions {
		label, _ := actionLabel(a)
		if i == t.selected {
			label = "> " + label
		} else {
			label = "  " + label
		}
		_ = xproto.ImageText8Checked(p.c, byte(len(label)), xproto.Drawable(t.menu), t.gc, 5, int16(17+24*i), label).Check()
	}
}
func (p *Adapter) selectTrayLocked(index int) {
	if index < 0 || index >= len(p.tray.actions) {
		return
	}
	a := p.tray.actions[index]
	p.closeMenuLocked()
	if p.trayEvents != nil {
		select {
		case p.trayEvents <- platform.TrayEvent{Action: a}:
		default:
		}
	}
}
func (p *Adapter) trayKeyLocked(e xproto.KeyPressEvent) {
	t := &p.tray
	if t.menu == 0 || e.Event != t.menu {
		return
	}
	sym := func(s uint32) bool {
		code, ok := resolve(p.keyboard.first, p.keyboard.width, p.keyboard.symbols, s)
		return ok && byte(e.Detail) == code
	}
	switch {
	case sym(0xff1b):
		p.closeMenuLocked()
	case sym(0xff52):
		t.selected = (t.selected + len(t.actions) - 1) % len(t.actions)
		p.drawMenuLocked()
	case sym(0xff54):
		t.selected = (t.selected + 1) % len(t.actions)
		p.drawMenuLocked()
	case sym(0xff0d):
		p.selectTrayLocked(t.selected)
	}
}
func (p *Adapter) trayDestroyLocked(w xproto.Window) {
	if w != 0 && w == p.tray.menuID {
		p.tray.menuExists = false
		p.tray.menu, p.tray.previous = 0, 0
	}
	if w == p.tray.icon && w != 0 {
		p.tray.icon, p.tray.host = 0, 0
		if p.trayStarted && !p.trayClosed {
			p.trayStatusLocked(platform.TrayFailed, platform.FailureFailed)
			p.scheduleTrayRetryLocked()
		}
	}
}

func (p *Adapter) trayEventLocked(ev xgb.Event) {
	t := &p.tray
	switch e := ev.(type) {
	case xfixes.SelectionNotifyEvent:
		if e.Selection == p.a.tray && p.trayStarted && !p.trayClosed {
			p.reconcileTrayLocked()
		}
	case xproto.ExposeEvent:
		if e.Count != 0 || t.gc == 0 {
			return
		}
		if e.Window == t.icon {
			_ = xproto.ImageText8Checked(p.c, 1, xproto.Drawable(t.icon), t.gc, 8, 16, "P").Check()
		}
		if e.Window == t.menu {
			p.drawMenuLocked()
		}
	case xproto.ButtonPressEvent:
		if e.Event == t.icon && t.icon != 0 {
			p.openMenuLocked(e.RootX, e.RootY)
		}
		if e.Event == t.menu && t.menu != 0 {
			p.selectTrayLocked(int(e.EventY) / 24)
		}
	case xproto.FocusOutEvent:
		if e.Event == t.menu && t.menu != 0 {
			focus, err := xproto.GetInputFocus(p.c).Reply()
			if err == nil && focus != nil && focus.Focus != t.menu {
				p.closeMenuLocked()
			}
		}
	}
}

var _ platform.TrayStatusSource = trayHandle{}
