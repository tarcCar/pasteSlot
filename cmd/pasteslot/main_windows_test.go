//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	appcore "pasteslot/internal/app"
	"pasteslot/internal/buildinfo"
	"pasteslot/internal/config"
	"pasteslot/internal/persistence"
	contract "pasteslot/internal/platform"
	platform "pasteslot/internal/platform/windows"
)

type testHotkeyRuntime struct {
	events   chan platform.Event
	closed   bool
	closeErr error
	order    *[]string
}

func (f *testHotkeyRuntime) Events() <-chan platform.Event                  { return f.events }
func (f *testHotkeyRuntime) Rebind(platform.Action, platform.Binding) error { return nil }
func (f *testHotkeyRuntime) Remove(platform.Action) error                   { return nil }
func (f *testHotkeyRuntime) Capture(context.Context) (contract.TargetToken, error) {
	return "captured-target", nil
}
func (f *testHotkeyRuntime) Restore(context.Context, contract.TargetToken) error { return nil }
func (f *testHotkeyRuntime) PasteText(context.Context, contract.TargetToken, string) (contract.PasteResult, error) {
	return contract.PasteResult{TextDelivered: true, ClipboardRestored: true}, nil
}
func (f *testHotkeyRuntime) CaptureSelectedText(context.Context, contract.TargetToken, contract.CaptureOptions) (contract.CaptureResult, error) {
	return contract.CaptureResult{Text: "captured test text", ClipboardRestored: true}, nil
}
func (f *testHotkeyRuntime) Close() error {
	f.closed = true
	if f.order != nil {
		*f.order = append(*f.order, "hotkeys")
	}
	return f.closeErr
}

type testTrayRuntime struct {
	events   chan contract.TrayEvent
	closed   bool
	closeErr error
	order    *[]string
}

func (f *testTrayRuntime) Events() <-chan contract.TrayEvent { return f.events }
func (f *testTrayRuntime) Close() error {
	f.closed = true
	if f.order != nil {
		*f.order = append(*f.order, "tray")
	}
	return f.closeErr
}

func TestWithPlatformResourcesCleansEarlierResourceWhenTrayStartupFails(t *testing.T) {
	hotkeys := &testHotkeyRuntime{events: make(chan platform.Event)}
	startupErr := errors.New("tray unavailable")
	runCalled := false
	err := withPlatformResources(
		func() (hotkeyRuntime, error) { return hotkeys, nil },
		func() (trayRuntime, error) { return nil, startupErr },
		func(hotkeyRuntime, trayRuntime) error { runCalled = true; return nil },
	)
	if !errors.Is(err, startupErr) || !hotkeys.closed || runCalled {
		t.Fatalf("error = %v, hotkeys closed = %v, run called = %v", err, hotkeys.closed, runCalled)
	}
}

func TestStartTrayWithNoticeShowsContentFreeStartupFailure(t *testing.T) {
	slotTextMarker := "slot-text-marker-3.9"
	clipboardTextMarker := "clipboard-text-marker-3.9"
	startErr := errors.New("native tray failed: " + slotTextMarker + " " + clipboardTextMarker)
	var title, message string
	tray, err := startTrayWithNotice(
		func() (trayRuntime, error) { return nil, startErr },
		func(gotTitle, gotMessage string) error { title, message = gotTitle, gotMessage; return nil },
	)
	if tray != nil || !errors.Is(err, startErr) {
		t.Fatalf("tray = %v, error = %v; want startup error", tray, err)
	}
	if title != "PasteSlot" || !strings.Contains(message, "system tray could not be initialized") || strings.Contains(message, startErr.Error()) || strings.Contains(message, slotTextMarker) || strings.Contains(message, clipboardTextMarker) {
		t.Fatalf("notice = (%q, %q), want fixed content-free startup guidance", title, message)
	}
}

func TestWithPlatformResourcesClosesTrayBeforeHotkeys(t *testing.T) {
	var order []string
	hotkeys := &testHotkeyRuntime{events: make(chan platform.Event), order: &order}
	tray := &testTrayRuntime{events: make(chan contract.TrayEvent)}
	tray.order = &order
	hotkeys.closeErr = nil
	tray.closeErr = nil
	err := withPlatformResources(
		func() (hotkeyRuntime, error) { return hotkeys, nil },
		func() (trayRuntime, error) { return tray, nil },
		func(gotHotkeys hotkeyRuntime, gotTray trayRuntime) error {
			if gotHotkeys != hotkeys || gotTray != tray {
				t.Fatal("runtime dependencies were not forwarded")
			}
			order = append(order, "run")
			return errors.New("UI failed")
		},
	)
	if err == nil || !strings.Contains(err.Error(), "UI failed") {
		t.Fatalf("error = %v, want UI failure", err)
	}
	if !tray.closed || !hotkeys.closed || !reflect.DeepEqual(order, []string{"run", "tray", "hotkeys"}) {
		t.Fatalf("tray closed = %v, hotkeys closed = %v, order = %v", tray.closed, hotkeys.closed, order)
	}
}

func TestBridgeTrayEventsPostsActionsAndStopsWhenChannelCloses(t *testing.T) {
	events := make(chan contract.TrayEvent, 2)
	events <- contract.TrayEvent{Action: contract.TrayOpenSettings}
	events <- contract.TrayEvent{Action: contract.TrayOpenPaste}
	close(events)
	posted := make(chan func(), 2)
	done := make(chan struct{})
	var got []contract.TrayAction
	go func() {
		bridgeTrayEvents(events, func(action func()) { posted <- action }, func(action contract.TrayAction) { got = append(got, action) })
		close(done)
	}()
	<-done
	for i := 0; i < 2; i++ {
		(<-posted)()
	}
	want := []contract.TrayAction{contract.TrayOpenSettings, contract.TrayOpenPaste}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("posted actions = %v, want %v", got, want)
	}
}

func TestRouteTrayActionSelectsOnlySupportedActions(t *testing.T) {
	var got []string
	routeTrayAction(contract.TrayOpenSettings, trayActionHandlers{openSettings: func() { got = append(got, "settings") }})
	routeTrayAction(contract.TrayOpenPaste, trayActionHandlers{openPaste: func() { got = append(got, "paste") }})
	routeTrayAction(contract.TrayToggleStartup, trayActionHandlers{toggleStartup: func() { got = append(got, "startup") }})
	routeTrayAction(contract.TrayQuit, trayActionHandlers{quit: func() { got = append(got, "quit") }})
	routeTrayAction(contract.TrayOpenSave, trayActionHandlers{openPaste: func() { got = append(got, "wrong") }})
	routeTrayAction(contract.TrayToggleStartup, trayActionHandlers{openSettings: func() { got = append(got, "wrong") }})
	want := []string{"settings", "paste", "startup", "quit"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("handled actions = %v, want %v", got, want)
	}
}

func TestStartupStatusReadFailureIsNeverReportedAsOff(t *testing.T) {
	slotTextMarker := "slot-text-marker-3.9"
	clipboardTextMarker := "clipboard-text-marker-3.9"
	message := startupStateMessage(contract.StartupState{}, errors.New("registry unavailable: "+slotTextMarker+" "+clipboardTextMarker))
	if !strings.Contains(message, "unknown") || strings.Contains(message, "disabled") || strings.Contains(message, "Off") || strings.Contains(message, slotTextMarker) || strings.Contains(message, clipboardTextMarker) {
		t.Fatalf("unknown startup message = %q; want explicit unknown state", message)
	}
}

