//go:build windows

package main

import (
	"errors"
	"testing"
	"time"

	"pasteslot/internal/buildinfo"
	platform "pasteslot/internal/platform/windows"
)

func TestRouteHotkeyToMenu(t *testing.T) {
	tests := []struct {
		action platform.Action
		wantID string
	}{
		{action: platform.Paste, wantID: pasteMenuWidgetID},
		{action: platform.Save, wantID: saveMenuWidgetID},
	}
	for _, tt := range tests {
		t.Run(string(tt.action), func(t *testing.T) {
			var gotID string
			err := routeHotkeyToMenu(tt.action, func(id string) error {
				gotID = id
				return nil
			})
			if err != nil {
				t.Fatalf("routeHotkeyToMenu() error = %v", err)
			}
			if gotID != tt.wantID {
				t.Fatalf("menu widget ID = %q, want %q", gotID, tt.wantID)
			}
		})
	}
}

func TestRunAsyncWithUIPostsCompletionAfterOperationReturns(t *testing.T) {
	tests := []struct {
		name    string
		want    string
		wantErr error
	}{
		{name: "success", want: "captured"},
		{name: "failure", wantErr: errors.New("capture failed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			posted := make(chan func(), 1)
			started := make(chan struct{})
			release := make(chan struct{})
			returned := make(chan struct{})
			var got string
			var gotErr error
			completed := false

			go func() {
				runAsyncWithUI(
					func(fn func()) { posted <- fn },
					func() (string, error) {
						close(started)
						<-release
						return tt.want, tt.wantErr
					},
					func(result string, err error) {
						completed = true
						got, gotErr = result, err
					},
				)
				close(returned)
			}()

			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("operation did not start")
			}
			select {
			case <-returned:
			case <-time.After(time.Second):
				t.Fatal("dispatch callback waited for the blocking operation")
			}

			close(release)
			var apply func()
			select {
			case apply = <-posted:
			case <-time.After(time.Second):
				t.Fatal("operation result was not posted")
			}
			if completed {
				t.Fatal("completion ran before the queued UI callback")
			}
			apply()
			if !completed {
				t.Fatal("completion did not run when the queued UI callback was applied")
			}
			if got != tt.want || !errors.Is(gotErr, tt.wantErr) {
				t.Fatalf("completion = (%q, %v), want (%q, %v)", got, gotErr, tt.want, tt.wantErr)
			}
		})
	}
}

