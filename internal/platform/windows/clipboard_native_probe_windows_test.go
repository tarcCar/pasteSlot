//go:build windows && pasteslot_native_clipboard_probe

package windows

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"reflect"

	"pasteslot/internal/platform"
	"runtime"
	"testing"
	"time"
	"unsafe"

	winapi "golang.org/x/sys/windows"
)

// Run in its own test process with -run '^TestIsolatedNativeClipboard$'.
func TestIsolatedNativeClipboard(t *testing.T) {
	if flag.Lookup("test.run").Value.String() != "^TestIsolatedNativeClipboard$" {
		t.Skip("run this probe by itself in an elevated test process")
	}
	runtime.LockOSThread()
	// The OS thread stays locked until this dedicated test process exits.
	const createOnly = 1
	const maximumAllowed = 0x02000000
	const uoiFlags = 1
	const wsfVisible = 1
	type userObjectFlags struct {
		inherit, reserved, flags uint32
	}

	oldStation, _, err := user32Paste.NewProc("GetProcessWindowStation").Call()
	if oldStation == 0 {
		t.Fatalf("get original station: %v", err)
	}
	stationName, _ := winapi.UTF16PtrFromString(fmt.Sprintf("PasteSlotProbe-%d-%d", os.Getpid(), time.Now().UnixNano()))
	station, _, err := user32Paste.NewProc("CreateWindowStationW").Call(uintptr(unsafe.Pointer(stationName)), createOnly, maximumAllowed, 0)
	if station == 0 {
		t.Fatalf("create private window station: %v", err)
	}
	defer user32Paste.NewProc("CloseWindowStation").Call(station)
	setStation := user32Paste.NewProc("SetProcessWindowStation")
	if ok, _, err := setStation.Call(station); ok == 0 {
		t.Fatalf("assign private window station: %v", err)
	}
	defer setStation.Call(oldStation)
	currentStation, _, err := user32Paste.NewProc("GetProcessWindowStation").Call()
	if currentStation == 0 || currentStation == oldStation {
		t.Fatalf("private station verification failed: %v", err)
	}
	var flags userObjectFlags
	var needed uint32
	ok, _, err := user32Paste.NewProc("GetUserObjectInformationW").Call(currentStation, uoiFlags,
		uintptr(unsafe.Pointer(&flags)), unsafe.Sizeof(flags), uintptr(unsafe.Pointer(&needed)))
	if ok == 0 || flags.flags&wsfVisible != 0 {
		t.Fatalf("station is not confirmed private and noninteractive: %v", err)
	}
	name, _ := winapi.UTF16PtrFromString("PasteSlotClipboardProbe")
	desktop, _, err := user32Paste.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x0083, 0)
	if desktop == 0 {
		t.Fatalf("create private desktop: %v", err)
	}
	defer user32Paste.NewProc("CloseDesktop").Call(desktop)
	if ok, _, err := user32Paste.NewProc("SetThreadDesktop").Call(desktop); ok == 0 {
		t.Fatalf("assign private desktop: %v", err)
	}

	paste := nativePasteOps{}
	owner, closeOwner, err := paste.createClipboardOwner()
	if err != nil {
		t.Fatal(err)
	}
	defer closeOwner()

	publish := func(window uintptr, contents clipboardContents) {
		t.Helper()
		if err := openClipboard(window); err != nil {
			t.Fatal(err)
		}
		err := contents.restore()
		closeErr := closePasteClipboard()
		if err != nil || closeErr != nil {
			t.Fatalf("publish fixture: %v, close: %v", err, closeErr)
		}
	}
	read := func(window uintptr) clipboardContents {
		t.Helper()
		if err := openClipboard(window); err != nil {
			t.Fatal(err)
		}
		contents, err := readTextClipboardContents()
		closeErr := closePasteClipboard()
		if err != nil || closeErr != nil {
			t.Fatalf("snapshot fixture: %v, close: %v", err, closeErr)
		}
		return contents
	}
	roundTrip := func(want clipboardContents) {
		t.Helper()
		snapshot, err := paste.snapshotAndWrite(owner, "synthetic\npaste")
		if err != nil || !reflect.DeepEqual(snapshot.contents, want) {
			t.Fatalf("snapshot mismatch: %v", err)
		}
		if err := openClipboard(owner); err != nil {
			t.Fatal(err)
		}
		got, readErr := readUnicodeClipboard()
		closeErr := closePasteClipboard()
		if got != "synthetic\r\npaste" || readErr != nil || closeErr != nil {
			t.Fatalf("temporary Windows clipboard text differs: read=%v, close=%v", readErr, closeErr)
		}
		if restored, err := paste.restore(owner, snapshot); !restored || err != nil {
			t.Fatalf("restore: restored=%t, err=%v", restored, err)
		}
		if !reflect.DeepEqual(read(owner), want) {
			t.Fatal("restored clipboard formats or payload differ")
		}
	}

	if contents := read(owner); len(contents) != 0 {
		t.Fatal("private station clipboard did not start empty")
	}
	roundTrip(nil)

	publish(owner, clipboardContents{pasteClipboardPayload("original caf\u00e9")})
	unicodeOnly := read(owner)
	if len(unicodeOnly) < 2 {
		t.Fatal("expected synthesized clipboard formats")
	}
	roundTrip(unicodeOnly)

	publish(owner, clipboardContents{
		pasteClipboardPayload("original Unicode fixture"),
		{format: cfText, data: []byte("independent ANSI fixture\x00")},
		{format: cfOEMText, data: []byte("independent OEM fixture\x00")},
	})
	roundTrip(read(owner))

	snapshot, err := paste.snapshotAndWrite(owner, "temporary fixture")
	if err != nil {
		t.Fatal(err)
	}
	other, closeOther, err := paste.createClipboardOwner()
	if err != nil {
		t.Fatal(err)
	}
	defer closeOther()
	publish(other, clipboardContents{pasteClipboardPayload("newer data fixture")})
	before := clipboardSequence()
	newer := read(other)
	if restored, err := paste.restore(owner, snapshot); restored || err != nil {
		t.Fatalf("paste restored over a newer clipboard owner: restored=%t, err=%v", restored, err)
	}
	if clipboardSequence() != before || !reflect.DeepEqual(read(other), newer) {
		t.Fatal("newer clipboard data changed")
	}

	formatName, _ := winapi.UTF16PtrFromString("PasteSlotProbeUnsupportedFormat")
	custom, _, err := user32Paste.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(formatName)))
	if custom == 0 {
		t.Fatal(err)
	}
	publish(other, clipboardContents{{format: custom, data: []byte{1}}})
	before = clipboardSequence()
	if _, err := paste.snapshotAndWrite(owner, "temporary fixture"); !errors.Is(err, platform.ErrClipboardNotPreservable) {
		t.Fatalf("expected unsupported clipboard error, got %v", err)
	}
	if clipboardSequence() != before {
		t.Fatal("unsupported clipboard was changed")
	}
}
