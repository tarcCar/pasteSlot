//go:build windows

package windows

import (
	"context"
	"errors"
	"strings"
	"testing"

	contract "pasteslot/internal/platform"
)

type fakeStartupRegistry struct {
	value            string
	present          bool
	readErr          error
	writeErr         error
	removeErr        error
	writeThenErr     bool
	removeThenErr    bool
	consumeWriteErr  bool
	consumeRemoveErr bool
	readOverride     *string
	writes           int
	removes          int
}

func (r *fakeStartupRegistry) read() (string, bool, error) {
	if r.readErr != nil {
		return "", false, r.readErr
	}
	if r.readOverride != nil {
		return *r.readOverride, r.present, nil
	}
	return r.value, r.present, nil
}

func (r *fakeStartupRegistry) write(value string) error {
	r.writes++
	if r.writeErr != nil {
		err := r.writeErr
		if r.writeThenErr {
			r.value = value
			r.present = true
		}
		if r.consumeWriteErr {
			r.writeErr = nil
			r.writeThenErr = false
		}
		return err
	}
	r.value = value
	r.present = true
	return nil
}

func (r *fakeStartupRegistry) remove() error {
	r.removes++
	if r.removeErr != nil {
		err := r.removeErr
		if r.removeThenErr {
			r.value = ""
			r.present = false
		}
		if r.consumeRemoveErr {
			r.removeErr = nil
			r.removeThenErr = false
		}
		return err
	}
	r.value = ""
	r.present = false
	return nil
}

const testStartupPath = `C:\Program Files\PasteSlot\pasteslot.exe`

func newTestStartupManager(reg *fakeStartupRegistry) *StartupManager {
	return newStartupManager(reg, func() (string, error) { return testStartupPath, nil })
}

func TestStartupCommandQuotesPathAndEnforcesRunKeyLength(t *testing.T) {
	got, err := startupCommand(testStartupPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, `"`) || !strings.HasSuffix(got, `"`) || !strings.Contains(got, "Program Files") {
		t.Fatalf("startup command = %q; want quoted executable path", got)
	}
	if len([]rune(got)) > maxStartupCommand {
		t.Fatalf("test command has %d runes; want within limit", len([]rune(got)))
	}

	boundaryPath := `C:\` + strings.Repeat("a", maxStartupCommand-5)
	boundaryCommand, err := startupCommand(boundaryPath)
	if err != nil || len([]rune(boundaryCommand)) != maxStartupCommand {
		t.Fatalf("boundary command length = %d, error = %v; want exactly %d", len([]rune(boundaryCommand)), err, maxStartupCommand)
	}
	longPath := `C:\` + strings.Repeat("a", maxStartupCommand-4)
	if _, err := startupCommand(longPath); !errors.Is(err, ErrStartupCommandTooLong) {
		t.Fatalf("overlong command error = %v; want ErrStartupCommandTooLong", err)
	}
	if _, err := startupCommand(`C:\bad"path.exe`); err == nil {
		t.Fatal("path containing a quote was accepted")
	}
}

func TestStartupStateDistinguishesDisabledEnabledAndMismatched(t *testing.T) {
	reg := &fakeStartupRegistry{}
	manager := newTestStartupManager(reg)

	state, err := manager.State(context.Background())
	if err != nil || state.Enabled || state.Registered {
		t.Fatalf("missing registration state = %#v, %v; want disabled and absent", state, err)
	}

	command, err := startupCommand(testStartupPath)
	if err != nil {
		t.Fatal(err)
	}
	reg.value, reg.present = command, true
	state, err = manager.State(context.Background())
	if err != nil || !state.Enabled || !state.Registered {
		t.Fatalf("matching registration state = %#v, %v; want enabled", state, err)
	}

	reg.value = `"C:\Old\pasteslot.exe"`
	state, err = manager.State(context.Background())
	if err != nil || state.Enabled || !state.Registered {
		t.Fatalf("mismatched registration state = %#v, %v; want registered but not enabled", state, err)
	}
}

