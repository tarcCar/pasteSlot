// Package main checks the Windows release executable without running it.
package main

import (
	"debug/pe"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
)

func main() {
	path := flag.String("exe", "", "Windows executable to validate")
	flag.Parse()
	if err := verify(*path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func verify(path string) error {
	file, err := pe.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	header, ok := file.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || file.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || header.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		return errors.New("expected a Windows amd64 GUI executable")
	}
	directory := header.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_RESOURCE]
	if directory.VirtualAddress == 0 || directory.Size == 0 {
		return errors.New("missing PE resource directory")
	}
	data, err := readRVA(file, directory.VirtualAddress, directory.Size)
	if err != nil {
		return err
	}
	return verifyResources(data, func(rva, size uint32) bool {
		_, err := readRVA(file, rva, size)
		return err == nil
	})
}

func readRVA(file *pe.File, rva, size uint32) ([]byte, error) {
	if size == 0 {
		return nil, errors.New("empty resource data")
	}
	for _, section := range file.Sections {
		start, end := uint64(section.VirtualAddress), uint64(section.VirtualAddress)+uint64(section.Size)
		if uint64(rva) < start || uint64(rva)+uint64(size) > end {
			continue
		}
		data, err := section.Data()
		if err != nil {
			return nil, err
		}
		offset := uint64(rva) - start
		if offset+uint64(size) > uint64(len(data)) {
			break
		}
		return data[offset : offset+uint64(size)], nil
	}
	return nil, errors.New("resource RVA is outside the executable sections")
}

// Resource directory offsets are relative to the resource root. Each required
// type must lead to a nonempty, readable language data entry.
func verifyResources(data []byte, validData func(uint32, uint32) bool) error {
	u16 := func(off int) uint16 { return binary.LittleEndian.Uint16(data[off:]) }
	u32 := func(off int) uint32 { return binary.LittleEndian.Uint32(data[off:]) }
	entries := func(off int) (int, int, bool) {
		if off < 0 || off > len(data)-16 {
			return 0, 0, false
		}
		count := int(u16(off+12)) + int(u16(off+14))
		if count > (len(data)-off-16)/8 {
			return 0, 0, false
		}
		return off + 16, count, true
	}
	var descend func(uint32, int) bool
	descend = func(value uint32, depth int) bool {
		off := int(value & 0x7fffffff)
		if value&0x80000000 == 0 {
			if depth != 0 || off > len(data)-16 {
				return false
			}
			return validData(u32(off), u32(off+4))
		}
		if depth <= 0 {
			return false
		}
		start, count, ok := entries(off)
		if !ok {
			return false
		}
		for i := 0; i < count; i++ {
			if descend(u32(start+i*8+4), depth-1) {
				return true
			}
		}
		return false
	}
	start, count, ok := entries(0)
	if !ok {
		return errors.New("invalid resource directory")
	}
	required := map[uint32]string{3: "icon", 14: "group icon", 16: "version"}
	for i := 0; i < count; i++ {
		id, value := u32(start+i*8), u32(start+i*8+4)
		if _, exists := required[id]; exists && descend(value, 2) {
			delete(required, id)
		}
	}
	if len(required) != 0 {
		for _, id := range []uint32{3, 14, 16} {
			if name, ok := required[id]; ok {
				return fmt.Errorf("missing or invalid %s resource", name)
			}
		}
	}
	return nil
}
