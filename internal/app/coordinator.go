// Package app contains platform-independent application workflows.
package app

import (
	"errors"

	"pasteslot/internal/config"
	"pasteslot/internal/slots"
)

// Mode identifies the shared popup workflow.
type Mode string

const (
	ModePaste Mode = "paste"
	ModeSave  Mode = "save"
)

// Phase describes the current coordinator operation.
type Phase string

const (
	PhaseIdle                Phase = "idle"
	PhaseCaptureStarting     Phase = "capture_starting"
	PhaseCapturing           Phase = "capturing"
	PhaseConfirmingClipboard Phase = "confirming_clipboard_replacement"
	PhaseSelecting           Phase = "selecting"
	PhaseConfirmingReplace   Phase = "confirming_replace"
	PhaseOperating           Phase = "operating"
)

// StatusCode is a content-free status suitable for UI display and diagnostics.
type StatusCode string

const (
	StatusNone                           StatusCode = ""
	StatusReady                          StatusCode = "ready"
	StatusCaptureFailed                  StatusCode = "capture_failed"
	StatusClipboardConsentRequired       StatusCode = "clipboard_consent_required"
	StatusClipboardNotRestored           StatusCode = "clipboard_not_restored"
	StatusCaptureMayHaveChangedClipboard StatusCode = "capture_may_have_changed_clipboard"
	StatusSlotUnavailable                StatusCode = "slot_unavailable"
	StatusOverwriteRequired              StatusCode = "overwrite_required"
	StatusCancelled                      StatusCode = "cancelled"
	StatusOperationFailed                StatusCode = "operation_failed"
	StatusCompleted                      StatusCode = "completed"
)

// Status contains no slot or clipboard text.
type Status struct {
	Code StatusCode
}

// State is the coordinator's observable snapshot. CapturedText is transient
// workflow data and is cleared when the workflow ends.
type State struct {
	Config         config.Config
	PopupOpen      bool
	Mode           Mode
	Phase          Phase
	SelectedSlotID string
	CapturedText   string
	Status         Status
}

// Action is a typed intent or result delivered to the coordinator.
type Action interface{ isAction() }

// OpenPopup starts a paste popup, or prepares a save workflow that awaits an
// explicit copy capture.
type OpenPopup struct{ Mode Mode }

func (OpenPopup) isAction() {}

// BeginCapture marks the explicit save-copy request as in flight.
type BeginCapture struct{}

func (BeginCapture) isAction() {}

// CaptureSucceeded carries text produced by the explicitly requested copy.
type CaptureSucceeded struct {
	ID                OperationID
	Text              string
	ClipboardRestored bool
}

func (CaptureSucceeded) isAction() {}

// CaptureFailed reports a failed or stale explicit copy operation.
type CaptureFailed struct {
	ID                      OperationID
	ClipboardMayHaveChanged bool
}

func (CaptureFailed) isAction() {}

// CaptureNeedsClipboardConsent reports that capture stopped before requesting
// copy because the existing clipboard could not be preserved safely.
type CaptureNeedsClipboardConsent struct{ ID OperationID }

func (CaptureNeedsClipboardConsent) isAction() {}

// ContinueWithoutClipboardRestore records one-time consent for a fresh copy
// that may replace the current clipboard.
type ContinueWithoutClipboardRestore struct{}

func (ContinueWithoutClipboardRestore) isAction() {}

// SelectSlot selects a slot in the active popup.
type SelectSlot struct{ SlotID string }

func (SelectSlot) isAction() {}

// ConfirmOverwrite accepts or declines a pending replacement.
type ConfirmOverwrite struct{ Accepted bool }

func (ConfirmOverwrite) isAction() {}

// Cancel closes the current workflow without changing configuration.
type Cancel struct{}

func (Cancel) isAction() {}

// OperationID identifies a dispatched effect for matching its completion.
type OperationID uint64

// OperationCompleted reports the outcome of the matching effect returned by Dispatch.
type OperationCompleted struct {
	ID        OperationID
	Succeeded bool
}

func (OperationCompleted) isAction() {}

// EffectKind identifies work that a later integration layer performs.
type EffectKind string

const (
	EffectPaste   EffectKind = "paste"
	EffectSave    EffectKind = "save"
	EffectCapture EffectKind = "capture"
)

