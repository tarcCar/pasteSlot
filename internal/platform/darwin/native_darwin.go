//go:build darwin && cgo

package darwin

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AppKit -framework Carbon -framework ApplicationServices -framework CoreGraphics
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"

	"pasteslot/internal/platform"
)

type nativeBackend struct {
	state  *C.ps_state
	handle cgo.Handle
}

func newBackend(a *Adapter) backend {
	h := cgo.NewHandle(a)
	s := C.ps_create(C.uintptr_t(h))
	if s == nil {
		h.Delete()
		return nil
	}
	return &nativeBackend{s, h}
}

//export goMacHot
func goMacHot(handle C.uintptr_t, id C.uint32_t, pid C.int32_t, launch C.double) {
	a := cgo.Handle(handle).Value().(*Adapter)
	a.hotEvent(uint32(id), process{int32(pid), float64(launch)})
}

//export goMacTray
func goMacTray(handle C.uintptr_t, id C.uint32_t) {
	cgo.Handle(handle).Value().(*Adapter).trayEvent(uint32(id))
}
func nativeError(c platform.Capability, op string, status C.int) error {
	if status == 0 {
		return nil
	}
	kind := platform.FailureFailed
	if status == 1 {
		kind = platform.FailureConflict
	}
	return failure(c, op, kind)
}
func (n *nativeBackend) register(id, key, mods uint32) error {
	return nativeError(platform.CapabilityHotkeys, "register", C.ps_register(n.state, C.uint32_t(id), C.uint32_t(key), C.uint32_t(mods)))
}
func (n *nativeBackend) unregister(id uint32) error {
	return nativeError(platform.CapabilityHotkeys, "unregister", C.ps_unregister(n.state, C.uint32_t(id)))
}
func (n *nativeBackend) startTray(mask uint32) error {
	return nativeError(platform.CapabilityTray, "start", C.ps_start_tray(n.state, C.uint32_t(mask)))
}
func (n *nativeBackend) stopTray() error {
	return nativeError(platform.CapabilityTray, "stop", C.ps_stop_tray(n.state))
}
func (n *nativeBackend) permissions(request bool) Permissions {
	var trusted, posting, ask C.int
	if request {
		ask = 1
	}
	C.ps_permissions(ask, &trusted, &posting)
	return Permissions{trusted != 0, posting != 0}
}
func (n *nativeBackend) front() (process, bool) {
	var p C.ps_process
	if C.ps_front(&p) == 0 {
		return process{}, false
	}
	return process{int32(p.pid), float64(p.launch)}, true
}
func (n *nativeBackend) activate(p process) bool {
	return C.ps_activate(C.ps_process{pid: C.int32_t(p.pid), launch: C.double(p.launch)}) != 0
}
func (n *nativeBackend) readBoard() (snapshot, error) {
	var s C.ps_snapshot
	if C.ps_read_board(&s) == 0 {
		return snapshot{}, failure(platform.CapabilityPaste, "snapshot", platform.FailureClipboardNotPreservable)
	}
	if s.bytes != nil {
		defer C.free(unsafe.Pointer(s.bytes))
	}
	var text string
	if s.length > 0 {
		text = C.GoStringN(s.bytes, C.int(s.length))
	}
	return snapshot{text, s.present != 0, int64(s.count)}, nil
}
func (n *nativeBackend) writeBoard(expected int64, text string, present bool) (int64, error) {
	var bytes *C.char
	if len(text) > 0 {
		bytes = (*C.char)(C.CBytes([]byte(text)))
		defer C.free(unsafe.Pointer(bytes))
	}
	var flag C.int
	if present {
		flag = 1
	}
	var written C.int64_t
	status := C.ps_write_board(C.int64_t(expected), bytes, C.size_t(len(text)), flag, &written)
	if status != 0 {
		if status == 1 {
			return int64(written), failure(platform.CapabilityPaste, "write", platform.FailureStale)
		}
		return int64(written), failure(platform.CapabilityPaste, "write", platform.FailureFailed)
	}
	return int64(written), nil
}
func (n *nativeBackend) pasteKey() (uint16, bool) {
	var characters [128]C.uint16_t
	if C.ps_command_characters(&characters[0]) == 0 {
		return 0, false
	}
	var translated [128]uint16
	for i, character := range characters {
		translated[i] = uint16(character)
	}
	return pasteKeyForLayout(translated)
}
func (n *nativeBackend) postPaste(p process, count int64, key uint16) bool {
	return C.ps_post_paste(C.ps_process{pid: C.int32_t(p.pid), launch: C.double(p.launch)}, C.int64_t(count), C.uint16_t(key)) != 0
}
func (n *nativeBackend) close() { C.ps_destroy(n.state); n.handle.Delete() }
