// Package winicon provides the PasteSlot Windows icon used by the tray.
package winicon

import (
	_ "embed"
	"encoding/binary"
	"errors"
)

//go:embed pasteslot.ico
var icon string

// Image returns the icon image closest to the requested square size. The ICO
// contains PNG images, which Windows can load with CreateIconFromResourceEx.
func Image(size int) ([]byte, error) {
	data := []byte(icon)
	if len(data) < 6 || binary.LittleEndian.Uint16(data[0:2]) != 0 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return nil, errors.New("invalid icon header")
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count == 0 || count > (len(data)-6)/16 {
		return nil, errors.New("invalid icon directory")
	}
	best, bestDistance := -1, int(^uint(0)>>1)
	for i := 0; i < count; i++ {
		entry := data[6+i*16 : 6+(i+1)*16]
		width, height := int(entry[0]), int(entry[1])
		if width == 0 {
			width = 256
		}
		if height == 0 {
			height = 256
		}
		if width != height {
			continue
		}
		distance := width - size
		if distance < 0 {
			distance = -distance
		}
		if distance < bestDistance || distance == bestDistance && width >= size {
			best, bestDistance = i, distance
		}
	}
	if best < 0 {
		return nil, errors.New("no square icon image")
	}
	entry := data[6+best*16 : 6+(best+1)*16]
	length, offset := uint64(binary.LittleEndian.Uint32(entry[8:12])), uint64(binary.LittleEndian.Uint32(entry[12:16]))
	if length == 0 || offset+length > uint64(len(data)) {
		return nil, errors.New("invalid icon image bounds")
	}
	return append([]byte(nil), data[offset:offset+length]...), nil
}
