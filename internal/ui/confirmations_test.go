package ui

import "testing"

func TestConfirmationViewsBuildWithoutNativeWindow(t *testing.T) {
	if view := ClipboardReplacementConsent(func() {}, func() {}); view == nil {
		t.Fatal("clipboard replacement consent returned a nil view")
	}
	if view := OverwriteConfirmation("Work", func() {}, func() {}, func() {}); view == nil {
		t.Fatal("overwrite confirmation returned a nil view")
	}
}
