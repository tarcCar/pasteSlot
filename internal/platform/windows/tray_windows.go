//go:build windows

package windows

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	contract "pasteslot/internal/platform"
	winicon "pasteslot/packaging/windows"
)

const (
	wmClose        = 0x0010
	wmDestroy      = 0x0002
	wmContextMenu  = 0x007B
	wmAppTray      = 0x8001
	wmNull         = 0
	wmRButtonUp    = 0x0205
	wmLButtonUp    = 0x0202
	wmLButtonDbl   = 0x0203
	wmKeySelect    = 0x0401
	wmSelect       = 0x0400
	nimAdd         = 0
	nimDelete      = 2
	nifMessage     = 1
	nifIcon        = 2
	nifTip         = 4
	tpmRightButton = 2
	tpmReturnCmd   = 0x100
	mfString       = 0
	mfSeparator    = 0x800
	smCXSmIcon     = 49
	smCYSmIcon     = 50
	iconVersion    = 0x00030000
	trayIconID     = 1
	menuSettings   = 1001
	menuPaste      = 1002
	menuStartup    = 1003
	menuQuit       = 1004
)

type trayPoint struct{ x, y int32 }
type trayMsg struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	point          trayPoint
	private        uint32
}
type wndClassEx struct {
	size                               uint32
	style                              uint32
	wndProc                            uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	smallIcon                          uintptr
}
type notifyIconData struct {
	size             uint32
	hwnd             uintptr
	id, flags        uint32
	callbackMessage  uint32
	icon             uintptr
	tip              [128]uint16
	state, stateMask uint32
	info             [256]uint16
	timeoutOrVersion uint32
	infoTitle        [64]uint16
	infoFlags        uint32
	guid             [16]byte
	balloonIcon      uintptr
}

var (
	trayUser32             = syscall.NewLazyDLL("user32.dll")
	trayShell32            = syscall.NewLazyDLL("shell32.dll")
	trayKernel32           = syscall.NewLazyDLL("kernel32.dll")
	registerClassEx        = trayUser32.NewProc("RegisterClassExW")
	createWindowEx         = trayUser32.NewProc("CreateWindowExW")
	defWindowProc          = trayUser32.NewProc("DefWindowProcW")
	getMessage             = trayUser32.NewProc("GetMessageW")
	translateMessage       = trayUser32.NewProc("TranslateMessage")
	dispatchMessage        = trayUser32.NewProc("DispatchMessageW")
	destroyWindow          = trayUser32.NewProc("DestroyWindow")
	postMessage            = trayUser32.NewProc("PostMessageW")
	postQuitMessage        = trayUser32.NewProc("PostQuitMessage")
	createPopupMenu        = trayUser32.NewProc("CreatePopupMenu")
	appendMenu             = trayUser32.NewProc("AppendMenuW")
	trackPopupMenu         = trayUser32.NewProc("TrackPopupMenu")
	destroyMenu            = trayUser32.NewProc("DestroyMenu")
	setForegroundWindow    = trayUser32.NewProc("SetForegroundWindow")
	createIconFromResource = trayUser32.NewProc("CreateIconFromResourceEx")
	destroyIcon            = trayUser32.NewProc("DestroyIcon")
	getSystemMetrics       = trayUser32.NewProc("GetSystemMetrics")
	getCursorPos           = trayUser32.NewProc("GetCursorPos")
	unregisterClass        = trayUser32.NewProc("UnregisterClassW")
	shellNotifyIcon        = trayShell32.NewProc("Shell_NotifyIconW")
	getModuleHandle        = trayKernel32.NewProc("GetModuleHandleW")
	trayWindows            sync.Map
	trayCallback           = syscall.NewCallback(trayWindowProc)
)

// Tray owns one notification-area icon and its native message thread.
type Tray struct {
	ops      trayOperations
	events   chan contract.TrayEvent
	done     chan struct{}
	ready    chan error
	closer   *trayCloseController
	closeErr error
}

// StartTray creates one native icon and menu on a dedicated Windows message thread.
func StartTray() (*Tray, error) {
	return startTray(&win32TrayOperations{})
}

