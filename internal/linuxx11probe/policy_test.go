package linuxx11probe

import (
	"bytes"
	"testing"
)

func TestIsolatedDisplay(t *testing.T) {
	for _, s := range []string{":97", ":12.0"} {
		if !IsolatedDisplay(s) {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"", ":0", ":00.0", "localhost:97", ":97foo", ":97.", ":97.0.1", "unix/:97"} {
		if IsolatedDisplay(s) {
			t.Errorf("accepted %q", s)
		}
	}
}
func TestResolveSymbol(t *testing.T) {
	for _, tc := range []struct {
		symbols []uint32
		want    byte
		ok      bool
	}{
		{[]uint32{1, 2, 3, 4}, 9, true}, {[]uint32{3, 0, 3, 0}, 0, false}, {[]uint32{1, 3}, 0, false}, {[]uint32{3}, 0, false},
	} {
		got, ok := ResolveSymbol(8, 2, tc.symbols, 3)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("got %d %t", got, ok)
		}
	}
}
func TestLocksAndRelease(t *testing.T) {
	got := LockVariants(5, 18)
	if len(got) != 4 || got[3] != 23 {
		t.Fatal(got)
	}
	bitmap := make([]byte, 32)
	bitmap[12/8] = 1 << (12 % 8)
	if KeysReleased(bitmap, []byte{12}) || !KeysReleased(bitmap, []byte{13}) || KeysReleased(nil, []byte{13}) {
		t.Fatal("invalid release decision")
	}
}
func TestSelectionBounds(t *testing.T) {
	if !SafeTargets([]uint32{1, 2}, 1, 2) || SafeTargets([]uint32{1, 2, 3}, 1, 2) || SafeTargets([]uint32{1}, 1, 2) {
		t.Fatal("invalid target decision")
	}
	b, err := AppendChunk(nil, bytes.Repeat([]byte{1}, maxSelectionBytes))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = AppendChunk(b, []byte{1}); err == nil {
		t.Fatal("unbounded transfer")
	}
}