// Effect is a request for the application runner. Text is intentionally
// available only to the operation owner and must never be logged.
type Effect struct {
	ID                        OperationID
	Kind                      EffectKind
	SlotID                    string
	Text                      string
	Candidate                 *config.Config
	AllowClipboardReplacement bool
}

// Transition is the result of one action. Err values are fixed, content-free
// sentinels; State remains the last valid state on rejected actions.
type Transition struct {
	State  State
	Effect *Effect
	Err    error
}

var (
	ErrInvalidAction   = errors.New("app: action is invalid in the current state")
	ErrInvalidMode     = errors.New("app: popup mode is invalid")
	ErrSlotUnavailable = errors.New("app: slot is unavailable")
)

// Coordinator owns workflow state and an immutable configuration snapshot.
type Coordinator struct {
	state             State
	pendingSave       *config.Config
	nextOperationID   OperationID
	activeOperationID OperationID
}

// NewCoordinator validates and copies cfg before accepting actions.
func NewCoordinator(cfg config.Config) (*Coordinator, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.New("app: configuration is invalid")
	}
	return &Coordinator{state: State{Config: cloneConfig(cfg), Phase: PhaseIdle}}, nil
}

// State returns a defensive snapshot of the current state.
func (c *Coordinator) State() State { return cloneState(c.state) }