func TestSettingsAndTrayFailureMessagesDoNotExposeSensitiveErrorDetails(t *testing.T) {
	slotTextMarker := "slot-text-marker-3.9"
	clipboardTextMarker := "clipboard-text-marker-3.9"
	secretErr := errors.New("operation failed: " + slotTextMarker + " " + clipboardTextMarker)
	messages := map[string]string{
		"settings save":         settingsUpdateFailureMessage(secretErr, false),
		"settings startup save": settingsUpdateFailureMessage(secretErr, true),
		"startup state":         startupStateMessage(contract.StartupState{}, secretErr),
		"startup toggle":        startupToggleFailureMessage(secretErr, startupToggleResult{}),
		"tray target capture":   foregroundFailureMessage(secretErr),
	}
	for name, message := range messages {
		if strings.Contains(message, slotTextMarker) || strings.Contains(message, clipboardTextMarker) {
			t.Errorf("%s message exposed sensitive error detail: %q", name, message)
		}
	}
}

func TestSurfaceTrayFailureSetsStatusBeforeShowingWindowOnce(t *testing.T) {
	const message = "Start on login could not be changed; open Settings to retry."
	var status string
	var order []string
	showCalls := 0
	surfaceTrayFailure(
		message,
		func(got string) {
			status = got
			order = append(order, "status")
		},
		func() {
			if status != message {
				t.Errorf("window shown before status was set: status = %q", status)
			}
			showCalls++
			order = append(order, "show")
		},
	)
	if status != message || showCalls != 1 || !reflect.DeepEqual(order, []string{"status", "show"}) {
		t.Fatalf("status = %q, show calls = %d, order = %v; want status first, then one show", status, showCalls, order)
	}
}

func TestSurfaceTrayFailureHandlesMissingWindowCallback(t *testing.T) {
	const message = "Start on login state is unknown."
	var status string
	surfaceTrayFailure(message, func(got string) { status = got }, nil)
	if status != message {
		t.Fatalf("status = %q, want retained error message when no window is available", status)
	}
}

func TestOpenPasteRefusalsShowFixedStatusBeforeWindowWithoutStartingWorkflow(t *testing.T) {
	tests := []struct {
		name               string
		startupPending     bool
		settingsVisible    bool
		missingTarget      bool
		alreadyActive      bool
		wantMessage        string
		wantBeginCallCount int
	}{
		{
			name:           "startup toggle pending",
			startupPending: true,
			wantMessage:    "Wait for the Start on login update before opening the paste popup.",
		},
		{
			name:            "settings visible",
			settingsVisible: true,
			wantMessage:     "Close Settings before opening the paste popup.",
		},
		{
			name:               "missing target",
			missingTarget:      true,
			wantMessage:        "Paste shortcut received no usable foreground target.",
			wantBeginCallCount: 1,
		},
		{
			name:               "already active",
			alreadyActive:      true,
			wantMessage:        "A paste operation is already active.",
			wantBeginCallCount: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var status string
			var order []string
			beginCalls := 0
			operationStarted := false
			showCalls := 0
			cfg := config.Defaults()
			cfg.Slots[0].Text = "paste target"
			coordinator, err := appcore.NewCoordinator(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if tt.alreadyActive {
				if transition := coordinator.Dispatch(appcore.OpenPopup{Mode: appcore.ModePaste}); transition.Err != nil {
					t.Fatalf("open active coordinator popup: %v", transition.Err)
				}
				if transition := coordinator.Dispatch(appcore.SelectSlot{SlotID: "slot-1"}); transition.Err != nil {
					t.Fatalf("start active coordinator operation: %v", transition.Err)
				}
			}
			before := coordinator.State()
			target := contract.TargetToken("target-token")
			if tt.missingTarget {
				target = ""
			}
			handled := handlePasteOpenRefusal(
				tt.startupPending,
				tt.settingsVisible,
				func() error {
					beginCalls++
					err := beginPasteWorkflow(coordinator, target)
					operationStarted = err == nil
					return err
				},
				func(got string) {
					status = got
					order = append(order, "status")
				},
				func() {
					if status != tt.wantMessage {
						t.Errorf("window shown before refusal status was set: status = %q", status)
					}
					showCalls++
					order = append(order, "show")
				},
			)
			if !handled || status != tt.wantMessage || beginCalls != tt.wantBeginCallCount || operationStarted || showCalls != 1 || !reflect.DeepEqual(order, []string{"status", "show"}) {
				t.Fatalf("handled = %v, status = %q, begin calls = %d, operation started = %v, show calls = %d, order = %v; want fixed refusal, no start, status first, then one show", handled, status, beginCalls, operationStarted, showCalls, order)
			}
			if after := coordinator.State(); !reflect.DeepEqual(after, before) {
				t.Fatalf("refused request changed coordinator state: before = %+v, after = %+v", before, after)
			}
		})
	}
}

func TestStartupToggleRefusalsShowFixedStatusBeforeWindowWithoutStartingOperation(t *testing.T) {
	tests := []struct {
		name           string
		togglePending  bool
		workflowActive bool
		wantMessage    string
	}{
		{
			name:          "toggle pending",
			togglePending: true,
			wantMessage:   "A Start on login update is already in progress.",
		},
		{
			name:           "workflow active",
			workflowActive: true,
			wantMessage:    "Finish or cancel the active workflow before changing Start on login.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var status string
			var order []string
			startCalls := 0
			startupCalls := 0
			persistenceCalls := 0
			showCalls := 0
			allowed := runStartupToggleIfAllowed(
				tt.togglePending,
				tt.workflowActive,
				func(got string) {
					status = got
					order = append(order, "status")
				},
				func() {
					if status != tt.wantMessage {
						t.Errorf("window shown before refusal status was set: status = %q", status)
					}
					showCalls++
					order = append(order, "show")
				},
				func() {
					startCalls++
					startupCalls++
					persistenceCalls++
				},
			)
			if allowed || status != tt.wantMessage || startCalls != 0 || startupCalls != 0 || persistenceCalls != 0 || showCalls != 1 || !reflect.DeepEqual(order, []string{"status", "show"}) {
				t.Fatalf("allowed = %v, status = %q, starts = %d, startup calls = %d, persistence calls = %d, show calls = %d, order = %v; want refusal without mutation, status first, then one show", allowed, status, startCalls, startupCalls, persistenceCalls, showCalls, order)
			}
		})
	}
}

func TestOpenPasteAllowedRequestContinuesWithoutShowingRefusal(t *testing.T) {
	var status string
	beginCalls := 0
	showCalls := 0
	operationStarted := false
	handled := handlePasteOpenRefusal(false, false, func() error {
		beginCalls++
		operationStarted = true
		return nil
	}, func(got string) { status = got }, func() { showCalls++ })
	if handled || !operationStarted || beginCalls != 1 || status != "" || showCalls != 0 {
		t.Fatalf("handled = %v, operation started = %v, begin calls = %d, status = %q, show calls = %d; want allowed request to continue without refusal", handled, operationStarted, beginCalls, status, showCalls)
	}
}

