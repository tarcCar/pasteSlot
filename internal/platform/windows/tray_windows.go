//go:build windows

package windows

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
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
	idiApplication = 32512
	trayIconID     = 1
	menuSample     = 1001
	menuQuit       = 1002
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
	trayUser32          = syscall.NewLazyDLL("user32.dll")
	trayShell32         = syscall.NewLazyDLL("shell32.dll")
	trayKernel32        = syscall.NewLazyDLL("kernel32.dll")
	registerClassEx     = trayUser32.NewProc("RegisterClassExW")
	createWindowEx      = trayUser32.NewProc("CreateWindowExW")
	defWindowProc       = trayUser32.NewProc("DefWindowProcW")
	getMessage          = trayUser32.NewProc("GetMessageW")
	translateMessage    = trayUser32.NewProc("TranslateMessage")
	dispatchMessage     = trayUser32.NewProc("DispatchMessageW")
	destroyWindow       = trayUser32.NewProc("DestroyWindow")
	postMessage         = trayUser32.NewProc("PostMessageW")
	postQuitMessage     = trayUser32.NewProc("PostQuitMessage")
	createPopupMenu     = trayUser32.NewProc("CreatePopupMenu")
	appendMenu          = trayUser32.NewProc("AppendMenuW")
	trackPopupMenu      = trayUser32.NewProc("TrackPopupMenu")
	destroyMenu         = trayUser32.NewProc("DestroyMenu")
	setForegroundWindow = trayUser32.NewProc("SetForegroundWindow")
	loadIcon            = trayUser32.NewProc("LoadIconW")
	getCursorPos        = trayUser32.NewProc("GetCursorPos")
	shellNotifyIcon     = trayShell32.NewProc("Shell_NotifyIconW")
	getModuleHandle     = trayKernel32.NewProc("GetModuleHandleW")
	trayWindows         sync.Map
	trayCallback        = syscall.NewCallback(trayWindowProc)
)

// TrayAction identifies an action selected from the prototype's native context menu.
type TrayAction int

const (
	TraySampleAction TrayAction = iota + 1
	TrayQuitAction
)

// Tray owns one notification-area icon and its native message thread.
type Tray struct {
	hwnd     uintptr
	events   chan TrayAction
	done     chan struct{}
	ready    chan error
	closeMu  sync.Mutex
	closing  bool
	closeErr error
}

// StartTray creates one native icon and menu on a dedicated Windows message thread.
func StartTray() (*Tray, error) {
	t := &Tray{events: make(chan TrayAction, 4), done: make(chan struct{}), ready: make(chan error, 1)}
	go t.messageThread()
	if err := <-t.ready; err != nil {
		<-t.done
		return nil, err
	}
	return t, nil
}

// Events returns sample action and quit selections.
func (t *Tray) Events() <-chan TrayAction { return t.events }

// Close removes the icon and releases native resources. It is safe to repeat.
func (t *Tray) Close() error {
	t.closeMu.Lock()
	select {
	case <-t.done:
		err := t.closeErr
		t.closeMu.Unlock()
		return err
	default:
	}
	if !t.closing {
		r, _, e := postMessage.Call(t.hwnd, wmClose, 0, 0)
		if r == 0 {
			t.closeMu.Unlock()
			return nativeError("PostMessageW(WM_CLOSE)", e)
		}
		t.closing = true
	}
	t.closeMu.Unlock()
	<-t.done
	return t.closeErr
}
func (t *Tray) messageThread() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)
	defer close(t.events)
	instance, _, e := getModuleHandle.Call(0)
	if instance == 0 {
		t.ready <- nativeError("GetModuleHandleW", e)
		return
	}
	className, _ := syscall.UTF16PtrFromString("PasteSlotTrayPrototypeWindow")
	wc := wndClassEx{size: uint32(unsafe.Sizeof(wndClassEx{})), wndProc: trayCallback, instance: instance, className: className}
	if r, _, e := registerClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		t.ready <- nativeError("RegisterClassExW", e)
		return
	}
	hwnd, _, e := createWindowEx.Call(0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		t.ready <- nativeError("CreateWindowExW", e)
		return
	}
	t.hwnd = hwnd
	menu, _, e := createPopupMenu.Call()
	if menu == 0 {
		destroyWindow.Call(hwnd)
		t.ready <- nativeError("CreatePopupMenu", e)
		return
	}
	if err := appendTrayMenu(menu); err != nil {
		destroyMenu.Call(menu)
		destroyWindow.Call(hwnd)
		t.ready <- err
		return
	}
	icon, _, e := loadIcon.Call(0, idiApplication)
	if icon == 0 {
		destroyMenu.Call(menu)
		destroyWindow.Call(hwnd)
		t.ready <- nativeError("LoadIconW", e)
		return
	}
	data := notifyIconData{size: uint32(unsafe.Sizeof(notifyIconData{})), hwnd: hwnd, id: trayIconID, flags: nifMessage | nifIcon | nifTip, callbackMessage: wmAppTray, icon: icon}
	copy(data.tip[:], syscall.StringToUTF16("PasteSlot tray prototype"))
	var iconLife trayIconLifecycle
	if err := iconLife.add(func() error {
		r, _, e := shellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&data)))
		if r == 0 {
			return nativeError("Shell_NotifyIconW(NIM_ADD)", e)
		}
		return nil
	}); err != nil {
		destroyMenu.Call(menu)
		destroyWindow.Call(hwnd)
		t.ready <- err
		return
	}
	trayWindows.Store(hwnd, trayWindow{tray: t, menu: menu, data: data})
	t.ready <- nil
	defer func() {
		trayWindows.Delete(hwnd)
		if err := iconLife.delete(func() error {
			r, _, e := shellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
			if r == 0 {
				return nativeError("Shell_NotifyIconW(NIM_DELETE)", e)
			}
			return nil
		}); err != nil && t.closeErr == nil {
			t.closeErr = err
		}
		destroyMenu.Call(menu)
		destroyWindow.Call(hwnd)
	}()
	for {
		var msg trayMsg
		r, _, e := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(uint32(r)) {
		case -1:
			t.closeErr = nativeError("GetMessageW", e)
			return
		case 0:
			return
		default:
			translateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

type trayWindow struct {
	tray *Tray
	menu uintptr
	data notifyIconData
}

func appendTrayMenu(menu uintptr) error {
	for _, item := range []struct {
		f    uint32
		id   uintptr
		text string
	}{{mfString, menuSample, "Open sample"}, {mfSeparator, 0, ""}, {mfString, menuQuit, "Quit"}} {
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
			a := trayActionForCommand(selected)
			if a != 0 {
				select {
				case s.tray.events <- a:
				default:
				}
			}
		}
		return 0
	case wmClose:
		destroyWindow.Call(hwnd)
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

func trayActionForCommand(command uintptr) TrayAction {
	switch command {
	case menuSample:
		return TraySampleAction
	case menuQuit:
		return TrayQuitAction
	default:
		return 0
	}
}

func nativeError(op string, e error) error {
	if e == syscall.Errno(0) {
		e = errors.New("native call failed without an error code")
	}
	return fmt.Errorf("%s: %w", op, e)
}
