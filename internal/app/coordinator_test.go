package app

import (
	"reflect"
	"strings"
	"testing"

	"pasteslot/internal/config"
)

func newTestCoordinator(t *testing.T) (*Coordinator, config.Config) {
	t.Helper()
	cfg := config.Defaults()
	var err error
	cfg.Slots[0].Text = "existing-secret"
	cfg.Slots[1].Text = "paste-secret\nline"
	c, err := NewCoordinator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c, cfg
}

func beginTestCapture(t *testing.T, c *Coordinator) OperationID {
	t.Helper()
	got := c.Dispatch(BeginCapture{})
	if got.Err != nil || got.Effect == nil || got.Effect.Kind != EffectCapture || got.Effect.AllowClipboardReplacement {
		t.Fatalf("begin capture: %+v", got)
	}
	return got.Effect.ID
}

func TestPasteWorkflowAndEmptySlot(t *testing.T) {
	c, original := newTestCoordinator(t)
	opened := c.Dispatch(OpenPopup{Mode: ModePaste})
	if opened.Err != nil || !opened.State.PopupOpen || opened.State.Phase != PhaseSelecting {
		t.Fatalf("open: %+v", opened)
	}
	paste := c.Dispatch(SelectSlot{SlotID: "slot-2"})
	if paste.Err != nil || paste.Effect == nil || paste.Effect.Kind != EffectPaste || paste.Effect.Text != "paste-secret\nline" {
		t.Fatalf("paste effect: %+v", paste)
	}
	if paste.State.Phase != PhaseOperating {
		t.Fatalf("phase = %q", paste.State.Phase)
	}
	cancelInFlight := c.Dispatch(Cancel{})
	if cancelInFlight.Err != ErrInvalidAction || cancelInFlight.State.Phase != PhaseOperating {
		t.Fatalf("in-flight cancel: %+v", cancelInFlight)
	}
	if got := c.Dispatch(OperationCompleted{ID: paste.Effect.ID, Succeeded: true}); got.Err != nil || got.State.Phase != PhaseIdle || got.State.Status.Code != StatusCompleted {
		t.Fatalf("complete: %+v", got)
	}
	if empty := c.Dispatch(OpenPopup{Mode: ModePaste}); empty.Err != nil {
		t.Fatal(empty.Err)
	}
	bad := c.Dispatch(SelectSlot{SlotID: "slot-3"})
	if bad.Err != ErrSlotUnavailable || bad.Effect != nil || bad.State.Status.Code != StatusSlotUnavailable || !reflect.DeepEqual(bad.State.Config, original) {
		t.Fatalf("empty slot: %+v", bad)
	}
	missing := c.Dispatch(SelectSlot{SlotID: "missing"})
	if missing.Err != ErrSlotUnavailable || missing.Effect != nil {
		t.Fatalf("missing slot: %+v", missing)
	}
}

func TestSaveCaptureOverwriteAndCommit(t *testing.T) {
	c, original := newTestCoordinator(t)
	if got := c.Dispatch(OpenPopup{Mode: ModeSave}); got.Err != nil || got.State.PopupOpen || got.State.Phase != PhaseCaptureStarting {
		t.Fatalf("open save: %+v", got)
	}
	captureID := beginTestCapture(t, c)
	if got := c.Dispatch(BeginCapture{}); got.Err != ErrInvalidAction {
		t.Fatalf("duplicate capture start: %+v", got)
	}
	captured := "captured-private-text"
	if got := c.Dispatch(CaptureSucceeded{ID: captureID, Text: captured, ClipboardRestored: true}); got.Err != nil || !got.State.PopupOpen || got.State.CapturedText != captured {
		t.Fatalf("capture: %+v", got)
	}
	waiting := c.Dispatch(SelectSlot{SlotID: "slot-1"})
	if waiting.Err != nil || waiting.Effect != nil || waiting.State.Phase != PhaseConfirmingReplace || waiting.State.Status.Code != StatusOverwriteRequired {
		t.Fatalf("confirm: %+v", waiting)
	}
	if !reflect.DeepEqual(waiting.State.Config, original) {
		t.Fatal("config changed before overwrite confirmation")
	}
	declined := c.Dispatch(ConfirmOverwrite{Accepted: false})
	if declined.Err != nil || declined.State.Phase != PhaseSelecting || declined.State.CapturedText != captured {
		t.Fatalf("decline: %+v", declined)
	}
	if !reflect.DeepEqual(declined.State.Config, original) {
		t.Fatal("decline changed config")
	}
	if got := c.Dispatch(SelectSlot{SlotID: "slot-1"}); got.Err != nil {
		t.Fatal(got.Err)
	}
	replaced := c.Dispatch(ConfirmOverwrite{Accepted: true})
	if replaced.Err != nil || replaced.Effect == nil || replaced.Effect.Kind != EffectSave || replaced.Effect.Candidate == nil {
		t.Fatalf("save effect: %+v", replaced)
	}
	if replaced.Effect.Candidate.Slots[0].Text != captured {
		t.Fatal("candidate lacks captured value")
	}
	if !reflect.DeepEqual(replaced.State.Config, original) {
		t.Fatal("config changed before persistence result")
	}
	completed := c.Dispatch(OperationCompleted{ID: replaced.Effect.ID, Succeeded: true})
	if completed.Err != nil || completed.State.Config.Slots[0].Text != captured || completed.State.CapturedText != "" || completed.State.Phase != PhaseIdle {
		t.Fatalf("save completion: %+v", completed)
	}
}