func TestStartupToggleAllowedRequestStartsOnceWithoutShowingRefusal(t *testing.T) {
	var status string
	startCalls := 0
	showCalls := 0
	allowed := runStartupToggleIfAllowed(false, false, func(got string) { status = got }, func() { showCalls++ }, func() { startCalls++ })
	if !allowed || startCalls != 1 || status != "" || showCalls != 0 {
		t.Fatalf("allowed = %v, starts = %d, status = %q, show calls = %d; want operation to proceed without refusal", allowed, startCalls, status, showCalls)
	}
}

func TestTrayOpenPasteCaptureFailureShowsContentFreeStatusBeforeWindow(t *testing.T) {
	slotTextMarker := "slot-text-marker-3.9"
	clipboardTextMarker := "clipboard-text-marker-3.9"
	captureErr := errors.New("foreground capture failed: " + slotTextMarker + " " + clipboardTextMarker)
	message := foregroundFailureMessage(captureErr)
	var status string
	var order []string
	showCalls := 0
	surfaceTrayFailure(
		message,
		func(got string) {
			status = got
			order = append(order, "status")
		},
		func() {
			if status != message {
				t.Errorf("window shown before status was set: status = %q", status)
			}
			showCalls++
			order = append(order, "show")
		},
	)
	if status != "PasteSlot could not capture a usable foreground target." || showCalls != 1 || !reflect.DeepEqual(order, []string{"status", "show"}) {
		t.Fatalf("status = %q, show calls = %d, order = %v; want fixed content-free status first, then one show", status, showCalls, order)
	}
	if strings.Contains(status, slotTextMarker) || strings.Contains(status, clipboardTextMarker) {
		t.Fatalf("tray capture status exposed sensitive error text: %q", status)
	}
}

func TestSettingsUpdateFailureMessagePrioritizesStartupRollbackWithShortcutConflict(t *testing.T) {
	err := errors.Join(platform.ErrShortcutConflict, errStartupRollback)
	message := settingsUpdateFailureMessage(err, true)
	if !strings.Contains(message, "Shortcut conflict") || !strings.Contains(message, "Start on login state could not be restored") || !strings.Contains(message, "Reopen Settings") {
		t.Fatalf("combined failure message = %q; want conflict and startup rollback guidance", message)
	}
	if strings.Contains(message, "Previous settings remain active") {
		t.Fatalf("combined failure message falsely claims prior settings remain active: %q", message)
	}
}

func TestSettingsUpdateFailureMessagePreservesShortcutRollbackWhenStartupChanged(t *testing.T) {
	err := errors.Join(errors.New("config write failed"), errShortcutRollback)
	message := settingsUpdateFailureMessage(err, true)
	if !strings.Contains(message, "one or more previous shortcuts could not be restored") || !strings.Contains(message, "Restart PasteSlot") {
		t.Fatalf("shortcut rollback message = %q; want explicit partial-failure recovery guidance", message)
	}
	if strings.Contains(message, "Start on login could not be changed") {
		t.Fatalf("shortcut rollback message was hidden by startup status: %q", message)
	}
}