func TestRouteHotkeyToMenuReturnsOpenError(t *testing.T) {
	wantErr := errors.New("menu could not open")
	err := routeHotkeyToMenu(platform.Save, func(id string) error {
		if id != saveMenuWidgetID {
			t.Fatalf("menu widget ID = %q, want %q", id, saveMenuWidgetID)
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("routeHotkeyToMenu() error = %v, want wrapped %v", err, wantErr)
	}
}

func TestRouteHotkeyToMenuRejectsUnknownAction(t *testing.T) {
	err := routeHotkeyToMenu(platform.Action("unknown"), func(string) error {
		t.Fatal("opener called for unknown action")
		return nil
	})
	if err == nil {
		t.Fatal("routeHotkeyToMenu() unexpectedly succeeded")
	}
}

func TestShowBuildInfoPassesSummaryToDisplay(t *testing.T) {
	oldVersion, oldCommit, oldBuildTime := buildinfo.Version, buildinfo.Commit, buildinfo.BuildTime
	t.Cleanup(func() {
		buildinfo.Version, buildinfo.Commit, buildinfo.BuildTime = oldVersion, oldCommit, oldBuildTime
	})
	buildinfo.Version, buildinfo.Commit, buildinfo.BuildTime = "1.2.3", "abc123", "2026-12-12T10:00:00Z"

	var gotTitle, gotMessage string
	if err := showBuildInfo(func(title, message string) error {
		gotTitle, gotMessage = title, message
		return nil
	}); err != nil {
		t.Fatalf("showBuildInfo() error = %v", err)
	}
	if gotTitle != "PasteSlot build information" {
		t.Fatalf("display title = %q", gotTitle)
	}
	if gotMessage != "PasteSlot 1.2.3 (commit abc123, built 2026-12-12T10:00:00Z)" {
		t.Fatalf("display message = %q", gotMessage)
	}
}

func TestShowBuildInfoPropagatesDisplayError(t *testing.T) {
	wantErr := errors.New("display unavailable")
	err := showBuildInfo(func(string, string) error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Fatalf("showBuildInfo() error = %v, want %v", err, wantErr)
	}
}

func TestShowBuildInfoRejectsMissingDisplay(t *testing.T) {
	if err := showBuildInfo(nil); err == nil {
		t.Fatal("showBuildInfo(nil) unexpectedly succeeded")
	}
}

func TestSaveCapturedSlotTransitions(t *testing.T) {
	tests := []struct {
		name      string
		initial   string
		captured  string
		confirmed bool
		wantSaved bool
		wantText  string
	}{
		{name: "empty slot saves immediately", captured: "fresh value", wantSaved: true, wantText: "fresh value"},
		{name: "populated slot replaces after confirmation", initial: "old value", captured: "fresh value", confirmed: true, wantSaved: true, wantText: "fresh value"},
		{name: "populated slot remains after decline", initial: "old value", captured: "fresh value", wantText: "old value"},
		{name: "failed capture leaves empty slot", captured: "", wantText: ""},
		{name: "nil slot is safe", captured: "fresh value", wantText: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var slot *sampleSlot
			if tt.name != "nil slot is safe" {
				slot = &sampleSlot{text: tt.initial}
			}
			got := saveCapturedSlot(slot, tt.captured, tt.confirmed)
			if got != tt.wantSaved {
				t.Fatalf("saved = %v, want %v", got, tt.wantSaved)
			}
			if slot != nil && slot.text != tt.wantText {
				t.Fatalf("slot text = %q, want %q", slot.text, tt.wantText)
			}
		})
	}
}

func TestCanceledSaveDoesNotMutateSlot(t *testing.T) {
	slot := sampleSlot{text: "existing value"}
	// Escape and declined confirmation intentionally invoke no save operation.
	if slot.text != "existing value" {
		t.Fatalf("canceled slot text = %q", slot.text)
	}
	if saveCapturedSlot(&slot, "fresh value", false) {
		t.Fatal("declined overwrite was saved")
	}
	if slot.text != "existing value" {
		t.Fatalf("declined overwrite changed slot to %q", slot.text)
	}
}

func TestSnapshotSlotForPasteCopiesMutableFields(t *testing.T) {
	slot := &sampleSlot{name: "original name", text: "original text"}
	name, text := snapshotSlotForPaste(slot)

	slot.name = "replacement name"
	slot.text = "replacement text"

	if name != "original name" || text != "original text" {
		t.Fatalf("snapshot = (%q, %q), want original slot values", name, text)
	}
}

type instanceFake struct {
	closeErr error
	closed   bool
}

func (f *instanceFake) Close() error {
	f.closed = true
	return f.closeErr
}

func TestWithSingleInstanceRunsAndReleasesOwnership(t *testing.T) {
	instance := &instanceFake{}
	run := false
	err := withSingleInstance(
		func() (instanceOwnership, error) { return instance, nil },
		func() error { t.Fatal("duplicate handler called for acquired instance"); return nil },
		func() error { run = true; return nil },
	)
	if err != nil {
		t.Fatalf("withSingleInstance() error = %v", err)
	}
	if !run || !instance.closed {
		t.Fatalf("run = %v, ownership closed = %v; want both true", run, instance.closed)
	}
}

func TestWithSingleInstanceHandlesDuplicateWithoutStarting(t *testing.T) {
	var handled, run bool
	err := withSingleInstance(
		func() (instanceOwnership, error) { return nil, platform.ErrAlreadyRunning },
		func() error { handled = true; return nil },
		func() error { run = true; return nil },
	)
	if err != nil {
		t.Fatalf("withSingleInstance() error = %v", err)
	}
	if !handled || run {
		t.Fatalf("duplicate handled = %v, owned startup ran = %v; want true, false", handled, run)
	}
}

func TestWithSingleInstanceReleasesOwnershipAfterStartupFailure(t *testing.T) {
	instance := &instanceFake{closeErr: errors.New("close failed")}
	startupErr := errors.New("startup failed")
	err := withSingleInstance(
		func() (instanceOwnership, error) { return instance, nil },
		func() error { return nil },
		func() error { return startupErr },
	)
	if !instance.closed || !errors.Is(err, startupErr) || !errors.Is(err, instance.closeErr) {
		t.Fatalf("withSingleInstance() = %v, closed = %v; want both errors and release", err, instance.closed)
	}
}

func TestWithSingleInstanceRejectsMissingOwnershipHandle(t *testing.T) {
	run := false
	err := withSingleInstance(
		func() (instanceOwnership, error) { return nil, nil },
		func() error { return nil },
		func() error { run = true; return nil },
	)
	if err == nil || run {
		t.Fatalf("withSingleInstance() = %v, run = %v; want error without startup", err, run)
	}
}