func TestCaptureFailureCancelAndOperationFailureDoNotMutateConfig(t *testing.T) {
	c, original := newTestCoordinator(t)
	c.Dispatch(OpenPopup{Mode: ModeSave})
	captureID := beginTestCapture(t, c)
	failed := c.Dispatch(CaptureFailed{ID: captureID})
	if failed.Err != nil || failed.State.Status.Code != StatusCaptureFailed || failed.State.CapturedText != "" || !reflect.DeepEqual(failed.State.Config, original) {
		t.Fatalf("capture failure: %+v", failed)
	}
	c.Dispatch(OpenPopup{Mode: ModeSave})
	captureID = beginTestCapture(t, c)
	c.Dispatch(CaptureSucceeded{ID: captureID, Text: "private-marker", ClipboardRestored: true})
	cancelled := c.Dispatch(Cancel{})
	if cancelled.Err != nil || cancelled.State.CapturedText != "" || cancelled.State.PopupOpen || !reflect.DeepEqual(cancelled.State.Config, original) {
		t.Fatalf("cancel: %+v", cancelled)
	}
	c.Dispatch(OpenPopup{Mode: ModeSave})
	captureID = beginTestCapture(t, c)
	c.Dispatch(CaptureSucceeded{ID: captureID, Text: "private-marker", ClipboardRestored: true})
	c.Dispatch(SelectSlot{SlotID: "slot-2"})
	failedSave := c.Dispatch(ConfirmOverwrite{Accepted: true})
	failedWrite := c.Dispatch(OperationCompleted{ID: failedSave.Effect.ID, Succeeded: false})
	if failedWrite.Err != nil || failedWrite.State.Status.Code != StatusOperationFailed || !reflect.DeepEqual(failedWrite.State.Config, original) || failedWrite.State.CapturedText != "" {
		t.Fatalf("failed save: %+v", failedWrite)
	}
}

func TestClipboardReplacementConsentIsOneShotAndOperationScoped(t *testing.T) {
	c, original := newTestCoordinator(t)
	c.Dispatch(OpenPopup{Mode: ModeSave})
	initialID := beginTestCapture(t, c)
	needsConsent := c.Dispatch(CaptureNeedsClipboardConsent{ID: initialID})
	if needsConsent.Err != nil || needsConsent.State.Phase != PhaseConfirmingClipboard || needsConsent.State.CapturedText != "" || needsConsent.Effect != nil {
		t.Fatalf("preflight consent state: %+v", needsConsent)
	}
	if !reflect.DeepEqual(needsConsent.State.Config, original) {
		t.Fatal("clipboard preflight changed config")
	}
	continued := c.Dispatch(ContinueWithoutClipboardRestore{})
	if continued.Err != nil || continued.Effect == nil || continued.Effect.Kind != EffectCapture || !continued.Effect.AllowClipboardReplacement {
		t.Fatalf("one-time continue effect: %+v", continued)
	}
	stale := c.Dispatch(CaptureSucceeded{ID: initialID, Text: "stale", ClipboardRestored: false})
	if stale.Err != ErrInvalidAction || stale.State.CapturedText != "" {
		t.Fatalf("stale preflight result accepted: %+v", stale)
	}
	completed := c.Dispatch(CaptureSucceeded{ID: continued.Effect.ID, Text: "fresh", ClipboardRestored: false})
	if completed.Err != nil || completed.State.Status.Code != StatusClipboardNotRestored || !completed.State.PopupOpen {
		t.Fatalf("unrestored capture result: %+v", completed)
	}
	c.Dispatch(Cancel{})
	if !reflect.DeepEqual(c.State().Config, original) || c.State().CapturedText != "" {
		t.Fatal("cancel after consent changed config or retained transient text")
	}
}

