package winicon

import (
	"bytes"
	"image/png"
	"testing"
)

func TestImageSelectsPasteSlotArtwork(t *testing.T) {
	for _, test := range []struct{ requested, want int }{{16, 16}, {24, 32}, {32, 32}, {48, 48}, {256, 256}} {
		data, err := Image(test.requested)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if bounds := img.Bounds(); bounds.Dx() != test.want || bounds.Dy() != test.want {
			t.Errorf("Image(%d) = %v, want %dx%d", test.requested, bounds, test.want, test.want)
		}
	}
}