func startTray(ops trayOperations) (*Tray, error) {
	t := &Tray{events: make(chan contract.TrayEvent, 4), done: make(chan struct{}), ready: make(chan error, 1)}
	t.ops = ops
	t.closer = &trayCloseController{done: t.done, request: t.ops.requestClose, result: func() error { return t.closeErr }}
	go t.messageThread()
	if err := <-t.ready; err != nil {
		<-t.done
		return nil, err
	}
	return t, nil
}

// Events returns tray selections. Save remains omitted until its native
// acceptance is complete.
func (t *Tray) Events() <-chan contract.TrayEvent { return t.events }

// Close removes the icon and releases native resources. It is safe to repeat.
func (t *Tray) Close() error {
	return t.closer.close()
}
func (t *Tray) messageThread() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)
	defer close(t.events)
	t.closeErr = runTrayLifecycle(t.ops, func(err error) { t.ready <- err }, func(action contract.TrayAction) {
		select {
		case t.events <- contract.TrayEvent{Action: action}:
		default:
		}
	})
}

type win32TrayOperations struct {
	hwnd      uintptr
	menu      uintptr
	icon      uintptr
	instance  uintptr
	className *uint16
	data      notifyIconData
}

func (o *win32TrayOperations) createWindow() error {
	instance, _, e := getModuleHandle.Call(0)
	if instance == 0 {
		return nativeError("GetModuleHandleW", e)
	}
	className, _ := syscall.UTF16PtrFromString("PasteSlotTrayPrototypeWindow")
	wc := wndClassEx{size: uint32(unsafe.Sizeof(wndClassEx{})), wndProc: trayCallback, instance: instance, className: className}
	if r, _, e := registerClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return nativeError("RegisterClassExW", e)
	}
	hwnd, _, e := createWindowEx.Call(0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		unregisterClass.Call(uintptr(unsafe.Pointer(className)), instance)
		return nativeError("CreateWindowExW", e)
	}
	o.hwnd, o.instance, o.className = hwnd, instance, className
	return nil
}

func (o *win32TrayOperations) createMenu(dispatch func(contract.TrayAction)) error {
	menu, _, e := createPopupMenu.Call()
	if menu == 0 {
		return nativeError("CreatePopupMenu", e)
	}
	if err := appendTrayMenu(menu); err != nil {
		destroyMenu.Call(menu)
		return err
	}
	o.menu = menu
	trayWindows.Store(o.hwnd, trayWindow{menu: menu, dispatch: dispatch})
	return nil
}

func (o *win32TrayOperations) addIcon() error {
	icon, err := loadPasteSlotIcon()
	if err != nil {
		return err
	}
	o.data = notifyIconData{size: uint32(unsafe.Sizeof(notifyIconData{})), hwnd: o.hwnd, id: trayIconID, flags: nifMessage | nifIcon | nifTip, callbackMessage: wmAppTray, icon: icon}
	copy(o.data.tip[:], syscall.StringToUTF16("PasteSlot"))
	r, _, e := shellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&o.data)))
	if r == 0 {
		return errors.Join(nativeError("Shell_NotifyIconW(NIM_ADD)", e), releaseTrayIcon(icon))
	}
	o.icon = icon
	return nil
}

func loadPasteSlotIcon() (uintptr, error) {
	width, _, _ := getSystemMetrics.Call(smCXSmIcon)
	height, _, _ := getSystemMetrics.Call(smCYSmIcon)
	if width == 0 || height == 0 {
		return 0, errors.New("Windows small icon size unavailable")
	}
	data, err := winicon.Image(int(width))
	if err != nil {
		return 0, fmt.Errorf("load PasteSlot icon: %w", err)
	}
	// Windows requires a DWORD-aligned resource buffer. Keep the copied image
	// alive through the call, then own the HICON until the tray is removed.
	icon, _, e := createIconFromResource.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, iconVersion, width, height, 0)
	runtime.KeepAlive(data)
	if icon == 0 {
		return 0, nativeError("CreateIconFromResourceEx", e)
	}
	return icon, nil
}