func TestSettingsUpdateFailureMessageReportsBothRollbackFailures(t *testing.T) {
	err := errors.Join(platform.ErrShortcutConflict, errShortcutRollback, errStartupRollback)
	message := settingsUpdateFailureMessage(err, true)
	if !strings.Contains(message, "Shortcut conflict") || !strings.Contains(message, "previous shortcut registrations") || !strings.Contains(message, "Start on login could not be restored") || !strings.Contains(message, "Restart PasteSlot") {
		t.Fatalf("combined rollback message = %q; want both partial failures and recovery guidance", message)
	}
	if strings.Contains(message, "Previous settings remain active") {
		t.Fatalf("combined rollback message falsely claims prior settings remain active: %q", message)
	}
}
func TestStartupCommandLengthFailureExplainsRecovery(t *testing.T) {
	message := startupCommandTooLongMessage()
	if !strings.Contains(message, "260 characters") || !strings.Contains(message, "shorter path") || !strings.Contains(message, "can still be removed") {
		t.Fatalf("command-length message = %q; want path and removal guidance", message)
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

func TestConfiguredSlotNameFallsBackForUnknownSlot(t *testing.T) {
	cfg := config.Defaults()
	cfg.Slots[3].Name = "Work"
	if got := slotName(cfg, "slot-4"); got != "Work" {
		t.Fatalf("slotName = %q, want configured name", got)
	}
	if got := slotName(cfg, "missing"); got != "selected slot" {
		t.Fatalf("missing slotName = %q", got)
	}
}

func TestWindowsPasteOutcomeReportsSubmissionAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result contract.PasteResult
		err    error
		want   string
	}{
		{name: "typing", result: contract.PasteResult{InputSubmitted: true, ClipboardUntouched: true}, want: "Windows queued the slot text. The clipboard was untouched."},
		{name: "clipboard", result: contract.PasteResult{InputSubmitted: true, ClipboardRestored: true}, want: "Windows queued the paste shortcut and restored the clipboard."},
		{name: "unknown", err: errors.New("private clipboard text"), want: "Paste stopped before sending input. Try again."},
		{name: "modifiers", result: contract.PasteResult{ClipboardUntouched: true}, err: &contract.Failure{Stage: contract.FailureStagePasteModifiers, Kind: contract.FailureFailed}, want: "Release Ctrl, Shift, Alt and Windows keys, then try again."},
		{name: "clipboard unsupported", err: &contract.Failure{Stage: contract.FailureStageClipboardSnapshot, Kind: contract.FailureClipboardNotPreservable}, want: "Paste stopped to preserve your clipboard. Copy plain text and try again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pasteCompletionMessage(tc.result, tc.err); got != tc.want {
				t.Fatalf("message = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSaveCaptureFailureMessageUsesContentFreeFailureCategories(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		changed  bool
		contains string
	}{
		{name: "stale", err: contract.ErrStale, contains: "could not be verified"},
		{name: "clipboard owner mismatch", err: contract.ErrClipboardOwnerMismatch, contains: "selected target produced the clipboard data"},
		{name: "timeout with clipboard warning", err: contract.ErrTimeout, changed: true, contains: "clipboard may have changed"},
		{name: "permission denied", err: contract.ErrPermissionDenied, contains: "Windows denied access"},
		{name: "unsupported", err: contract.ErrUnsupported, contains: "unsupported for this target"},
		{name: "generic", err: contract.ErrFailed, contains: "Selected text could not be captured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := saveCaptureFailureMessage(tc.err, tc.changed)
			if !strings.Contains(got, tc.contains) || !strings.Contains(got, "no slot was saved") {
				t.Fatalf("failure message = %q; want content-free category %q and no-save outcome", got, tc.contains)
			}
			if tc.changed != strings.Contains(got, "clipboard may have changed") {
				t.Fatalf("failure message = %q; clipboard warning present = %v, want %v", got, strings.Contains(got, "clipboard may have changed"), tc.changed)
			}
		})
	}
}

func TestPasteWorkflowUsesConfiguredSlotAndRejectsEmptyRepeatedOrCanceledSelection(t *testing.T) {
	cfg := config.Defaults()
	cfg.Slots[1].Text = "configured multiline\nslot text"
	coordinator, err := appcore.NewCoordinator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := beginPasteWorkflow(coordinator, "target-token"); err != nil {
		t.Fatal(err)
	}
	effect, err := selectPasteEffect(coordinator, "slot-2")
	if err != nil || effect.Kind != appcore.EffectPaste || effect.SlotID != "slot-2" || effect.Text != cfg.Slots[1].Text {
		t.Fatalf("selected effect = %+v, %v; want configured slot paste", effect, err)
	}
	if !completePasteEffect(coordinator, effect.ID, true) {
		t.Fatal("matching paste completion was rejected")
	}
	if completePasteEffect(coordinator, effect.ID, true) {
		t.Fatal("stale duplicate paste completion was accepted")
	}
	if _, err := selectPasteEffect(coordinator, "slot-2"); !errors.Is(err, appcore.ErrInvalidAction) {
		t.Fatalf("repeated selection error = %v, want no-active-popup rejection", err)
	}
	if err := beginPasteWorkflow(coordinator, "target-token"); err != nil {
		t.Fatal(err)
	}
	if _, err := selectPasteEffect(coordinator, "slot-1"); !errors.Is(err, appcore.ErrSlotUnavailable) {
		t.Fatalf("empty slot selection error = %v, want unavailable", err)
	}
	if err := cancelPasteWorkflow(coordinator); err != nil {
		t.Fatal(err)
	}
	if got := coordinator.State(); got.Phase != appcore.PhaseIdle || got.Status.Code != appcore.StatusCancelled || got.Config.Slots[1].Text != cfg.Slots[1].Text {
		t.Fatalf("cancel state = %+v; want idle, unchanged config", got)
	}
	if err := beginPasteWorkflow(coordinator, ""); !errors.Is(err, errPasteTargetMissing) {
		t.Fatalf("missing target error = %v, want target-missing", err)
	}
}

func TestSaveWorkflowRequiresTargetAndUsesOneTimeClipboardConsent(t *testing.T) {
	cfg := config.Defaults()
	cfg.Slots[1].Text = "existing value"
	coordinator, err := appcore.NewCoordinator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := beginSaveWorkflow(coordinator, ""); !errors.Is(err, errSaveTargetMissing) {
		t.Fatalf("missing target error = %v", err)
	}
	initial, err := beginSaveWorkflow(coordinator, "target-token")
	if err != nil || initial.Kind != appcore.EffectCapture || initial.AllowClipboardReplacement {
		t.Fatalf("initial save capture = %+v, %v", initial, err)
	}
	if got := coordinator.Dispatch(appcore.CaptureNeedsClipboardConsent{ID: initial.ID}); got.Err != nil || got.State.Phase != appcore.PhaseConfirmingClipboard {
		t.Fatalf("consent state = %+v", got)
	}
	retry, err := continueSaveCapture(coordinator)
	if err != nil || !retry.AllowClipboardReplacement {
		t.Fatalf("consented retry = %+v, %v", retry, err)
	}
	if got := coordinator.Dispatch(appcore.CaptureSucceeded{ID: retry.ID, Text: "fresh value", ClipboardRestored: false}); got.Err != nil || got.State.Status.Code != appcore.StatusClipboardNotRestored {
		t.Fatalf("capture completion = %+v", got)
	}
	declined := coordinator.Dispatch(appcore.SelectSlot{SlotID: "slot-2"})
	if declined.Err != nil || declined.Effect != nil || declined.State.Phase != appcore.PhaseConfirmingReplace {
		t.Fatalf("populated slot selection = %+v", declined)
	}
	kept := coordinator.Dispatch(appcore.ConfirmOverwrite{Accepted: false})
	if kept.Err != nil || kept.State.Config.Slots[1].Text != "existing value" || kept.State.CapturedText != "fresh value" {
		t.Fatalf("overwrite decline changed slot or lost candidate: %+v", kept)
	}
}

func TestPersistSaveEffectUsesValidatedCandidateAndRejectsMalformedEffect(t *testing.T) {
	cfg := config.Defaults()
	coordinator, err := appcore.NewCoordinator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	captureEffect, err := beginSaveWorkflow(coordinator, "target-token")
	if err != nil {
		t.Fatal(err)
	}
	if got := coordinator.Dispatch(appcore.CaptureSucceeded{ID: captureEffect.ID, Text: "persisted multiline\nvalue", ClipboardRestored: true}); got.Err != nil {
		t.Fatalf("capture completion: %+v", got)
	}
	save := coordinator.Dispatch(appcore.SelectSlot{SlotID: "slot-1"})
	if save.Err != nil || save.Effect == nil || save.Effect.Kind != appcore.EffectSave {
		t.Fatalf("save effect: %+v", save)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := persistSaveEffect(*save.Effect, func(candidate config.Config) error { return persistence.SaveConfig(path, candidate) }); err != nil {
		t.Fatal(err)
	}
	got, _, err := persistence.LoadConfig(path)
	if err != nil || got.Slots[0].Text != "persisted multiline\nvalue" {
		t.Fatalf("persisted value = %q, error = %v", got.Slots[0].Text, err)
	}
	if err := persistSaveEffect(appcore.Effect{Kind: appcore.EffectSave}, func(config.Config) error { return nil }); !errors.Is(err, appcore.ErrInvalidAction) {
		t.Fatalf("malformed save effect error = %v", err)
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

func TestRegisterConfiguredShortcutsAttemptsBothActions(t *testing.T) {
	registry := &fakeShortcutRegistry{failAction: platform.Paste, failErr: platform.ErrShortcutConflict}
	active, statuses := registerConfiguredShortcuts(registry, config.Defaults())
	if len(registry.calls) != 2 || registry.calls[0] != platform.Paste || registry.calls[1] != platform.Save {
		t.Fatalf("registered actions = %v, want paste and save attempts", registry.calls)
	}
	if len(statuses) != 2 || !strings.Contains(statuses[0], "Paste shortcut conflict") || !strings.Contains(statuses[1], "Save shortcut registered") {
		t.Fatalf("startup statuses = %v", statuses)
	}
	if _, ok := active.byAction[platform.Paste]; ok {
		t.Fatal("conflicting paste shortcut was recorded as active")
	}
	if _, ok := active.byAction[platform.Save]; !ok {
		t.Fatal("successfully registered save shortcut was not recorded")
	}
}

func TestUpdateConfigAndShortcutsCommitsBindingsAndConfig(t *testing.T) {
	current, candidate := changedShortcutConfig()
	registry := newFakeShortcutRegistry(current)
	active := activeRegistrationsFor(current)
	persistCalls := 0
	err := updateConfigAndShortcuts(candidate, active, registry, func(got config.Config) error {
		persistCalls++
		if got.Shortcuts.Paste.Key != candidate.Shortcuts.Paste.Key || got.Shortcuts.Save.Key != candidate.Shortcuts.Save.Key {
			t.Fatalf("persisted shortcuts = %+v, want candidate", got.Shortcuts)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("updateConfigAndShortcuts() error = %v", err)
	}
	if persistCalls != 1 || !registry.matches(candidate) {
		t.Fatalf("persist calls = %d, registered candidate = %v", persistCalls, registry.matches(candidate))
	}
	if !active.matches(candidate) {
		t.Fatal("active shortcut state did not commit candidate bindings")
	}
}

func TestUpdateConfigAndShortcutsRetryRestoresMissingStartupBinding(t *testing.T) {
	cfg := config.Defaults()
	registry := &fakeShortcutRegistry{}
	if err := updateConfigAndShortcuts(cfg, newShortcutRegistrations(), registry, func(config.Config) error { return nil }); err != nil {
		t.Fatalf("retry update error = %v", err)
	}
	if !registry.matches(cfg) || len(registry.calls) != 2 {
		t.Fatalf("retry did not register both configured actions: calls=%v", registry.calls)
	}
}

func TestUpdateConfigAndShortcutsRollsBackPartialRegistration(t *testing.T) {
	current, candidate := changedShortcutConfig()
	registry := newFakeShortcutRegistry(current)
	active := activeRegistrationsFor(current)
	registry.failAt[2] = platform.ErrShortcutConflict
	persistCalled := false
	err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error {
		persistCalled = true
		return nil
	})
	if !errors.Is(err, platform.ErrShortcutConflict) || persistCalled {
		t.Fatalf("error = %v, persist called = %v; want conflict before persistence", err, persistCalled)
	}
	if !registry.matches(current) {
		t.Fatal("partial registration failure did not restore active bindings")
	}
}

func TestUpdateConfigAndShortcutsRollsBackOnPersistenceFailure(t *testing.T) {
	current, candidate := changedShortcutConfig()
	registry := newFakeShortcutRegistry(current)
	active := activeRegistrationsFor(current)
	persistErr := errors.New("write failed")
	err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return persistErr })
	if !errors.Is(err, persistErr) {
		t.Fatalf("update error = %v, want persistence failure", err)
	}
	if !registry.matches(current) {
		t.Fatal("persistence failure did not restore active bindings")
	}
	if !active.matches(current) {
		t.Fatal("persistence failure did not restore tracked active bindings")
	}
}

func TestUpdateConfigAndShortcutsReportsRollbackFailure(t *testing.T) {
	current, candidate := changedShortcutConfig()
	registry := newFakeShortcutRegistry(current)
	active := activeRegistrationsFor(current)
	registry.failAt[2] = platform.ErrShortcutConflict
	registry.failAt[3] = errors.New("rollback failed")
	err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return nil })
	if !errors.Is(err, platform.ErrShortcutConflict) || !errors.Is(err, errShortcutRollback) {
		t.Fatalf("update error = %v, want conflict and rollback sentinel", err)
	}
	if registry.matches(current) {
		t.Fatal("fake registry unexpectedly restored binding after injected rollback failure")
	}
}

func TestUpdateConfigAndShortcutsRetriesAfterConflictClears(t *testing.T) {
	current, candidate := changedShortcutConfig()
	registry := newFakeShortcutRegistry(current)
	active := activeRegistrationsFor(current)
	registry.failAt[2] = platform.ErrShortcutConflict
	if err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return nil }); !errors.Is(err, platform.ErrShortcutConflict) {
		t.Fatalf("first update error = %v, want conflict", err)
	}
	registry.failAt = nil
	if err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return nil }); err != nil {
		t.Fatalf("retry error = %v", err)
	}
	if !registry.matches(candidate) {
		t.Fatal("retry did not activate candidate bindings")
	}
}