func TestStartupStateReadFailureIsReturned(t *testing.T) {
	readErr := errors.New("registry read failed")
	manager := newTestStartupManager(&fakeStartupRegistry{readErr: readErr})
	if state, err := manager.State(context.Background()); !errors.Is(err, readErr) || state.Enabled || state.Registered {
		t.Fatalf("state = %#v, error = %v; want read error and no fabricated state", state, err)
	}
}

func TestStartupStateAndDisableWorkWhenCurrentPathExceedsRunKeyLimit(t *testing.T) {
	longPath := `C:\` + strings.Repeat("a", maxStartupCommand)
	reg := &fakeStartupRegistry{}
	manager := newStartupManager(reg, func() (string, error) { return longPath, nil })

	state, err := manager.State(context.Background())
	if err != nil || state.Enabled || state.Registered {
		t.Fatalf("missing registration with long path = %#v, %v; want known disabled state", state, err)
	}
	if change, err := manager.SetEnabled(context.Background(), true); change != nil || !errors.Is(err, ErrStartupCommandTooLong) {
		t.Fatalf("enable result = (%v, %v); want explicit command-length failure", change, err)
	}
	if reg.writes != 0 || reg.removes != 0 {
		t.Fatal("unsupported enable attempt mutated the registry")
	}

	reg.value, reg.present = `"C:\Old\\PasteSlot.exe"`, true
	state, err = manager.State(context.Background())
	if err != nil || state.Enabled || !state.Registered {
		t.Fatalf("existing registration with long path = %#v, %v; want explicit mismatched registration", state, err)
	}
	change, err := manager.SetEnabled(context.Background(), false)
	if err != nil || change == nil || change.State().Registered {
		t.Fatalf("disable result = (%v, %v); want stale entry removed", change, err)
	}
	if reg.present || reg.removes != 1 {
		t.Fatalf("registry after disable = (%q, %v), removes %d; want absent", reg.value, reg.present, reg.removes)
	}
}

func TestStartupSetEnabledAndDisableAreVerifiedAndIdempotent(t *testing.T) {
	reg := &fakeStartupRegistry{}
	manager := newTestStartupManager(reg)

	change, err := manager.SetEnabled(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if state := change.State(); !state.Enabled || !state.Registered {
		t.Fatalf("enabled transition state = %#v", state)
	}
	if reg.writes != 1 || reg.removes != 0 {
		t.Fatalf("operations after enable = writes %d, removes %d; want 1, 0", reg.writes, reg.removes)
	}

	change, err = manager.SetEnabled(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if reg.writes != 1 {
		t.Fatalf("idempotent enable wrote %d times; want 1", reg.writes)
	}

	change, err = manager.SetEnabled(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if state := change.State(); state.Enabled || state.Registered {
		t.Fatalf("disabled transition state = %#v", state)
	}
	if reg.removes != 1 {
		t.Fatalf("remove calls = %d; want 1", reg.removes)
	}

	_, err = manager.SetEnabled(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if reg.removes != 1 {
		t.Fatalf("idempotent disable removed %d times; want 1", reg.removes)
	}
}

func TestStartupChangeRollbackRestoresExactPreviousCommand(t *testing.T) {
	oldCommand := `"C:\Old Install\PasteSlot.exe"`
	reg := &fakeStartupRegistry{value: oldCommand, present: true}
	manager := newTestStartupManager(reg)

	change, err := manager.SetEnabled(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if reg.value == oldCommand {
		t.Fatal("explicit enable did not replace the stale command")
	}
	if err := change.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reg.present || reg.value != oldCommand {
		t.Fatalf("rollback left (%q, %v); want exact prior command", reg.value, reg.present)
	}
}

func TestStartupRollbackRefusesToOverwriteExternalChange(t *testing.T) {
	reg := &fakeStartupRegistry{}
	manager := newTestStartupManager(reg)
	change, err := manager.SetEnabled(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	reg.value = `"C:\Other\app.exe"`
	if err := change.Rollback(context.Background()); !errors.Is(err, ErrStartupRollback) {
		t.Fatalf("rollback error = %v; want ErrStartupRollback", err)
	}
	if reg.value != `"C:\Other\app.exe"` {
		t.Fatalf("rollback overwrote external value with %q", reg.value)
	}
}

func TestStartupWriteAndRemoveFailuresAreReturnedWithoutFabricatedSuccess(t *testing.T) {
	writeErr := errors.New("registry write failed")
	reg := &fakeStartupRegistry{writeErr: writeErr}
	manager := newTestStartupManager(reg)
	if change, err := manager.SetEnabled(context.Background(), true); !errors.Is(err, writeErr) || change != nil {
		t.Fatalf("enable result = (%v, %v); want write failure", change, err)
	}

	removeErr := errors.New("registry delete failed")
	reg.writeErr = nil
	reg.value, reg.present, reg.removeErr = `"C:\Old\pasteslot.exe"`, true, removeErr
	if change, err := manager.SetEnabled(context.Background(), false); !errors.Is(err, removeErr) || change != nil {
		t.Fatalf("disable result = (%v, %v); want delete failure", change, err)
	}
}

func TestStartupMutationErrorsRestoreStateWhenRegistryChangedBeforeReportingFailure(t *testing.T) {
	oldCommand := `"C:\Old\pasteslot.exe"`
	writeErr := errors.New("write failed after registry mutation")
	reg := &fakeStartupRegistry{value: oldCommand, present: true, writeErr: writeErr, writeThenErr: true, consumeWriteErr: true}
	manager := newTestStartupManager(reg)
	if change, err := manager.SetEnabled(context.Background(), true); change != nil || !errors.Is(err, writeErr) || errors.Is(err, ErrStartupRollback) {
		t.Fatalf("enable result = (%v, %v); want verified rollback and original failure", change, err)
	}
	if !reg.present || reg.value != oldCommand {
		t.Fatalf("failed enable left (%q, %v); want prior command", reg.value, reg.present)
	}

	currentCommand, err := startupCommand(testStartupPath)
	if err != nil {
		t.Fatal(err)
	}
	removeErr := errors.New("remove failed after registry mutation")
	reg = &fakeStartupRegistry{value: currentCommand, present: true, removeErr: removeErr, removeThenErr: true, consumeRemoveErr: true}
	manager = newTestStartupManager(reg)
	if change, err := manager.SetEnabled(context.Background(), false); change != nil || !errors.Is(err, removeErr) || errors.Is(err, ErrStartupRollback) {
		t.Fatalf("disable result = (%v, %v); want verified rollback and original failure", change, err)
	}
	if !reg.present || reg.value != currentCommand {
		t.Fatalf("failed disable left (%q, %v); want prior command", reg.value, reg.present)
	}
}

func TestStartupReadbackMismatchFailsAndDoesNotClaimEnabled(t *testing.T) {
	bad := `"C:\Wrong\pasteslot.exe"`
	reg := &fakeStartupRegistry{readOverride: &bad}
	manager := newTestStartupManager(reg)
	change, err := manager.SetEnabled(context.Background(), true)
	if change != nil || !errors.Is(err, contract.ErrStartupFailed) || !errors.Is(err, ErrStartupRollback) {
		t.Fatalf("result = (%v, %v); want verified-state failure", change, err)
	}
	if reg.value == "" || !reg.present {
		t.Fatal("fake did not simulate a value written before verification failed")
	}
}

func TestStartupSetHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reg := &fakeStartupRegistry{}
	manager := newTestStartupManager(reg)
	if change, err := manager.SetEnabled(ctx, true); !errors.Is(err, context.Canceled) || change != nil {
		t.Fatalf("set result = (%v, %v); want canceled", change, err)
	}
	if reg.writes != 0 || reg.removes != 0 {
		t.Fatal("canceled operation mutated the fake registry")
	}
}
