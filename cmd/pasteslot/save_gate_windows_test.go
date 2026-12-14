//go:build windows && !pasteslot_save_acceptance

package main

import "testing"

func TestSaveAcceptanceGateIsClosedByDefault(t *testing.T) {
	if windowsSaveAcceptancePassed {
		t.Fatal("default Windows build unexpectedly enabled save before native acceptance")
	}
	if got := saveCaptureAcceptanceDiagnostic(nil); got != "" {
		t.Fatalf("default build exposed acceptance diagnostics: %q", got)
	}
}