func (o *win32TrayOperations) run() error {
	for {
		var msg trayMsg
		r, _, e := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(uint32(r)) {
		case -1:
			return nativeError("GetMessageW", e)
		case 0:
			return nil
		default:
			translateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

func (o *win32TrayOperations) requestClose() error {
	r, _, e := postMessage.Call(o.hwnd, wmClose, 0, 0)
	if r == 0 {
		return nativeError("PostMessageW(WM_CLOSE)", e)
	}
	return nil
}

func (o *win32TrayOperations) deleteIcon() error {
	r, _, e := shellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&o.data)))
	var err error
	if r == 0 {
		err = nativeError("Shell_NotifyIconW(NIM_DELETE)", e)
	}
	err = errors.Join(err, releaseTrayIcon(o.icon))
	o.icon = 0
	return err
}

func releaseTrayIcon(icon uintptr) error {
	if icon == 0 {
		return nil
	}
	if r, _, e := destroyIcon.Call(icon); r == 0 {
		return nativeError("DestroyIcon", e)
	}
	return nil
}

func (o *win32TrayOperations) destroyMenu() error {
	r, _, e := destroyMenu.Call(o.menu)
	if r == 0 {
		return nativeError("DestroyMenu", e)
	}
	o.menu = 0
	return nil
}

func (o *win32TrayOperations) destroyWindow() error {
	trayWindows.Delete(o.hwnd)
	r, _, e := destroyWindow.Call(o.hwnd)
	if r == 0 {
		return nativeError("DestroyWindow", e)
	}
	if r, _, e = unregisterClass.Call(uintptr(unsafe.Pointer(o.className)), o.instance); r == 0 {
		return nativeError("UnregisterClassW", e)
	}
	o.hwnd = 0
	return nil
}

type trayWindow struct {
	menu     uintptr
	dispatch func(contract.TrayAction)
}

func appendTrayMenu(menu uintptr) error {
	for _, item := range []struct {
		f    uint32
		id   uintptr
		text string
	}{{mfString, menuSettings, "Settings"}, {mfString, menuPaste, "Open paste popup"}, {mfSeparator, 0, ""}, {mfString, menuStartup, "Start on Login"}, {mfString, menuQuit, "Quit"}} {
		var p *uint16
		if item.text != "" {
			p, _ = syscall.UTF16PtrFromString(item.text)
		}
		r, _, e := appendMenu.Call(menu, uintptr(item.f), item.id, uintptr(unsafe.Pointer(p)))
		if r == 0 {
			return nativeError("AppendMenuW", e)
		}
	}
	return nil
}
func trayWindowProc(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
	v, ok := trayWindows.Load(hwnd)
	if !ok {
		r, _, _ := defWindowProc.Call(hwnd, uintptr(msg), w, l)
		return r
	}
	s := v.(trayWindow)
	switch msg {
	case wmAppTray:
		e := uint32(l)
		if isTrayMenuEvent(e) {
			var p trayPoint
			getCursorPos.Call(uintptr(unsafe.Pointer(&p)))
			setForegroundWindow.Call(hwnd)
			selected, _, _ := trackPopupMenu.Call(s.menu, tpmRightButton|tpmReturnCmd, uintptr(uint32(p.x)), uintptr(uint32(p.y)), 0, hwnd, 0)
			postMessage.Call(hwnd, wmNull, 0, 0)
			dispatchTrayCommand(selected, s.dispatch)
		}
		return 0
	case wmClose:
		postQuitMessage.Call(0)
		return 0
	case wmDestroy:
		postQuitMessage.Call(0)
		return 0
	}
	r, _, _ := defWindowProc.Call(hwnd, uintptr(msg), w, l)
	return r
}

func isTrayMenuEvent(event uint32) bool {
	return event == wmRButtonUp || event == wmContextMenu || event == wmLButtonUp || event == wmLButtonDbl || event == wmSelect || event == wmKeySelect
}

func trayActionForCommand(command uintptr) contract.TrayAction {
	switch command {
	case menuSettings:
		return contract.TrayOpenSettings
	case menuPaste:
		return contract.TrayOpenPaste
	case menuStartup:
		return contract.TrayToggleStartup
	case menuQuit:
		return contract.TrayQuit
	default:
		return ""
	}
}

func dispatchTrayCommand(command uintptr, dispatch func(contract.TrayAction)) {
	if action := trayActionForCommand(command); action != "" && dispatch != nil {
		dispatch(action)
	}
}

func nativeError(op string, e error) error {
	if e == syscall.Errno(0) {
		e = errors.New("native call failed without an error code")
	}
	return fmt.Errorf("%s: %w", op, e)
}
