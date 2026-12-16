package main

import (
	"encoding/binary"
	"testing"
)

func TestVerifyResources(t *testing.T) {
	// Root -> type -> name -> language -> data entry.
	data := make([]byte, 160)
	put16 := func(off int, v uint16) { binary.LittleEndian.PutUint16(data[off:], v) }
	put32 := func(off int, v uint32) { binary.LittleEndian.PutUint32(data[off:], v) }
	put16(14, 3)
	for i, id := range []uint32{3, 14, 16} {
		put32(16+i*8, id)
		put32(20+i*8, 0x80000028)
	}
	put16(40+14, 1)
	put32(40+20, 0x80000040)
	put16(64+14, 1)
	put32(64+20, 88)
	put32(88, 1234)
	put32(92, 8)
	valid := func(rva, size uint32) bool { return rva == 1234 && size == 8 }
	if err := verifyResources(data, valid); err != nil {
		t.Fatal(err)
	}
	put32(16, 9)
	if err := verifyResources(data, valid); err == nil {
		t.Fatal("missing icon accepted")
	}
	put32(16, 3)
	put32(20, 0x80000000)
	if err := verifyResources(data, valid); err == nil {
		t.Fatal("cyclic directory accepted")
	}
	if err := verifyResources(data[:12], valid); err == nil {
		t.Fatal("truncated directory accepted")
	}
}