func TestUpdateConfigAndShortcutsSwapsBindingsTransactionally(t *testing.T) {
	current := config.Defaults()
	candidate := config.Defaults()
	candidate.Shortcuts.Paste = current.Shortcuts.Save
	candidate.Shortcuts.Save = current.Shortcuts.Paste
	registry := newFakeShortcutRegistry(current)
	active := activeRegistrationsFor(current)
	registry.failAt[1] = platform.ErrShortcutConflict // first temporary chord is occupied
	if err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return nil }); err != nil {
		t.Fatalf("swap error = %v", err)
	}
	if !registry.matches(candidate) {
		t.Fatal("swap did not activate both requested actions")
	}
	if len(registry.calls) != 4 {
		t.Fatalf("rebind calls = %d, want one temporary conflict and three successful changes", len(registry.calls))
	}
}

func TestUpdateConfigAndShortcutsRollsBackFailedSwapPersistence(t *testing.T) {
	current := config.Defaults()
	candidate := config.Defaults()
	candidate.Shortcuts.Paste = current.Shortcuts.Save
	candidate.Shortcuts.Save = current.Shortcuts.Paste
	registry := newFakeShortcutRegistry(current)
	active := activeRegistrationsFor(current)
	persistErr := errors.New("write failed")
	err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return persistErr })
	if !errors.Is(err, persistErr) {
		t.Fatalf("swap error = %v, want persistence failure", err)
	}
	if !registry.matches(current) {
		t.Fatal("failed swap persistence did not restore original registrations")
	}
}

func TestUpdateConfigAndShortcutsRejectsInvalidBeforeSideEffects(t *testing.T) {
	current, candidate := changedShortcutConfig()
	candidate.Shortcuts.Save = candidate.Shortcuts.Paste
	registry := newFakeShortcutRegistry(current)
	active := activeRegistrationsFor(current)
	persistCalled := false
	err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error {
		persistCalled = true
		return nil
	})
	if err == nil || len(registry.calls) != 0 || persistCalled || !registry.matches(current) {
		t.Fatalf("invalid update: error=%v calls=%v persisted=%v", err, registry.calls, persistCalled)
	}
}

func TestUpdateConfigAndShortcutsRepairsUnsupportedPersistedShortcut(t *testing.T) {
	current := config.Defaults()
	current.Shortcuts.Paste.Key = "F12" // valid in portable config, unsupported by this Windows adapter.
	candidate := current
	candidate.Shortcuts.Paste = config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt}, Key: "P"}
	active := activeRegistrationsFor(current)
	registry := newFakeShortcutRegistry(current)
	if _, ok := active.byAction[platform.Paste]; ok {
		t.Fatal("unsupported persisted paste chord should be absent at startup")
	}
	if _, ok := active.byAction[platform.Save]; !ok {
		t.Fatal("supported save chord should remain active")
	}
	persistCalls := 0
	err := updateConfigAndShortcuts(candidate, active, registry, func(got config.Config) error {
		persistCalls++
		if got.Shortcuts.Paste.Key != "P" {
			t.Fatalf("persisted paste key = %q, want P", got.Shortcuts.Paste.Key)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("repair unsupported current binding: %v", err)
	}
	if persistCalls != 1 || !registry.matches(candidate) || !active.matches(candidate) {
		t.Fatalf("repair did not commit: persists=%d registered=%v active=%v", persistCalls, registry.matches(candidate), active.matches(candidate))
	}
}

func TestUpdateConfigAndShortcutsRepairsUnavailablePasteUsingActiveSaveChord(t *testing.T) {
	current := config.Defaults()
	current.Shortcuts.Paste.Key = "F12"
	candidate := current
	candidate.Shortcuts.Paste = current.Shortcuts.Save
	candidate.Shortcuts.Save = config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt}, Key: "S"}
	active := activeRegistrationsFor(current)
	registry := newFakeShortcutRegistry(current)
	if err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return nil }); err != nil {
		t.Fatalf("repair unavailable paste using active save chord: %v", err)
	}
	if !registry.matches(candidate) || !active.matches(candidate) {
		t.Fatal("recovered paste and moved save bindings were not both activated")
	}
	if len(registry.calls) < 2 || registry.calls[0] != platform.Save || registry.calls[1] != platform.Paste {
		t.Fatalf("rebind order = %v, want save freed before paste takes its chord", registry.calls)
	}
}