func TestCancelAtClipboardConsentDoesNotCreateCaptureEffect(t *testing.T) {
	c, original := newTestCoordinator(t)
	c.Dispatch(OpenPopup{Mode: ModeSave})
	id := beginTestCapture(t, c)
	c.Dispatch(CaptureNeedsClipboardConsent{ID: id})
	cancelled := c.Dispatch(Cancel{})
	if cancelled.Err != nil || cancelled.Effect != nil || cancelled.State.Phase != PhaseIdle || cancelled.State.CapturedText != "" {
		t.Fatalf("cancel consent: %+v", cancelled)
	}
	if !reflect.DeepEqual(cancelled.State.Config, original) {
		t.Fatal("cancel at consent changed config")
	}
}

func TestFailedConsentedCaptureWarnsClipboardMayHaveChanged(t *testing.T) {
	c, original := newTestCoordinator(t)
	c.Dispatch(OpenPopup{Mode: ModeSave})
	id := beginTestCapture(t, c)
	c.Dispatch(CaptureNeedsClipboardConsent{ID: id})
	retry := c.Dispatch(ContinueWithoutClipboardRestore{})
	failed := c.Dispatch(CaptureFailed{ID: retry.Effect.ID, ClipboardMayHaveChanged: true})
	if failed.Err != nil || failed.State.Status.Code != StatusCaptureMayHaveChangedClipboard || failed.State.CapturedText != "" {
		t.Fatalf("failed consented capture: %+v", failed)
	}
	if !reflect.DeepEqual(failed.State.Config, original) {
		t.Fatal("failed capture changed config")
	}
}

func TestStaleOperationCompletionCannotCommitLaterSave(t *testing.T) {
	c, original := newTestCoordinator(t)
	startSave := func(slotID, text string) *Effect {
		t.Helper()
		if got := c.Dispatch(OpenPopup{Mode: ModeSave}); got.Err != nil {
			t.Fatal(got.Err)
		}
		captureID := beginTestCapture(t, c)
		if got := c.Dispatch(CaptureSucceeded{ID: captureID, Text: text, ClipboardRestored: true}); got.Err != nil {
			t.Fatal(got.Err)
		}
		selected := c.Dispatch(SelectSlot{SlotID: slotID})
		if selected.Err != nil || selected.Effect == nil {
			t.Fatalf("select %s: %+v", slotID, selected)
		}
		return selected.Effect
	}

	first := startSave("slot-3", "first-save")
	if first.ID == 0 {
		t.Fatal("first save has no operation ID")
	}
	if got := c.Dispatch(OperationCompleted{ID: first.ID, Succeeded: true}); got.Err != nil {
		t.Fatalf("complete first save: %+v", got)
	}
	if c.State().Config.Slots[2].Text != "first-save" {
		t.Fatal("first save was not committed")
	}

	second := startSave("slot-4", "second-save")
	if second.ID <= first.ID {
		t.Fatalf("operation IDs did not advance: first=%d second=%d", first.ID, second.ID)
	}
	beforeStale := c.State().Config
	stale := c.Dispatch(OperationCompleted{ID: first.ID, Succeeded: true})
	if stale.Err != ErrInvalidAction || stale.State.Phase != PhaseOperating || stale.State.Config.Slots[3].Text != "" {
		t.Fatalf("stale completion affected second save: %+v", stale)
	}
	if !reflect.DeepEqual(stale.State.Config, beforeStale) {
		t.Fatal("stale completion changed active config")
	}
	completed := c.Dispatch(OperationCompleted{ID: second.ID, Succeeded: true})
	if completed.Err != nil || completed.State.Config.Slots[3].Text != "second-save" {
		t.Fatalf("complete second save: %+v", completed)
	}
	if reflect.DeepEqual(completed.State.Config, original) {
		t.Fatal("second save did not update candidate config")
	}
}

