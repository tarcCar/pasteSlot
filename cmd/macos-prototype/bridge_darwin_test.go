//go:build darwin && cgo

package main

import "testing"

func TestPlainTextWriteOnPrivatePasteboard(t *testing.T) {
	if !testPlainTextWrite() {
		t.Fatal("private pasteboard text write or read failed")
	}
}
