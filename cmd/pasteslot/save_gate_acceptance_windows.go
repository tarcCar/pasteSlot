//go:build windows && pasteslot_save_acceptance

package main

// This build tag exists only to run the Windows native acceptance matrix.
// Remove the gate only after those checks have been recorded as passing.
const windowsSaveAcceptancePassed = true
