// Package linuxx11probe contains the isolated X11 feasibility experiment.
package linuxx11probe

import (
	"errors"
	"strconv"
	"strings"
)

// IsolatedDisplay accepts only an explicit, nonzero local X display.
// The caller must also verify that it owns the server before using input.
func IsolatedDisplay(display string) bool {
	if !strings.HasPrefix(display, ":") {
		return false
	}
	parts := strings.Split(display[1:], ".")
	if len(parts) > 2 || parts[0] == "" {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	n, err := strconv.ParseUint(parts[0], 10, 16)
	if err != nil || n == 0 {
		return false
	}
	if len(parts) == 2 {
		_, err = strconv.ParseUint(parts[1], 10, 8)
	}
	return err == nil
}

// ResolveSymbol requires one unambiguous first-column keysym.
func ResolveSymbol(first byte, width int, symbols []uint32, sym uint32) (byte, bool) {
	if width <= 0 || len(symbols)%width != 0 || sym == 0 {
		return 0, false
	}
	var found byte
	for i := 0; i < len(symbols)/width; i++ {
		if symbols[i*width] != sym {
			continue
		}
		code := int(first) + i
		if found != 0 || code == 0 || code > 255 {
			return 0, false
		}
		found = byte(code)
	}
	return found, found != 0
}

// LockVariants enumerates combinations of the discovered lock modifier bits.
func LockVariants(base, locks uint16) []uint16 {
	variants := []uint16{base}
	for bit := uint16(1); bit <= 128; bit <<= 1 {
		if locks&bit == 0 || base&bit != 0 {
			continue
		}
		n := len(variants)
		for _, mask := range variants[:n] {
			variants = append(variants, mask|bit)
		}
	}
	return variants
}

// KeysReleased checks the X11 QueryKeymap bitmap without changing keyboard state.
func KeysReleased(bitmap []byte, codes []byte) bool {
	if len(bitmap) != 32 {
		return false
	}
	for _, code := range codes {
		if code == 0 || bitmap[code/8]&(1<<(code%8)) != 0 {
			return false
		}
	}
	return true
}

// SafeTargets accepts only the two representations the probe can reproduce.
func SafeTargets(targets []uint32, targetsAtom, utfAtom uint32) bool {
	seenText := false
	for _, target := range targets {
		switch target {
		case targetsAtom:
		case utfAtom:
			seenText = true
		default:
			return false
		}
	}
	return seenText
}

var errTransfer = errors.New("selection transfer unavailable")

const maxSelectionBytes = 64 * 1024

// AppendChunk bounds both ordinary and incremental selection transfers.
func AppendChunk(current, chunk []byte) ([]byte, error) {
	if len(chunk) > maxSelectionBytes-len(current) {
		return nil, errTransfer
	}
	return append(current, chunk...), nil
}