func TestUpdateConfigAndShortcutsRepairsUnavailableSaveUsingActivePasteChord(t *testing.T) {
	current := config.Defaults()
	current.Shortcuts.Save.Key = "F12"
	candidate := current
	candidate.Shortcuts.Save = current.Shortcuts.Paste
	candidate.Shortcuts.Paste = config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt}, Key: "P"}
	active := activeRegistrationsFor(current)
	registry := newFakeShortcutRegistry(current)
	if err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return nil }); err != nil {
		t.Fatalf("repair unavailable save using active paste chord: %v", err)
	}
	if !registry.matches(candidate) || !active.matches(candidate) {
		t.Fatal("moved paste and recovered save bindings were not both activated")
	}
	if len(registry.calls) < 2 || registry.calls[0] != platform.Paste || registry.calls[1] != platform.Save {
		t.Fatalf("rebind order = %v, want paste freed before save takes its chord", registry.calls)
	}
}

func TestUpdateConfigAndShortcutsRepairRollbackRestoresAbsentBinding(t *testing.T) {
	current := config.Defaults()
	current.Shortcuts.Paste.Key = "F12"
	candidate := current
	candidate.Shortcuts.Paste = config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt}, Key: "P"}
	active := activeRegistrationsFor(current)
	registry := newFakeShortcutRegistry(current)
	persistErr := errors.New("write failed")
	err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error { return persistErr })
	if !errors.Is(err, persistErr) {
		t.Fatalf("repair error = %v, want persistence error", err)
	}
	if _, ok := registry.bindings[platform.Paste]; ok {
		t.Fatal("rollback should remove the newly staged paste registration")
	}
	if _, ok := active.byAction[platform.Paste]; ok {
		t.Fatal("rollback should restore paste to absent state")
	}
	if _, ok := active.byAction[platform.Save]; !ok || !registry.matchesOnlySave(current) {
		t.Fatal("rollback did not preserve the active save registration")
	}
}

func TestUpdateConfigAndShortcutsFailedRepairKeepsAbsentBinding(t *testing.T) {
	current := config.Defaults()
	current.Shortcuts.Paste.Key = "F12"
	candidate := current
	candidate.Shortcuts.Paste = config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt}, Key: "P"}
	active := activeRegistrationsFor(current)
	registry := newFakeShortcutRegistry(current)
	registry.failAction = platform.Paste
	registry.failErr = platform.ErrShortcutConflict
	persistCalled := false
	err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error {
		persistCalled = true
		return nil
	})
	if !errors.Is(err, platform.ErrShortcutConflict) || persistCalled {
		t.Fatalf("repair error = %v, persisted = %v; want registration conflict before persistence", err, persistCalled)
	}
	if _, ok := active.byAction[platform.Paste]; ok || !registry.matchesOnlySave(current) {
		t.Fatal("failed repair changed absent paste or active save registration")
	}
}

func TestUpdateConfigAndShortcutsRejectsUnsupportedCandidateBeforeSideEffects(t *testing.T) {
	current, candidate := changedShortcutConfig()
	candidate.Shortcuts.Paste.Key = "F12"
	active := activeRegistrationsFor(current)
	registry := newFakeShortcutRegistry(current)
	persistCalled := false
	err := updateConfigAndShortcuts(candidate, active, registry, func(config.Config) error {
		persistCalled = true
		return nil
	})
	if err == nil || len(registry.calls) != 0 || persistCalled || !active.matches(current) {
		t.Fatalf("unsupported candidate had side effects: err=%v calls=%v persisted=%v", err, registry.calls, persistCalled)
	}
}

func TestStartupSettingIsAppliedBeforePersistenceAndRolledBackOnFailure(t *testing.T) {
	cfg := config.Defaults()
	candidate := cfg
	candidate.Settings.StartOnLogin = true
	startup := &fakeStartupManager{}
	shortcuts := newFakeShortcutRegistry(cfg)
	active := activeRegistrationsFor(cfg)
	persistErr := errors.New("config write failed")
	err := updateConfigAndShortcutsAndStartup(context.Background(), candidate, active, shortcuts, startup, true, func(config.Config) error {
		if !startup.state.Enabled {
			t.Fatal("startup registration was not applied before config persistence")
		}
		return persistErr
	})
	if !errors.Is(err, persistErr) {
		t.Fatalf("update error = %v; want persistence failure", err)
	}
	if startup.state.Enabled || startup.state.Registered || startup.setCalls != 1 {
		t.Fatalf("startup after failed persistence = %#v; want rollback to disabled", startup.state)
	}
}

func TestStartupSettingRollbackFailureIsReported(t *testing.T) {
	cfg := config.Defaults()
	candidate := cfg
	candidate.Settings.StartOnLogin = true
	startup := &fakeStartupManager{rollbackErr: errors.New("rollback denied")}
	shortcuts := newFakeShortcutRegistry(cfg)
	active := activeRegistrationsFor(cfg)
	err := updateConfigAndShortcutsAndStartup(context.Background(), candidate, active, shortcuts, startup, true, func(config.Config) error {
		return errors.New("config write failed")
	})
	if !errors.Is(err, errStartupRollback) || !startup.state.Enabled {
		t.Fatalf("update error = %v, startup state = %#v; want visible rollback failure", err, startup.state)
	}
}

func TestInvalidSettingsDoNotTouchStartupRegistration(t *testing.T) {
	cfg := config.Defaults()
	candidate := cfg
	candidate.Settings.StartOnLogin = true
	candidate.Shortcuts.Save = candidate.Shortcuts.Paste
	startup := &fakeStartupManager{}
	shortcuts := newFakeShortcutRegistry(cfg)
	persistCalled := false
	err := updateConfigAndShortcutsAndStartup(context.Background(), candidate, activeRegistrationsFor(cfg), shortcuts, startup, true, func(config.Config) error {
		persistCalled = true
		return nil
	})
	if err == nil || startup.setCalls != 0 || persistCalled {
		t.Fatalf("invalid candidate side effects: err=%v startup calls=%d persisted=%v", err, startup.setCalls, persistCalled)
	}
}