// Dispatch applies one typed action and optionally returns work for the app
// runner. Invalid transitions do not mutate the coordinator; expected domain
// failures may update content-free status while leaving configuration intact.
func (c *Coordinator) Dispatch(action Action) Transition {
	if c == nil {
		return Transition{Err: ErrInvalidAction}
	}
	next := cloneState(c.state)
	var effect *Effect
	var err error
	updateStatus := false

	switch a := action.(type) {
	case OpenPopup:
		if next.Phase != PhaseIdle {
			err = ErrInvalidAction
			break
		}
		if a.Mode != ModePaste && a.Mode != ModeSave {
			err = ErrInvalidMode
			break
		}
		next.Mode, next.SelectedSlotID, next.CapturedText = a.Mode, "", ""
		next.Status = Status{Code: StatusReady}
		if a.Mode == ModePaste {
			next.PopupOpen, next.Phase = true, PhaseSelecting
		} else {
			next.PopupOpen, next.Phase = false, PhaseCaptureStarting
		}
	case BeginCapture:
		if next.Mode != ModeSave || next.Phase != PhaseCaptureStarting {
			err = ErrInvalidAction
		} else {
			next.Phase = PhaseCapturing
			effect = c.newEffect(Effect{Kind: EffectCapture})
		}
	case CaptureSucceeded:
		if next.Mode != ModeSave || next.Phase != PhaseCapturing || a.ID == 0 || a.ID != c.activeOperationID || a.Text == "" {
			err = ErrInvalidAction
			break
		}
		c.activeOperationID = 0
		next.CapturedText = a.Text
		next.PopupOpen, next.Phase = true, PhaseSelecting
		next.Status = Status{Code: StatusReady}
		if !a.ClipboardRestored {
			next.Status = Status{Code: StatusClipboardNotRestored}
		}
	case CaptureNeedsClipboardConsent:
		if next.Mode != ModeSave || next.Phase != PhaseCapturing || a.ID == 0 || a.ID != c.activeOperationID {
			err = ErrInvalidAction
			break
		}
		c.activeOperationID = 0
		next.Phase = PhaseConfirmingClipboard
		next.Status = Status{Code: StatusClipboardConsentRequired}
	case ContinueWithoutClipboardRestore:
		if next.Mode != ModeSave || next.Phase != PhaseConfirmingClipboard {
			err = ErrInvalidAction
			break
		}
		next.Phase = PhaseCapturing
		effect = c.newEffect(Effect{Kind: EffectCapture, AllowClipboardReplacement: true})
	case CaptureFailed:
		if next.Mode != ModeSave || next.Phase != PhaseCapturing || a.ID == 0 || a.ID != c.activeOperationID {
			err = ErrInvalidAction
			break
		}
		c.activeOperationID = 0
		c.pendingSave = nil
		status := StatusCaptureFailed
		if a.ClipboardMayHaveChanged {
			status = StatusCaptureMayHaveChangedClipboard
		}
		next = closedState(next.Config, status)
	case SelectSlot:
		if !next.PopupOpen || next.Phase != PhaseSelecting {
			err = ErrInvalidAction
			break
		}
		next.SelectedSlotID = a.SlotID
		if next.Mode == ModePaste {
			text, pasteErr := slots.PasteText(next.Config, a.SlotID)
			if pasteErr != nil {
				next.Status = Status{Code: StatusSlotUnavailable}
				err = ErrSlotUnavailable
				updateStatus = true
				next.SelectedSlotID = ""
				break
			}
			next.Phase = PhaseOperating
			effect = c.newEffect(Effect{Kind: EffectPaste, SlotID: a.SlotID, Text: text})
		} else {
			candidate, status, saveErr := slots.SaveText(next.Config, a.SlotID, next.CapturedText, false)
			if saveErr != nil {
				next.Status = Status{Code: StatusSlotUnavailable}
				err = ErrSlotUnavailable
				updateStatus = true
				next.SelectedSlotID = ""
				break
			}
			if status == slots.SaveConfirmationRequired {
				next.Phase = PhaseConfirmingReplace
				next.Status = Status{Code: StatusOverwriteRequired}
				break
			}
			next.Phase = PhaseOperating
			effect = c.newEffect(saveEffect(a.SlotID, next.CapturedText, candidate))
			candidateCopy := cloneConfig(candidate)
			c.pendingSave = &candidateCopy
		}
	case ConfirmOverwrite:
		if next.Mode != ModeSave || next.Phase != PhaseConfirmingReplace {
			err = ErrInvalidAction
			break
		}
		if !a.Accepted {
			next.Phase, next.SelectedSlotID = PhaseSelecting, ""
			next.Status = Status{Code: StatusCancelled}
			break
		}
		candidate, status, saveErr := slots.SaveText(next.Config, next.SelectedSlotID, next.CapturedText, true)
		if saveErr != nil || status != slots.SaveApplied {
			next.Status = Status{Code: StatusSlotUnavailable}
			err = ErrSlotUnavailable
			break
		}
		next.Phase = PhaseOperating
		effect = c.newEffect(saveEffect(next.SelectedSlotID, next.CapturedText, candidate))
		candidateCopy := cloneConfig(candidate)
		c.pendingSave = &candidateCopy
	case Cancel:
		if next.Phase == PhaseIdle || next.Phase == PhaseOperating {
			err = ErrInvalidAction
			break
		}
		c.pendingSave = nil
		c.activeOperationID = 0
		next = closedState(next.Config, StatusCancelled)
	case OperationCompleted:
		if next.Phase != PhaseOperating || a.ID == 0 || a.ID != c.activeOperationID {
			err = ErrInvalidAction
			break
		}
		if a.Succeeded && next.Mode == ModeSave && c.pendingSave == nil {
			err = ErrInvalidAction
			break
		}
		c.activeOperationID = 0
		if !a.Succeeded {
			c.pendingSave = nil
			next = closedState(next.Config, StatusOperationFailed)
			break
		}
		if next.Mode == ModeSave {
			next = closedState(*c.pendingSave, StatusCompleted)
			c.pendingSave = nil
		} else {
			next = closedState(next.Config, StatusCompleted)
		}
	default:
		err = ErrInvalidAction
	}

	if err == nil {
		c.state = next
	} else if updateStatus {
		c.state.Status = next.Status
	}
	return Transition{State: cloneState(c.state), Effect: effect, Err: err}
}

func saveEffect(id, text string, candidate config.Config) Effect {
	copy := cloneConfig(candidate)
	return Effect{Kind: EffectSave, SlotID: id, Text: text, Candidate: &copy}
}

func (c *Coordinator) newEffect(effect Effect) *Effect {
	c.nextOperationID++
	if c.nextOperationID == 0 {
		c.nextOperationID++
	}
	effect.ID = c.nextOperationID
	c.activeOperationID = effect.ID
	return &effect
}

func closedState(cfg config.Config, status StatusCode) State {
	return State{Config: cloneConfig(cfg), Phase: PhaseIdle, Status: Status{Code: status}}
}

func cloneState(state State) State {
	state.Config = cloneConfig(state.Config)
	return state
}

func cloneConfig(cfg config.Config) config.Config {
	copy := cfg
	copy.Slots = append([]config.Slot(nil), cfg.Slots...)
	copy.Shortcuts.Paste.Modifiers = append([]config.Modifier(nil), cfg.Shortcuts.Paste.Modifiers...)
	copy.Shortcuts.Save.Modifiers = append([]config.Modifier(nil), cfg.Shortcuts.Save.Modifiers...)
	return copy
}
