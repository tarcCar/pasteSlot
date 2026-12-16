//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AppKit -framework Carbon -framework ApplicationServices -framework CoreGraphics
#include "bridge.h"
*/
import "C"

import (
	"runtime"

	"pasteslot/internal/macosprobe"
)

//export goProbeSnapshot
func goProbeSnapshot(items, types, plain, readable C.int) C.int {
	return C.int(macosprobe.ClassifySnapshot(int(items), int(types), plain != 0, readable != 0))
}

//export goProbeFresh
func goProbeFresh(before, after C.longlong) C.int {
	if macosprobe.Fresh(int64(before), int64(after)) {
		return 1
	}
	return 0
}

//export goProbeCanRestore
func goProbeCanRestore(owned, current C.longlong) C.int {
	if macosprobe.CanRestore(int64(owned), int64(current)) {
		return 1
	}
	return 0
}

func testPlainTextWrite() bool {
	return C.probeTestPlainTextWrite() != 0
}

func init() {
	runtime.LockOSThread()
}

func main() {
	defer runtime.UnlockOSThread()
	C.runProbe()
}
