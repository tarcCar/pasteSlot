//go:build windows && pasteslot_save_acceptance

package main

import (
	"testing"

	contract "pasteslot/internal/platform"
)

func TestSaveAcceptanceGateOpensOnlyForAcceptanceBuild(t *testing.T) {
	if !windowsSaveAcceptancePassed {
		t.Fatal("acceptance build did not enable the native save workflow")
	}
}

func TestSaveAcceptanceDiagnosticShowsOnlyOwnerProcessIDs(t *testing.T) {
	err := &contract.Failure{
		Kind:                    contract.FailureClipboardOwnerMismatch,
		TargetProcessID:         123,
		ClipboardOwnerProcessID: 456,
	}
	if got, want := saveCaptureAcceptanceDiagnostic(err), "Owner mismatch: target PID 123, clipboard owner PID 456."; got != want {
		t.Fatalf("diagnostic = %q, want %q", got, want)
	}
}

func TestSaveAcceptanceDiagnosticShowsContentFreeStage(t *testing.T) {
	err := &contract.Failure{
		Kind:  contract.FailureFailed,
		Stage: contract.FailureStageClipboardRead,
	}
	if got, want := saveCaptureAcceptanceDiagnostic(err), "Capture failure: clipboard_read (failed)."; got != want {
		t.Fatalf("diagnostic = %q, want %q", got, want)
	}
}
