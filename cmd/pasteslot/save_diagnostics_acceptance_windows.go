//go:build windows && pasteslot_save_acceptance

package main

import (
	"errors"
	"fmt"

	contract "pasteslot/internal/platform"
)

func saveCaptureAcceptanceDiagnostic(err error) string {
	var failure *contract.Failure
	if !errors.As(err, &failure) {
		return ""
	}
	if failure.Kind == contract.FailureClipboardOwnerMismatch {
		return fmt.Sprintf("Owner mismatch: target PID %d, clipboard owner PID %d.", failure.TargetProcessID, failure.ClipboardOwnerProcessID)
	}
	if failure.Stage != "" {
		return fmt.Sprintf("Capture failure: %s (%s).", failure.Stage, failure.Kind)
	}
	return ""
}
