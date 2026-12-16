package app

import (
	"reflect"
	"testing"
)

func TestRepeatedPopupActivationDoesNotStartDuplicateWork(t *testing.T) {
	cases := []struct {
		name  string
		phase Phase
	}{
		{"paste selection", PhaseSelecting},
		{"save starting", PhaseCaptureStarting},
		{"save capture", PhaseCapturing},
		{"clipboard consent", PhaseConfirmingClipboard},
		{"overwrite confirmation", PhaseConfirmingReplace},
		{"paste operation", PhaseOperating},
		{"save operation", PhaseOperating},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newTestCoordinator(t)
			dispatch := func(action Action) Transition {
				t.Helper()
				got := c.Dispatch(action)
				if got.Err != nil {
					t.Fatal("setup action failed")
				}
				return got
			}
			var operation OperationID
			switch tc.name {
			case "paste selection", "paste operation":
				dispatch(OpenPopup{Mode: ModePaste})
				if tc.name == "paste operation" {
					operation = dispatch(SelectSlot{SlotID: "slot-2"}).Effect.ID
				}
			default:
				dispatch(OpenPopup{Mode: ModeSave})
				if tc.name != "save starting" {
					capture := dispatch(BeginCapture{}).Effect.ID
					switch tc.name {
					case "clipboard consent":
						dispatch(CaptureNeedsClipboardConsent{ID: capture})
					case "overwrite confirmation", "save operation":
						dispatch(CaptureSucceeded{ID: capture, Text: "synthetic", ClipboardRestored: true})
						selection := dispatch(SelectSlot{SlotID: "slot-1"})
						if tc.name == "save operation" {
							if selection.State.Phase != PhaseConfirmingReplace {
								t.Fatal("expected overwrite confirmation")
							}
							operation = dispatch(ConfirmOverwrite{Accepted: true}).Effect.ID
						}
					}
				}
			}
			before := c.State()
			if before.Phase != tc.phase {
				t.Fatalf("phase = %s, want %s", before.Phase, tc.phase)
			}
			for range 32 {
				for _, mode := range []Mode{ModePaste, ModeSave} {
					got := c.Dispatch(OpenPopup{Mode: mode})
					if got.Err != ErrInvalidAction || got.Effect != nil || !reflect.DeepEqual(got.State, before) {
						t.Fatal("repeated activation changed the active workflow")
					}
				}
			}
			if tc.phase == PhaseOperating {
				dispatch(OperationCompleted{ID: operation, Succeeded: true})
			} else {
				dispatch(Cancel{})
			}
			if c.State().Phase != PhaseIdle {
				t.Fatal("workflow did not return to idle")
			}
			if got := dispatch(OpenPopup{Mode: ModePaste}); !got.State.PopupOpen {
				t.Fatal("subsequent activation failed")
			}
		})
	}
}
