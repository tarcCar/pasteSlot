//go:build windows

package windows

import (
	"testing"

	"pasteslot/internal/platform"
)

func TestLookupSaveBindingRetainsTokenForClipboardConsentRetry(t *testing.T) {
	token := platform.TargetToken("opaque-save-target")
	want := Binding{Modifiers: modControl | modShift | modNoRepeat, Key: 'C'}
	foreground := &ForegroundAdapter{saveBindings: map[platform.TargetToken]Binding{token: want}}

	for attempt := 0; attempt < 2; attempt++ {
		got, ok := foreground.lookupSaveBinding(token)
		if !ok || got != want {
			t.Fatalf("lookup attempt %d = %+v, %v; want %v", attempt+1, got, ok, want)
		}
	}
	if got, ok := foreground.takeSaveBinding(token); !ok || got != want {
		t.Fatalf("final consume = %+v, %v; want %v", got, ok, want)
	}
	if _, ok := foreground.lookupSaveBinding(token); ok {
		t.Fatal("consumed save binding remained available")
	}
}