func TestRejectedActionsAndDefensiveSnapshots(t *testing.T) {
	c, _ := newTestCoordinator(t)
	if got := c.Dispatch(OpenPopup{Mode: "unknown"}); got.Err != ErrInvalidMode {
		t.Fatalf("invalid mode: %+v", got)
	}
	if got := c.Dispatch(CaptureSucceeded{Text: "secret"}); got.Err != ErrInvalidAction {
		t.Fatalf("unexpected capture: %+v", got)
	}
	state := c.State()
	state.Config.Slots[0].Text = "mutated"
	state.Config.Shortcuts.Paste.Modifiers[0] = config.ModifierMeta
	if c.State().Config.Slots[0].Text != "existing-secret" || c.State().Config.Shortcuts.Paste.Modifiers[0] != config.ModifierControl {
		t.Fatal("State returned aliased configuration")
	}
	if got := c.Dispatch(OpenPopup{Mode: ModePaste}); got.Err != nil {
		t.Fatal(got.Err)
	}
	if got := c.Dispatch(OpenPopup{Mode: ModeSave}); got.Err != ErrInvalidAction {
		t.Fatalf("duplicate open: %+v", got)
	}
	if got := c.Dispatch(SelectSlot{SlotID: "slot-2"}); got.Err != nil {
		t.Fatal(got.Err)
	}
	if got := c.Dispatch(SelectSlot{SlotID: "slot-2"}); got.Err != ErrInvalidAction {
		t.Fatalf("duplicate selection: %+v", got)
	}
}

func TestCancelAllowsSwitchingPopupModeWithoutCarryingTransientState(t *testing.T) {
	c, original := newTestCoordinator(t)

	paste := c.Dispatch(OpenPopup{Mode: ModePaste})
	if paste.Err != nil || !paste.State.PopupOpen || paste.State.Mode != ModePaste {
		t.Fatalf("open paste: %+v", paste)
	}
	cancelled := c.Dispatch(Cancel{})
	if cancelled.Err != nil || cancelled.State.PopupOpen || cancelled.State.Phase != PhaseIdle || cancelled.State.CapturedText != "" || !reflect.DeepEqual(cancelled.State.Config, original) {
		t.Fatalf("cancel paste: %+v", cancelled)
	}

	if got := c.Dispatch(OpenPopup{Mode: ModeSave}); got.Err != nil || got.State.Mode != ModeSave || got.State.Phase != PhaseCaptureStarting || got.State.PopupOpen || got.State.CapturedText != "" {
		t.Fatalf("switch to save after cancellation: %+v", got)
	}
	if got := c.Dispatch(Cancel{}); got.Err != nil || got.State.Phase != PhaseIdle || !reflect.DeepEqual(got.State.Config, original) {
		t.Fatalf("cancel pending save capture: %+v", got)
	}

	if got := c.Dispatch(OpenPopup{Mode: ModePaste}); got.Err != nil || got.State.Mode != ModePaste || !got.State.PopupOpen || got.State.CapturedText != "" {
		t.Fatalf("switch back to paste: %+v", got)
	}
}

func TestDuplicateSelectionProducesNoSecondEffectOrMutation(t *testing.T) {
	c, _ := newTestCoordinator(t)
	if got := c.Dispatch(OpenPopup{Mode: ModePaste}); got.Err != nil {
		t.Fatal(got.Err)
	}
	first := c.Dispatch(SelectSlot{SlotID: "slot-2"})
	if first.Err != nil || first.Effect == nil || first.Effect.Kind != EffectPaste || first.Effect.SlotID != "slot-2" {
		t.Fatalf("first selection: %+v", first)
	}
	before := c.State()
	duplicate := c.Dispatch(SelectSlot{SlotID: "slot-2"})
	if duplicate.Err != ErrInvalidAction || duplicate.Effect != nil || !reflect.DeepEqual(duplicate.State, before) {
		t.Fatalf("duplicate selection changed workflow: %+v", duplicate)
	}
}

func TestStatusAndErrorsNeverContainSlotOrCaptureText(t *testing.T) {
	c, _ := newTestCoordinator(t)
	secret := "distinctive-sensitive-text"
	c.Dispatch(OpenPopup{Mode: ModeSave})
	captureID := beginTestCapture(t, c)
	c.Dispatch(CaptureSucceeded{ID: captureID, Text: secret, ClipboardRestored: true})
	got := c.Dispatch(SelectSlot{SlotID: "not-a-slot"})
	values := string(got.State.Status.Code) + " " + string(got.State.Phase)
	if got.Err != nil {
		values += " " + got.Err.Error()
	}
	if strings.Contains(values, secret) {
		t.Fatalf("content leaked in status/error: %q", values)
	}
	if _, ok := any(got.State.Status).(string); ok {
		t.Fatal("unexpected raw status")
	}
}
