//go:build ignore

// Generates the original PasteSlot multi-resolution Windows icon.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
)

func main() {
	sizes := []int{16, 32, 48, 256}
	var images [][]byte
	for _, size := range sizes {
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				var r, g, b, a int
				// Four samples per pixel soften the edges at small icon sizes.
				for sy := 0; sy < 2; sy++ {
					for sx := 0; sx < 2; sx++ {
						px := (float64(x) + (float64(sx)+0.5)/2) * 32 / float64(size)
						py := (float64(y) + (float64(sy)+0.5)/2) * 32 / float64(size)
						c := artwork(px, py)
						r += int(c.R) * int(c.A)
						g += int(c.G) * int(c.A)
						b += int(c.B) * int(c.A)
						a += int(c.A)
					}
				}
				if a != 0 {
					img.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a / 4)})
				}
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			panic(err)
		}
		images = append(images, buf.Bytes())
	}
	var out bytes.Buffer
	put := func(v any) {
		if err := binary.Write(&out, binary.LittleEndian, v); err != nil {
			panic(err)
		}
	}
	put(uint16(0))
	put(uint16(1))
	put(uint16(len(sizes)))
	offset := 6 + 16*len(sizes)
	for i, size := range sizes {
		out.WriteByte(byte(size))
		out.WriteByte(byte(size))
		out.WriteByte(0)
		out.WriteByte(0)
		put(uint16(1))
		put(uint16(32))
		put(uint32(len(images[i])))
		put(uint32(offset))
		offset += len(images[i])
	}
	for _, data := range images {
		out.Write(data)
	}
	if err := os.WriteFile("pasteslot.ico", out.Bytes(), 0644); err != nil {
		panic(err)
	}
}

func rounded(x, y, left, top, right, bottom, r float64) bool {
	if x < left || x > right || y < top || y > bottom {
		return false
	}
	cx, cy := x, y
	if cx < left+r {
		cx = left + r
	}
	if cx > right-r {
		cx = right - r
	}
	if cy < top+r {
		cy = top + r
	}
	if cy > bottom-r {
		cy = bottom - r
	}
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

func artwork(x, y float64) color.NRGBA {
	c := color.NRGBA{}
	if rounded(x, y, 1, 1, 31, 31, 7) {
		c = color.NRGBA{24, 38, 66, 255}
	}
	if rounded(x, y, 7, 10, 22, 25, 2) {
		c = color.NRGBA{41, 143, 153, 255}
	}
	if rounded(x, y, 10, 6, 25, 21, 2) {
		c = color.NRGBA{79, 218, 199, 255}
	}
	if rounded(x, y, 13, 10, 22, 12, 1) || rounded(x, y, 13, 14, 20, 16, 1) {
		c = color.NRGBA{24, 38, 66, 255}
	}
	return c
}