func TestTrayStartupToggleUsesObservedStateAndPersistsMatchingPreference(t *testing.T) {
	cfg := config.Defaults()
	startup := &fakeStartupManager{}
	shortcuts := newFakeShortcutRegistry(cfg)
	active := activeRegistrationsFor(cfg)
	var persisted config.Config
	result, err := toggleStartupAndPersistIfConfigLoaded(context.Background(), true, cfg, active, shortcuts, startup, func(candidate config.Config) error {
		persisted = candidate
		return nil
	})
	if err != nil || !result.known || !result.state.Enabled || !result.config.Settings.StartOnLogin || !persisted.Settings.StartOnLogin {
		t.Fatalf("first toggle = %#v, persisted = %v, error = %v; want enabled", result, persisted.Settings.StartOnLogin, err)
	}
	result, err = toggleStartupAndPersistIfConfigLoaded(context.Background(), true, result.config, active, shortcuts, startup, func(candidate config.Config) error {
		persisted = candidate
		return nil
	})
	if err != nil || !result.known || result.state.Enabled || result.state.Registered || result.config.Settings.StartOnLogin || persisted.Settings.StartOnLogin {
		t.Fatalf("second toggle = %#v, persisted = %v, error = %v; want disabled", result, persisted.Settings.StartOnLogin, err)
	}
}

func TestTrayStartupToggleReadFailureDoesNotPersistOrClaimOff(t *testing.T) {
	readErr := errors.New("startup state unavailable")
	cfg := config.Defaults()
	startup := &fakeStartupManager{stateErr: readErr}
	persistCalled := false
	result, err := toggleStartupAndPersistIfConfigLoaded(context.Background(), true, cfg, activeRegistrationsFor(cfg), newFakeShortcutRegistry(cfg), startup, func(config.Config) error {
		persistCalled = true
		return nil
	})
	if !errors.Is(err, readErr) || result.known || persistCalled || startup.setCalls != 0 {
		t.Fatalf("toggle result = %#v, error = %v, persisted = %v; want unknown state and no changes", result, err, persistCalled)
	}
}

func TestTrayStartupToggleRejectsInvalidConfigWithoutChangingFileOrStartup(t *testing.T) {
	slotTextMarker := "slot-text-marker-3.9"
	clipboardTextMarker := "clipboard-text-marker-3.9"
	invalidConfig := []byte(`{"version":1,"slots":[{"id":"slot-1","name":"Slot 1","text":"` + slotTextMarker + ` ` + clipboardTextMarker + `","quick_key":"1"}`)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, invalidConfig, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, loadErr := persistence.LoadConfig(path)
	if loadErr == nil {
		t.Fatal("LoadConfig() unexpectedly accepted malformed recovery file")
	}

	cfg := config.Defaults()
	startup := &fakeStartupManager{state: contract.StartupState{Enabled: false, Registered: false}}
	persistCalled := false
	result, toggleErr := toggleStartupAndPersistIfConfigLoaded(context.Background(), loadErr == nil, cfg, activeRegistrationsFor(cfg), newFakeShortcutRegistry(cfg), startup, func(candidate config.Config) error {
		persistCalled = true
		return persistence.SaveConfig(path, candidate)
	})
	if !errors.Is(toggleErr, errStartupConfigUnavailable) || result.known || result.committed {
		t.Fatalf("toggle result = %#v, error = %v; want config-unavailable failure without a commit", result, toggleErr)
	}
	if startup.stateCalls != 0 || startup.setCalls != 0 || persistCalled {
		t.Fatalf("startup reads = %d, startup writes = %d, persisted = %v; want no side effects", startup.stateCalls, startup.setCalls, persistCalled)
	}
	gotConfig, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotConfig, invalidConfig) {
		t.Fatalf("invalid config file changed: got %q, want %q", gotConfig, invalidConfig)
	}
	message := startupToggleFailureMessage(toggleErr, result)
	if !strings.Contains(message, "Repair the file and restart PasteSlot") || !strings.Contains(message, "original file was left untouched") || strings.Contains(message, slotTextMarker) || strings.Contains(message, clipboardTextMarker) {
		t.Fatalf("invalid-config status = %q; want actionable, content-free recovery guidance", message)
	}
}

func TestTrayStartupToggleWriteAndVerificationFailuresRemainAccurateAndContentFree(t *testing.T) {
	slotTextMarker := "slot-text-marker-3.9"
	clipboardTextMarker := "clipboard-text-marker-3.9"
	secretErr := errors.New("startup failure: " + slotTextMarker + " " + clipboardTextMarker)
	cfg := config.Defaults()
	active := activeRegistrationsFor(cfg)

	t.Run("write failure reports observed state", func(t *testing.T) {
		startup := &fakeStartupManager{state: contract.StartupState{}, setErr: secretErr}
		result, err := toggleStartupAndPersistIfConfigLoaded(context.Background(), true, cfg, active, newFakeShortcutRegistry(cfg), startup, func(config.Config) error {
			t.Fatal("persistence ran after startup write failure")
			return nil
		})
		if err == nil || result.committed || !result.known {
			t.Fatalf("toggle result = %#v, error = %v; want failed, uncommitted operation with known state", result, err)
		}
		message := startupToggleFailureMessage(err, result)
		if !strings.Contains(message, "change failed") || !strings.Contains(message, "disabled") || strings.Contains(message, "enabled") || strings.Contains(message, slotTextMarker) || strings.Contains(message, clipboardTextMarker) {
			t.Fatalf("write failure status = %q; want observed disabled state and no error detail", message)
		}
	})

	t.Run("persistence and startup rollback failures report partial recovery", func(t *testing.T) {
		startup := &fakeStartupManager{rollbackErr: secretErr}
		persistErr := errors.New("settings write failed: " + slotTextMarker + " " + clipboardTextMarker)
		persistCalled := false
		result, err := toggleStartupAndPersistIfConfigLoaded(context.Background(), true, cfg, active, newFakeShortcutRegistry(cfg), startup, func(config.Config) error {
			persistCalled = true
			return persistErr
		})
		if !errors.Is(err, errStartupRollback) || result.committed || !result.known || !result.state.Enabled || !result.state.Registered || !startup.state.Registered || startup.state.Registered != result.state.Registered || !persistCalled {
			t.Fatalf("toggle result = %#v, startup = %#v, persisted = %v, error = %v; want failed persistence with an observed, unrestored startup state", result, startup.state, persistCalled, err)
		}
		message := startupToggleFailureMessage(err, result)
		if !strings.Contains(message, "could not be saved") || !strings.Contains(message, "could not be restored") || !strings.Contains(message, "enabled") || !strings.Contains(message, "Open Settings to confirm or correct the actual state") || strings.Contains(message, slotTextMarker) || strings.Contains(message, clipboardTextMarker) {
			t.Fatalf("rollback failure status = %q; want partial recovery guidance with observed state and no error detail", message)
		}
	})

	t.Run("rollback failure with unreadable state directs the user to recheck", func(t *testing.T) {
		stateReadErr := errors.New("state read failed: " + slotTextMarker + " " + clipboardTextMarker)
		startup := &fakeStartupManager{
			rollbackErr: secretErr,
			stateResponses: []fakeStartupStateResponse{
				{state: contract.StartupState{}},
				{err: stateReadErr},
			},
		}
		result, err := toggleStartupAndPersistIfConfigLoaded(context.Background(), true, cfg, active, newFakeShortcutRegistry(cfg), startup, func(config.Config) error {
			return errors.New("settings write failed: " + slotTextMarker + " " + clipboardTextMarker)
		})
		if !errors.Is(err, errStartupRollback) || result.committed || result.known {
			t.Fatalf("toggle result = %#v, error = %v; want rollback failure and unknown actual state", result, err)
		}
		message := startupToggleFailureMessage(err, result)
		if !strings.Contains(message, "could not be saved") || !strings.Contains(message, "could not be restored") || !strings.Contains(message, "actual state is unknown") || !strings.Contains(message, "Restart PasteSlot") || strings.Contains(message, slotTextMarker) || strings.Contains(message, clipboardTextMarker) {
			t.Fatalf("rollback failure status = %q; want unknown-state recovery guidance without error detail", message)
		}
	})

	t.Run("verification mismatch reports committed preference and observed state", func(t *testing.T) {
		startup := &fakeStartupManager{
			stateResponses: []fakeStartupStateResponse{
				{state: contract.StartupState{}},
				{state: contract.StartupState{}},
			},
		}
		var persisted config.Config
		result, err := toggleStartupAndPersistIfConfigLoaded(context.Background(), true, cfg, active, newFakeShortcutRegistry(cfg), startup, func(candidate config.Config) error {
			persisted = candidate
			return nil
		})
		if !errors.Is(err, contract.ErrStartupFailed) || !result.committed || !result.known || !persisted.Settings.StartOnLogin {
			t.Fatalf("toggle result = %#v, persisted start_on_login = %v, error = %v; want committed preference and observed mismatch", result, persisted.Settings.StartOnLogin, err)
		}
		message := startupToggleFailureMessage(err, result)
		if !strings.Contains(message, "Settings were saved") || !strings.Contains(message, "could not be confirmed") || !strings.Contains(message, "disabled") || strings.Contains(message, slotTextMarker) || strings.Contains(message, clipboardTextMarker) {
			t.Fatalf("verification failure status = %q; want committed preference, observed state, and no error detail", message)
		}
	})
}

func changedShortcutConfig() (config.Config, config.Config) {
	current := config.Defaults()
	candidate := config.Defaults()
	candidate.Shortcuts.Paste = config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt}, Key: "P"}
	candidate.Shortcuts.Save = config.Shortcut{Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt}, Key: "S"}
	return current, candidate
}

type fakeShortcutRegistry struct {
	bindings   map[platform.Action]platform.Binding
	calls      []platform.Action
	failAt     map[int]error
	failAction platform.Action
	failErr    error
}

type fakeStartupManager struct {
	state          contract.StartupState
	stateErr       error
	stateCalls     int
	stateResponses []fakeStartupStateResponse
	setErr         error
	rollbackErr    error
	setCalls       int
}

type fakeStartupStateResponse struct {
	state contract.StartupState
	err   error
}

func (f *fakeStartupManager) State(context.Context) (contract.StartupState, error) {
	f.stateCalls++
	if index := f.stateCalls - 1; index < len(f.stateResponses) {
		return f.stateResponses[index].state, f.stateResponses[index].err
	}
	return f.state, f.stateErr
}

func (f *fakeStartupManager) SetEnabled(_ context.Context, enabled bool) (contract.StartupChange, error) {
	f.setCalls++
	if f.setErr != nil {
		return nil, f.setErr
	}
	previous := f.state
	f.state = contract.StartupState{Enabled: enabled, Registered: enabled}
	return &fakeStartupChange{manager: f, previous: previous, current: f.state}, nil
}

type fakeStartupChange struct {
	manager  *fakeStartupManager
	previous contract.StartupState
	current  contract.StartupState
}

func (c *fakeStartupChange) State() contract.StartupState { return c.current }

func (c *fakeStartupChange) Rollback(context.Context) error {
	if c.manager.rollbackErr != nil {
		return c.manager.rollbackErr
	}
	c.manager.state = c.previous
	return nil
}

func newFakeShortcutRegistry(cfg config.Config) *fakeShortcutRegistry {
	bindings := make(map[platform.Action]platform.Binding)
	for action, value := range map[platform.Action]config.Shortcut{platform.Paste: cfg.Shortcuts.Paste, platform.Save: cfg.Shortcuts.Save} {
		if binding, err := platform.BindingForShortcut(value); err == nil {
			bindings[action] = binding
		}
	}
	return &fakeShortcutRegistry{bindings: bindings, failAt: make(map[int]error)}
}

func activeRegistrationsFor(cfg config.Config) *shortcutRegistrations {
	active := newShortcutRegistrations()
	for action, value := range map[platform.Action]config.Shortcut{platform.Paste: cfg.Shortcuts.Paste, platform.Save: cfg.Shortcuts.Save} {
		if binding, err := platform.BindingForShortcut(value); err == nil {
			active.byAction[action] = binding
		}
	}
	return active
}

func (f *fakeShortcutRegistry) Rebind(action platform.Action, binding platform.Binding) error {
	f.calls = append(f.calls, action)
	if err := f.failAt[len(f.calls)]; err != nil {
		return err
	}
	if action == f.failAction && f.failErr != nil {
		return f.failErr
	}
	if f.bindings == nil {
		f.bindings = make(map[platform.Action]platform.Binding)
	}
	for other, active := range f.bindings {
		if other != action && active == binding {
			return platform.ErrShortcutConflict
		}
	}
	f.bindings[action] = binding
	return nil
}

func (f *fakeShortcutRegistry) Remove(action platform.Action) error {
	f.calls = append(f.calls, action)
	if err := f.failAt[len(f.calls)]; err != nil {
		return err
	}
	delete(f.bindings, action)
	return nil
}

func (f *fakeShortcutRegistry) matches(cfg config.Config) bool {
	want, err := shortcutBindings(cfg)
	if err != nil {
		return false
	}
	return f.bindings[platform.Paste] == want[platform.Paste] && f.bindings[platform.Save] == want[platform.Save]
}

func (f *fakeShortcutRegistry) matchesOnlySave(cfg config.Config) bool {
	want, err := platform.BindingForShortcut(cfg.Shortcuts.Save)
	if err != nil || len(f.bindings) != 1 {
		return false
	}
	return f.bindings[platform.Save] == want
}

func (s *shortcutRegistrations) matches(cfg config.Config) bool {
	want := activeRegistrationsFor(cfg)
	if len(s.byAction) != len(want.byAction) {
		return false
	}
	for action, binding := range want.byAction {
		if s.byAction[action] != binding {
			return false
		}
	}
	return true
}

func TestPasteCompletionMessageWarnsBeforeRetryAfterAmbiguousInput(t *testing.T) {
	for _, restored := range []bool{true, false} {
		message := pasteCompletionMessage(contract.PasteResult{TextDeliveryAmbiguous: true, ClipboardRestored: restored}, contract.ErrFailed)
		if !strings.Contains(message, "sent part of the input") || !strings.Contains(message, "Check the target") || !strings.Contains(message, "before retrying") {
			t.Errorf("message = %q, want ambiguous delivery and retry guidance", message)
		}
		if strings.Contains(message, "Paste failed") || strings.Contains(message, "Pasted the Slot 1") {
			t.Errorf("message = %q, should not claim failure or definite delivery", message)
		}
	}
}
