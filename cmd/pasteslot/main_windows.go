//go:build windows

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"strings"

	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/ui"
	appcore "pasteslot/internal/app"
	"pasteslot/internal/buildinfo"
	"pasteslot/internal/config"
	"pasteslot/internal/persistence"
	contract "pasteslot/internal/platform"
	platform "pasteslot/internal/platform/windows"
	pasteui "pasteslot/internal/ui"
)

const (
	mainWindowID   = "main"
	pickerWindowID = "picker"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	showVersion := flag.Bool("version", false, "show build metadata and exit")
	flag.Parse()
	if *showVersion {
		return showBuildInfo(platform.ShowMessageBox)
	}
	return withSingleInstance(
		func() (instanceOwnership, error) { return platform.AcquireSingleInstance() },
		func() error { return platform.ShowMessageBox("PasteSlot", "PasteSlot is already running.") },
		runOwned,
	)
}

type instanceOwnership interface {
	Close() error
}

func withSingleInstance(
	acquire func() (instanceOwnership, error),
	showAlreadyRunning func() error,
	runOwned func() error,
) error {
	instance, err := acquire()
	if errors.Is(err, platform.ErrAlreadyRunning) {
		return showAlreadyRunning()
	}
	if err != nil {
		return err
	}
	if instance == nil {
		return errors.New("single-instance acquisition returned no ownership handle")
	}
	return errors.Join(runOwned(), instance.Close())
}

func runOwned() error {
	configPath, err := persistence.ConfigPath()
	if err != nil {
		return err
	}
	initialConfig, firstRun, loadErr := persistence.LoadConfig(configPath)
	loadStatus := "Configuration parsed and validated."
	if loadErr != nil {
		// Keep the invalid source available for recovery. Defaults are used only
		// for this prototype session and are never written over the file here.
		initialConfig = config.Defaults()
		firstRun = false
		loadStatus = "Configuration could not be loaded; using defaults for this session. Repair the file and restart."
	}
	startupManager := platform.NewStartupManager()
	startupState, startupStateErr := startupManager.State(context.Background())

	return withPlatformResources(
		func() (hotkeyRuntime, error) { return platform.Start() },
		func() (trayRuntime, error) {
			return startTrayWithNotice(func() (trayRuntime, error) { return platform.StartTray() }, platform.ShowMessageBox)
		},
		func(hotkeys hotkeyRuntime, tray trayRuntime) error {
			startupMessages := []string{}
			if firstRun {
				loadStatus = fmt.Sprintf("First-run defaults ready (%d slots).", len(initialConfig.Slots))
			}
			startupMessages = append(startupMessages, loadStatus)
			if !windowsSaveAcceptancePassed {
				startupMessages = append(startupMessages, "Selected-text saving is unavailable until Windows native acceptance is complete.")
			}
			startupMessages = append(startupMessages, startupStateMessage(startupState, startupStateErr))
			activeShortcuts, shortcutStatuses := registerConfiguredShortcuts(hotkeys, initialConfig)
			startupMessages = append(startupMessages, shortcutStatuses...)
			coordinator, coordinatorErr := appcore.NewCoordinator(initialConfig)
			if coordinatorErr != nil {
				return coordinatorErr
			}

			var buildRoot func() ui.RootView
			return ui.Run("com.pasteslot.app", func(app ui.App) ui.RootView {
				if buildRoot != nil {
					return buildRoot()
				}
				lastAction := ui.MakeState("Choose a mode to open the shared slot list.")
				settingsVisible := ui.MakeState(false)
				startupTogglePending := ui.MakeState(false)
				popupVisible := ui.MakeState(false)
				clipboardConsentVisible := ui.MakeState(false)
				overwriteVisible := ui.MakeState(false)
				workflowRevision := ui.MakeState(uint64(0))
				settingsCheckGeneration := uint64(0)
				var settingsSession *pasteui.SettingsSession
				var pasteTarget contract.TargetToken
				var saveTarget contract.TargetToken
				var cancelPicker func()
				var selectPasteSlot func(string)
				var pasteSelection pickerSelection
				lostPickerFocus := false
				saveClipboardMayHaveChanged := false
				popupMode := appcore.ModePaste
				focusPicker := func() {
					if window := app.FindWindow(pickerWindowID); window != nil && window.FocusedWidget() == nil {
						if widget := app.FindWidget(pickerWindowID, "picker-focus"); widget != nil {
							window.SetFocusedWidget(widget)
						}
					}
				}
				refreshWorkflow := func() {
					workflowRevision.Update(func(value uint64) uint64 { return value + 1 })
					app.Post(func() { app.Post(focusPicker) })
				}
				hidePicker := func() bool {
					pasteSelection.detach()
					if window := app.FindWindow(pickerWindowID); window != nil {
						window.RequestState(gui.WindowStateHidden)
						if window.State() != gui.WindowStateHidden {
							app.RequestUpdate()
							return false
						}
					}
					app.RequestUpdate()
					return true
				}
				showPicker := func(onFailure func()) {
					if window := app.FindWindow(mainWindowID); window != nil {
						window.RequestState(gui.WindowStateHidden)
					}
					app.RequestUpdate()
					app.Post(func() {
						// GOUI may defer a requested rebuild until the current callback ends.
						app.Post(func() {
							if !popupVisible.Peek() && !clipboardConsentVisible.Peek() && !overwriteVisible.Peek() {
								return
							}
							window := app.FindWindow(pickerWindowID)
							if window == nil || window.Show() != nil {
								onFailure()
							} else {
								focusPicker()
								if popupMode == appcore.ModePaste {
									widget := app.FindWidget(pickerWindowID, "picker-focus")
									if widget == nil {
										onFailure()
										return
									}
									pasteSelection.attach(widget, func(slotID string) {
										if current := app.FindWindow(pickerWindowID); current == window && current.Focused() && popupVisible.Peek() {
											selectPasteSlot(slotID)
										}
									})
								}
								window.ConnectFocus(func(focused bool) {
									if focused {
										return
									}
									if app.FindWindow(pickerWindowID) == window {
										pasteSelection.clear()
									}
									app.Post(func() {
										if current := app.FindWindow(pickerWindowID); current == window && !current.Focused() && cancelPicker != nil &&
											(popupVisible.Peek() || clipboardConsentVisible.Peek() || overwriteVisible.Peek()) {
											lostPickerFocus = true
											cancelPicker()
											lostPickerFocus = false
										}
									})
								})
							}
						})
					})
				}
				var settingsView ui.View = ui.Label("Open Settings to edit slots and shortcuts.")
				setSettingsView := func(view ui.View) {
					settingsView = view
					refreshWorkflow()
				}
				showMainWindow := func() {
					if window := app.FindWindow(mainWindowID); window != nil {
						_ = window.Show()
					}
				}
				showSettings := func() {
					if startupTogglePending.Get() {
						lastAction.Set("Wait for the Start on login update before opening Settings.")
						return
					}
					if settingsVisible.Get() {
						return
					}
					settingsVisible.Set(true)
					settingsCheckGeneration++
					generation := settingsCheckGeneration
					if loadErr != nil {
						setSettingsView(ui.Label("Settings are unavailable until the configuration file is repaired. The original file was left untouched."))
						lastAction.Set("Settings opened.")
						return
					}
					setSettingsView(ui.Label("Checking Windows startup state…"))
					runAsyncWithUI(app.Post,
						func() (contract.StartupState, error) {
							return startupManager.State(context.Background())
						},
						func(observed contract.StartupState, observeErr error) {
							if generation != settingsCheckGeneration || !settingsVisible.Get() {
								return
							}
							cfg := coordinator.State().Config
							session, settingsErr := pasteui.NewSettingsSession(cfg, nil)
							if settingsErr != nil {
								setSettingsView(ui.Label("Settings are unavailable because configuration could not be initialized."))
								lastAction.Set("Settings opened.")
								return
							}
							settingsSession = session
							var fields *pasteui.SettingsFields
							if observeErr != nil {
								fields = pasteui.NewSettingsFieldsWithStartupUnavailable(cfg, startupStateReadFailureMessage())
							} else {
								fields = pasteui.NewSettingsFieldsWithStartup(cfg, observed.Enabled, observed.Registered && !observed.Enabled)
							}
							view, settingsErr := pasteui.SettingsAsync(session, fields, func() {
								settingsCheckGeneration++
								settingsVisible.Set(false)
								settingsSession = nil
							}, func(candidate config.Config, complete func(bool, string)) {
								startupChanged := fields.StartupChanged
								runAsyncWithUI(app.Post,
									func() (string, error) {
										err := updateConfigAndShortcutsAndStartup(context.Background(), candidate, activeShortcuts, hotkeys, startupManager, startupChanged, func(cfg config.Config) error {
											return persistence.SaveConfig(configPath, cfg)
										})
										if err == nil {
											message := "Settings saved and shortcuts updated."
											if startupChanged {
												state := "disabled"
												if candidate.Settings.StartOnLogin {
													state = "enabled"
												}
												message += " Start on login is " + state + "."
											}
											return message, nil
										}
										return settingsUpdateFailureMessage(err, startupChanged), err
									},
									func(message string, err error) {
										if err == nil {
											if updated, updateErr := appcore.NewCoordinator(candidate); updateErr == nil {
												coordinator = updated
											}
										}
										complete(err == nil, message)
										if err == nil {
											app.RequestUpdate()
										}
										lastAction.Set(message)
										refreshWorkflow()
									},
								)
							})
							if settingsErr != nil {
								setSettingsView(ui.Label("Settings view could not be created."))
							} else {
								setSettingsView(view)
							}
							lastAction.Set("Settings opened.")
						})
				}
				if len(startupMessages) != 0 {
					lastAction.Set(strings.Join(startupMessages, " | "))
				}
				openPaste := func(target contract.TargetToken) {
					if handlePasteOpenRefusal(startupTogglePending.Get(), settingsVisible.Get(), func() error {
						return beginPasteWorkflow(coordinator, target)
					}, lastAction.Set, showMainWindow) {
						return
					}
					pasteTarget = target
					popupMode = appcore.ModePaste
					settingsVisible.Set(false)
					popupVisible.Set(true)
					showPicker(func() {
						_ = coordinator.Dispatch(appcore.Cancel{})
						pasteTarget = ""
						popupVisible.Set(false)
						lastAction.Set("Paste popup could not be shown.")
						hidePicker()
						showMainWindow()
					})
					lastAction.Set("Choose a configured slot to paste.")
				}
				cancelPaste := func() {
					if err := cancelPasteWorkflow(coordinator); err != nil {
						return
					}
					target := pasteTarget
					pasteTarget = ""
					popupVisible.Set(false)
					lastAction.Set("Paste canceled; the target and clipboard were not changed.")
					hidePicker()
					if lostPickerFocus {
						return
					}
					runAsyncWithUI(app.Post,
						func() (struct{}, error) { return struct{}{}, hotkeys.Restore(context.Background(), target) },
						func(_ struct{}, err error) {
							if err != nil {
								lastAction.Set("Paste canceled; Windows could not return focus to the previous target.")
							}
						},
					)
				}
				selectPasteSlot = func(slotID string) {
					pasteSelection.clear()
					effect, err := selectPasteEffect(coordinator, slotID)
					if err != nil {
						lastAction.Set("That slot is unavailable for pasting.")
						return
					}
					target := pasteTarget
					pasteTarget = ""
					popupVisible.Set(false)
					lastAction.Set("Inserting slot text.")
					if !hidePicker() {
						completePasteEffect(coordinator, effect.ID, false)
						surfaceTrayFailure("The slot picker could not be hidden. Try opening PasteSlot again.", lastAction.Set, showMainWindow)
						return
					}
					runAsyncWithUI(app.Post,
						func() (contract.PasteResult, error) {
							return hotkeys.PasteText(context.Background(), target, effect.Text)
						},
						func(result contract.PasteResult, err error) {
							succeeded := result.InputSubmitted || result.TextDelivered
							if !completePasteEffect(coordinator, effect.ID, succeeded) {
								return
							}
							message := pasteCompletionMessage(result, err)
							if err != nil || !succeeded || result.TextDeliveryAmbiguous {
								surfaceTrayFailure(message, lastAction.Set, showMainWindow)
							} else {
								lastAction.Set(message)
							}
						},
					)
				}
				var startSaveCapture func(appcore.Effect, bool)
				var cancelSave func()
				var selectSaveSlot func(string)
				var persistSave func(appcore.Effect)
				openSave := func(target contract.TargetToken) {
					if startupTogglePending.Get() {
						lastAction.Set("Wait for the Start on login update before opening the save popup.")
						return
					}
					if settingsVisible.Get() {
						lastAction.Set("Close Settings before saving selected text.")
						return
					}
					if !windowsSaveAcceptancePassed {
						lastAction.Set("Save capture is disabled until Windows native acceptance is complete.")
						return
					}
					effect, err := beginSaveWorkflow(coordinator, target)
					if err != nil {
						lastAction.Set("Save capture could not start; no slot was changed.")
						return
					}
					saveTarget = target
					saveClipboardMayHaveChanged = false
					popupMode = appcore.ModeSave
					settingsVisible.Set(false)
					popupVisible.Set(false)
					clipboardConsentVisible.Set(false)
					overwriteVisible.Set(false)
					refreshWorkflow()
					startSaveCapture(effect, false)
				}
				cancelSave = func() {
					if err := cancelSaveWorkflow(coordinator); err != nil {
						return
					}
					target := saveTarget
					saveTarget = ""
					clipboardWarning := saveClipboardMayHaveChanged
					saveClipboardMayHaveChanged = false
					popupVisible.Set(false)
					clipboardConsentVisible.Set(false)
					overwriteVisible.Set(false)
					message := "Save canceled; no slot was changed."
					if clipboardWarning {
						message += " The clipboard was not restored and may have changed."
					}
					lastAction.Set(message)
					hidePicker()
					refreshWorkflow()
					if target != "" && !lostPickerFocus {
						runAsyncWithUI(app.Post,
							func() (struct{}, error) { return struct{}{}, hotkeys.Restore(context.Background(), target) },
							func(_ struct{}, err error) {
								if err != nil {
									message := "Save canceled; Windows could not return focus to the previous target."
									if clipboardWarning {
										message += " The clipboard was not restored and may have changed."
									}
									lastAction.Set(message)
								}
							},
						)
					}
				}
				cancelPicker = func() {
					if popupMode == appcore.ModeSave {
						cancelSave()
					} else {
						cancelPaste()
					}
				}
				startSaveCapture = func(effect appcore.Effect, restoreTarget bool) {
					target := saveTarget
					runAsyncWithUI(app.Post,
						func() (saveCaptureOutcome, error) {
							if restoreTarget {
								if err := hotkeys.Restore(context.Background(), target); err != nil {
									return saveCaptureOutcome{err: err}, nil
								}
							}
							result, err := hotkeys.CaptureSelectedText(context.Background(), target, contract.CaptureOptions{AllowClipboardReplacement: effect.AllowClipboardReplacement})
							return saveCaptureOutcome{result: result, err: err}, nil
						},
						func(outcome saveCaptureOutcome, _ error) {
							if errors.Is(outcome.err, contract.ErrClipboardNotPreservable) && !effect.AllowClipboardReplacement {
								transition := coordinator.Dispatch(appcore.CaptureNeedsClipboardConsent{ID: effect.ID})
								if transition.Err != nil {
									return
								}
								popupVisible.Set(false)
								clipboardConsentVisible.Set(true)
								showPicker(func() {
									_ = cancelSaveWorkflow(coordinator)
									saveTarget = ""
									clipboardConsentVisible.Set(false)
									lastAction.Set("Clipboard preservation needs your confirmation, but the prompt could not be shown. No copy was requested.")
									hidePicker()
									refreshWorkflow()
									showMainWindow()
								})
								lastAction.Set("Clipboard formats cannot be safely restored. Continue once to allow clipboard replacement, or cancel.")
								refreshWorkflow()
								return
							}
							if outcome.err != nil {
								saveClipboardMayHaveChanged = outcome.result.ClipboardMayHaveChanged
								transition := coordinator.Dispatch(appcore.CaptureFailed{ID: effect.ID, ClipboardMayHaveChanged: saveClipboardMayHaveChanged})
								if transition.Err != nil {
									return
								}
								saveTarget = ""
								clipboardConsentVisible.Set(false)
								popupVisible.Set(false)
								if saveClipboardMayHaveChanged {
									message := saveCaptureAcceptanceDiagnostic(outcome.err)
									if message == "" {
										message = saveCaptureFailureMessage(outcome.err, true)
									} else {
										message += " Clipboard may have changed; no slot was saved."
									}
									lastAction.Set(message)
									saveClipboardMayHaveChanged = false
								} else {
									lastAction.Set(saveCaptureFailureMessage(outcome.err, false))
								}
								if window := app.FindWindow(mainWindowID); window != nil {
									_ = window.Show()
								}
								refreshWorkflow()
								return
							}
							transition := coordinator.Dispatch(appcore.CaptureSucceeded{ID: effect.ID, Text: outcome.result.Text, ClipboardRestored: outcome.result.ClipboardRestored})
							if transition.Err != nil {
								return
							}
							saveClipboardMayHaveChanged = !outcome.result.ClipboardRestored
							popupMode = appcore.ModeSave
							clipboardConsentVisible.Set(false)
							overwriteVisible.Set(false)
							popupVisible.Set(true)
							if outcome.result.ClipboardRestored {
								lastAction.Set("Fresh selected text captured. Choose a slot to save it.")
							} else {
								lastAction.Set("Fresh selected text captured; clipboard was not restored. Choose a slot to save it.")
							}
							showPicker(func() {
								_ = cancelSaveWorkflow(coordinator)
								popupVisible.Set(false)
								saveTarget = ""
								clipboardWarning := saveClipboardMayHaveChanged
								message := "Save picker could not be shown. No slot was changed."
								if clipboardWarning {
									message += " The clipboard was not restored and may have changed."
								}
								lastAction.Set(message)
								saveClipboardMayHaveChanged = false
								if target != "" {
									runAsyncWithUI(app.Post,
										func() (struct{}, error) { return struct{}{}, hotkeys.Restore(context.Background(), target) },
										func(_ struct{}, restoreErr error) {
											if restoreErr != nil {
												message := "Save picker could not be shown and Windows could not return focus to the previous target."
												if clipboardWarning {
													message += " The clipboard was not restored and may have changed."
												}
												lastAction.Set(message)
											}
										},
									)
								}
								hidePicker()
								refreshWorkflow()
								showMainWindow()
							})
							refreshWorkflow()
						},
					)
				}
				selectSaveSlot = func(slotID string) {
					transition := coordinator.Dispatch(appcore.SelectSlot{SlotID: slotID})
					if transition.Err != nil {
						lastAction.Set("That slot is unavailable for saving.")
						return
					}
					if transition.Effect == nil {
						if transition.State.Phase == appcore.PhaseConfirmingReplace {
							overwriteVisible.Set(true)
							lastAction.Set("Confirm whether to replace the selected slot.")
							refreshWorkflow()
						}
						return
					}
					persistSave(*transition.Effect)
				}
				persistSave = func(effect appcore.Effect) {
					target := saveTarget
					saveTarget = ""
					clipboardWarning := saveClipboardMayHaveChanged
					saveClipboardMayHaveChanged = false
					popupVisible.Set(false)
					clipboardConsentVisible.Set(false)
					overwriteVisible.Set(false)
					hidePicker()
					refreshWorkflow()
					runAsyncWithUI(app.Post,
						func() (saveWorkflowOutcome, error) {
							writeErr := persistSaveEffect(effect, func(candidate config.Config) error {
								return persistence.SaveConfig(configPath, candidate)
							})
							var focusErr error
							if target != "" {
								focusErr = hotkeys.Restore(context.Background(), target)
							}
							return saveWorkflowOutcome{writeErr: writeErr, focusErr: focusErr, clipboardMayHaveChanged: clipboardWarning}, nil
						},
						func(outcome saveWorkflowOutcome, _ error) {
							if !completeSaveEffect(coordinator, effect.ID, outcome.writeErr == nil) {
								return
							}
							if outcome.writeErr != nil {
								lastAction.Set("Save failed; the previous slot value remains unchanged.")
							} else {
								lastAction.Set("Saved selected text to " + slotName(coordinator.State().Config, effect.SlotID) + ".")
							}
							if outcome.clipboardMayHaveChanged {
								lastAction.Set(lastAction.Get() + " The clipboard was not restored and may have changed.")
							}
							if outcome.focusErr != nil {
								lastAction.Set(lastAction.Get() + " Windows could not return focus to the previous target.")
							}
							refreshWorkflow()
						},
					)
				}
				continueSaveCapture := func() {
					transition := coordinator.Dispatch(appcore.ContinueWithoutClipboardRestore{})
					if transition.Err != nil || transition.Effect == nil {
						return
					}
					clipboardConsentVisible.Set(false)
					hidePicker()
					lastAction.Set("Retrying selected-text capture with one-time clipboard replacement consent.")
					refreshWorkflow()
					startSaveCapture(*transition.Effect, true)
				}
				declineOverwrite := func() {
					transition := coordinator.Dispatch(appcore.ConfirmOverwrite{Accepted: false})
					if transition.Err != nil {
						return
					}
					overwriteVisible.Set(false)
					lastAction.Set("Current slot kept. Choose another slot or press Escape to cancel.")
					refreshWorkflow()
				}
				confirmOverwrite := func() {
					transition := coordinator.Dispatch(appcore.ConfirmOverwrite{Accepted: true})
					if transition.Err == nil && transition.Effect != nil {
						persistSave(*transition.Effect)
					}
				}
				go func() {
					for event := range hotkeys.Events() {
						event := event
						if event.Action == platform.Save {
							if !windowsSaveAcceptancePassed {
								app.Post(func() { lastAction.Set("Save capture is disabled until Windows native acceptance is complete.") })
								continue
							}
							app.Post(func() {
								if event.Target == "" {
									lastAction.Set("Save shortcut received no usable foreground target; no slot was changed.")
									return
								}
								openSave(event.Target)
							})
							continue
						}
						app.Post(func() {
							if event.Target == "" {
								if event.TargetFailure == contract.FailurePermissionDenied {
									lastAction.Set("Paste target could not be captured because Windows denied access to that window.")
								} else {
									lastAction.Set("Paste shortcut received no usable foreground target.")
								}
								return
							}
							openPaste(event.Target)
						})
					}
				}()
				go bridgeTrayEvents(tray.Events(), app.Post, func(action contract.TrayAction) {
					routeTrayAction(action, trayActionHandlers{
						openSettings: func() {
							showSettings()
							if window := app.FindWindow(mainWindowID); window != nil {
								_ = window.Show()
							}
						},
						openPaste: func() {
							runAsyncWithUI(app.Post,
								func() (contract.TargetToken, error) { return hotkeys.Capture(context.Background()) },
								func(target contract.TargetToken, err error) {
									if err != nil {
										surfaceTrayFailure(foregroundFailureMessage(err), lastAction.Set, func() {
											if window := app.FindWindow(mainWindowID); window != nil {
												_ = window.Show()
											}
										})
										return
									}
									openPaste(target)
								},
							)
						},
						toggleStartup: func() {
							runStartupToggleIfAllowed(
								startupTogglePending.Get(),
								settingsVisible.Get() || popupVisible.Get() || clipboardConsentVisible.Get() || overwriteVisible.Get(),
								lastAction.Set,
								showMainWindow,
								func() {
									current := coordinator.State().Config
									startupTogglePending.Set(true)
									runAsyncWithUI(app.Post,
										func() (startupToggleResult, error) {
											return toggleStartupAndPersistIfConfigLoaded(context.Background(), loadErr == nil, current, activeShortcuts, hotkeys, startupManager, func(cfg config.Config) error {
												return persistence.SaveConfig(configPath, cfg)
											})
										},
										func(result startupToggleResult, err error) {
											startupTogglePending.Set(false)
											if err != nil {
												if result.committed {
													if updated, updateErr := appcore.NewCoordinator(result.config); updateErr == nil {
														coordinator = updated
													}
												}
												surfaceTrayFailure(startupToggleFailureMessage(err, result), lastAction.Set, func() {
													if window := app.FindWindow(mainWindowID); window != nil {
														_ = window.Show()
													}
												})
												return
											}
											if updated, updateErr := appcore.NewCoordinator(result.config); updateErr == nil {
												coordinator = updated
											}
											lastAction.Set(startupStateMessage(result.state, nil))
										},
									)
								},
							)
						},
						quit: app.Quit,
					})
				})

				mainContent := ui.Build(func() ui.View {
					_ = workflowRevision.Get()
					if settingsVisible.Get() {
						return settingsView
					}
					return pasteui.StatusView(coordinator.State().Config, lastAction.Get(), showSettings)
				})
				pickerContent := ui.Build(func() ui.View {
					_ = workflowRevision.Get()
					if clipboardConsentVisible.Get() {
						return pasteui.ClipboardReplacementConsent(continueSaveCapture, cancelSave)
					}
					if overwriteVisible.Get() {
						state := coordinator.State()
						return pasteui.OverwriteConfirmation(slotName(state.Config, state.SelectedSlotID), confirmOverwrite, declineOverwrite, cancelSave)
					}
					if popupVisible.Get() {
						state := coordinator.State()
						var popup ui.View
						var popupErr error
						if popupMode == appcore.ModePaste {
							popup, popupErr = pasteui.PopupWithDeferredSelection(state.Config.Slots, selectPasteSlot, cancelPaste, pasteSelection.arm, pasteSelection.clear)
						} else {
							popup, popupErr = pasteui.PopupWithCapture(popupMode, state.Config.Slots, state.CapturedText, selectSaveSlot, cancelSave)
						}
						if popupErr != nil {
							return ui.Label("Paste popup could not be created.")
						}
						return popup
					}
					return ui.Label("No active slot selection.")
				})
				buildRoot = func() ui.RootView {
					preference := coordinator.State().Config.Settings.Theme
					theme := pasteui.EffectiveTheme(preference, app.Settings().ColorScheme())
					mainWindow := ui.Window(mainWindowID).Title("PasteSlot").Size(720, 620).MinSize(580, 440).
						OnCloseRequest(func(allow *bool) {
							*allow = false
							if settingsSession != nil && settingsSession.Saving() {
								lastAction.Set("Settings are still being applied. Wait for the result before closing.")
								return
							}
							if settingsVisible.Get() {
								settingsCheckGeneration++
								settingsVisible.Set(false)
								settingsSession = nil
								refreshWorkflow()
							}
							if window := app.FindWindow(mainWindowID); window != nil {
								window.RequestState(gui.WindowStateHidden)
							}
						}).Content(mainContent)
					windows := []ui.WindowView{mainWindow}
					if popupVisible.Peek() || clipboardConsentVisible.Peek() || overwriteVisible.Peek() {
						picker := ui.Window(pickerWindowID).Title("PasteSlot").Size(600, 620).Center(true).NoKeepRunning(true).
							OnCloseRequest(func(allow *bool) {
								*allow = false
								if popupMode == appcore.ModeSave {
									cancelSave()
								} else {
									cancelPaste()
								}
							}).Content(pickerContent)
						windows = append(windows, picker)
					}
					return ui.Root().StyleSheet(pasteui.StyleSheet(theme)).Windows(windows...)
				}
				return buildRoot()
			})
		},
	)
}

func startTrayWithNotice(start func() (trayRuntime, error), notify func(string, string) error) (trayRuntime, error) {
	tray, err := start()
	if err == nil {
		return tray, nil
	}
	if notify == nil {
		return nil, err
	}
	return nil, errors.Join(err, notify("PasteSlot", "The system tray could not be initialized. PasteSlot will close; check Windows notification area access and try again."))
}

type hotkeyRuntime interface {
	Events() <-chan platform.Event
	Rebind(platform.Action, platform.Binding) error
	Remove(platform.Action) error
	Capture(context.Context) (contract.TargetToken, error)
	Restore(context.Context, contract.TargetToken) error
	PasteText(context.Context, contract.TargetToken, string) (contract.PasteResult, error)
	CaptureSelectedText(context.Context, contract.TargetToken, contract.CaptureOptions) (contract.CaptureResult, error)
	Close() error
}

type saveCaptureOutcome struct {
	result contract.CaptureResult
	err    error
}

type saveWorkflowOutcome struct {
	writeErr                error
	focusErr                error
	clipboardMayHaveChanged bool
}

type trayRuntime interface {
	Events() <-chan contract.TrayEvent
	Close() error
}

func withPlatformResources(
	startHotkeys func() (hotkeyRuntime, error),
	startTray func() (trayRuntime, error),
	run func(hotkeyRuntime, trayRuntime) error,
) error {
	hotkeys, err := startHotkeys()
	if err != nil {
		return fmt.Errorf("start global shortcuts: %w", err)
	}
	if hotkeys == nil {
		return errors.New("global shortcut startup returned no adapter")
	}
	tray, err := startTray()
	if err != nil {
		return errors.Join(fmt.Errorf("start system tray: %w", err), hotkeys.Close())
	}
	if tray == nil {
		return errors.Join(errors.New("system tray startup returned no adapter"), hotkeys.Close())
	}
	runErr := run(hotkeys, tray)
	return errors.Join(runErr, tray.Close(), hotkeys.Close())
}

type trayActionHandlers struct {
	openSettings  func()
	openPaste     func()
	toggleStartup func()
	quit          func()
}

func bridgeTrayEvents(events <-chan contract.TrayEvent, post func(func()), route func(contract.TrayAction)) {
	for event := range events {
		event := event
		post(func() { route(event.Action) })
	}
}

func routeTrayAction(action contract.TrayAction, handlers trayActionHandlers) {
	switch action {
	case contract.TrayOpenSettings:
		if handlers.openSettings != nil {
			handlers.openSettings()
		}
	case contract.TrayOpenPaste:
		if handlers.openPaste != nil {
			handlers.openPaste()
		}
	case contract.TrayToggleStartup:
		if handlers.toggleStartup != nil {
			handlers.toggleStartup()
		}
	case contract.TrayQuit:
		if handlers.quit != nil {
			handlers.quit()
		}
	}
}

func startupStateMessage(state contract.StartupState, err error) string {
	if err != nil {
		return startupStateReadFailureMessage()
	}
	if state.Enabled {
		return "Start on login is enabled for this executable. Windows may delay starting it after sign-in."
	}
	if state.Registered {
		return "A Start on login entry exists for a different executable. Open Settings to replace or remove it."
	}
	return "Start on login is disabled."
}

func startupStateReadFailureMessage() string {
	return "Start on login state is unknown because Windows could not be read. Open Settings to retry; PasteSlot will not assume a state."
}

func startupToggleFailureMessage(err error, result startupToggleResult) string {
	if errors.Is(err, errStartupConfigUnavailable) {
		return "Start on login cannot be changed because the configuration file could not be loaded. Repair the file and restart PasteSlot; the original file was left untouched."
	}
	if errors.Is(err, platform.ErrStartupCommandTooLong) {
		return startupCommandTooLongMessage()
	}
	if errors.Is(err, errStartupRollback) || errors.Is(err, platform.ErrStartupRollback) {
		prefix := "Settings could not be saved and the Start on login state could not be restored. "
		if result.known {
			return prefix + startupStateMessage(result.state, nil) + " Open Settings to confirm or correct the actual state."
		}
		return prefix + "The actual state is unknown. Restart PasteSlot and reopen Settings to check it."
	}
	if result.known {
		prefix := "Start on login change failed. "
		if result.committed {
			prefix = "Settings were saved, but startup state could not be confirmed. "
		}
		return prefix + startupStateMessage(result.state, nil)
	}
	if result.committed {
		return "Settings were saved, but Start on login state is unknown. Open Settings to check it."
	}
	return "Start on login state is unknown. Open Settings to check it; no success was reported."
}

// surfaceTrayFailure stores the already-sanitized tray error before showing
// the window, so the message is visible when a minimized window is restored.
func surfaceTrayFailure(message string, setStatus func(string), showWindow func()) {
	if setStatus != nil {
		setStatus(message)
	}
	if showWindow != nil {
		showWindow()
	}
}

// handlePasteOpenRefusal applies the shared paste-popup preconditions. It
// returns true after presenting a fixed refusal status and never starts a
// workflow on a refused request.
func handlePasteOpenRefusal(
	startupTogglePending bool,
	settingsVisible bool,
	begin func() error,
	setStatus func(string),
	showWindow func(),
) bool {
	var message string
	switch {
	case startupTogglePending:
		message = "Wait for the Start on login update before opening the paste popup."
	case settingsVisible:
		message = "Close Settings before opening the paste popup."
	default:
		err := appcore.ErrInvalidAction
		if begin != nil {
			err = begin()
		}
		if err == nil {
			return false
		}
		if errors.Is(err, errPasteTargetMissing) {
			message = "Paste shortcut received no usable foreground target."
		} else {
			message = "A paste operation is already active."
		}
	}
	surfaceTrayFailure(message, setStatus, showWindow)
	return true
}

// runStartupToggleIfAllowed surfaces existing guard messages before returning
// from refused tray actions. The start callback owns all OS and persistence
// work and is invoked only when both preconditions pass.
func runStartupToggleIfAllowed(
	togglePending bool,
	workflowActive bool,
	setStatus func(string),
	showWindow func(),
	start func(),
) bool {
	if togglePending {
		surfaceTrayFailure("A Start on login update is already in progress.", setStatus, showWindow)
		return false
	}
	if workflowActive {
		surfaceTrayFailure("Finish or cancel the active workflow before changing Start on login.", setStatus, showWindow)
		return false
	}
	if start != nil {
		start()
	}
	return true
}

func settingsUpdateFailureMessage(err error, startupChanged bool) string {
	startupRollbackFailed := errors.Is(err, errStartupRollback) || errors.Is(err, platform.ErrStartupRollback)
	shortcutRollbackFailed := errors.Is(err, errShortcutRollback)
	shortcutConflict := errors.Is(err, platform.ErrShortcutConflict)

	if startupRollbackFailed {
		if shortcutRollbackFailed {
			if shortcutConflict {
				return "Shortcut conflict; previous shortcut registrations and Start on login could not be restored. Restart PasteSlot and reopen Settings to check the actual startup state."
			}
			return "Settings could not be saved; previous shortcut registrations and Start on login could not be restored. Restart PasteSlot and reopen Settings to check the actual startup state."
		}
		if shortcutConflict {
			return "Shortcut conflict; the Start on login state could not be restored. Reopen Settings to check the actual state, then choose another chord."
		}
		return "Settings could not be saved and the Start on login state could not be restored. Reopen Settings to check the actual state."
	}
	if shortcutRollbackFailed {
		if shortcutConflict {
			return "Shortcut conflict; one or more previous shortcuts could not be restored. Restart PasteSlot after resolving the conflict."
		}
		return "Settings update failed and one or more previous shortcuts could not be restored. Restart PasteSlot after resolving the issue."
	}
	if shortcutConflict {
		return "Shortcut conflict. Previous settings remain active; choose another chord and retry."
	}
	if errors.Is(err, platform.ErrStartupCommandTooLong) {
		return startupCommandTooLongMessage()
	}
	if startupChanged && errors.Is(err, contract.ErrStartupFailed) {
		return "Windows could not verify the Start on login change. The actual state is unknown; reopen Settings to check it."
	}
	if startupChanged {
		return "Start on login could not be changed. Your settings draft remains available to retry."
	}
	return "Settings could not be applied. Previous settings remain active; check the shortcut and storage settings, then retry."
}
func startupCommandTooLongMessage() string {
	return "Windows cannot register this executable at the current path because the Run command exceeds 260 characters. Move PasteSlot to a shorter path and try again; an existing startup entry can still be removed."
}

func showBuildInfo(display func(title, message string) error) error {
	if display == nil {
		return errors.New("build information display is unavailable")
	}
	return display("PasteSlot build information", buildinfo.Summary())
}

func pasteCompletionMessage(result contract.PasteResult, err error) string {
	switch {
	case result.TextDeliveryAmbiguous:
		message := "Windows sent part of the input. Check the target before retrying."
		if !result.ClipboardUntouched && !result.ClipboardRestored {
			message += " Check the clipboard too."
		}
		return message
	case result.InputSubmitted || result.TextDelivered:
		if result.ClipboardUntouched {
			return "Windows queued the slot text. The clipboard was untouched."
		}
		if result.ClipboardRestored {
			return "Windows queued the paste shortcut and restored the clipboard."
		}
		return "Windows queued the paste shortcut. Check the target and clipboard before retrying."
	}
	var failure *contract.Failure
	if !errors.As(err, &failure) {
		return "Paste stopped before sending input. Try again."
	}
	message := pasteFailureMessage(failure.Stage, err)
	if hasClipboardRestoreFailure(err) {
		message += " Check the clipboard before retrying."
	}
	return message
}

func pasteFailureMessage(stage contract.FailureStage, err error) string {
	switch {
	case errors.Is(err, contract.ErrClipboardNotPreservable):
		return "Paste stopped to preserve your clipboard. Copy plain text and try again."
	case stage == contract.FailureStageClipboardOpen:
		return "Windows could not open the clipboard. Try again."
	case stage == contract.FailureStageClipboardSequence:
		return "The clipboard changed before PasteSlot could send input. Try again."
	case stage == contract.FailureStageClipboardSnapshot:
		return "Windows could not prepare the clipboard for paste. Try again."
	case stage == contract.FailureStageTargetResolution, stage == contract.FailureStageForegroundCheck:
		return "PasteSlot could not return to the target. Focus the field and try again."
	case stage == contract.FailureStagePasteModifiers:
		return "Release Ctrl, Shift, Alt and Windows keys, then try again."
	case stage == contract.FailureStagePasteText:
		return "Windows could not insert the text in that slot."
	case stage == contract.FailureStagePasteInput:
		return "Windows blocked the input. Focus a regular, non-elevated window and try again."
	default:
		return "Paste stopped before sending input. Try again."
	}
}

func hasClipboardRestoreFailure(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range joined.Unwrap() {
			if hasClipboardRestoreFailure(cause) {
				return true
			}
		}
		return false
	}
	var failure *contract.Failure
	return errors.As(err, &failure) && failure.Stage == contract.FailureStageClipboardRestore
}

func saveCaptureFailureMessage(err error, clipboardMayHaveChanged bool) string {
	message := "Selected text could not be captured"
	switch {
	case errors.Is(err, contract.ErrClipboardOwnerMismatch):
		message = "Windows could not verify that the selected target produced the clipboard data"
	case errors.Is(err, contract.ErrStale):
		message = "Fresh text from the selected target could not be verified"
	case errors.Is(err, contract.ErrTimeout):
		message = "Capture timed out before fresh text was available"
	case errors.Is(err, contract.ErrPermissionDenied):
		message = "Windows denied access needed for selected-text capture"
	case errors.Is(err, contract.ErrUnsupported):
		message = "Selected-text capture is unsupported for this target"
	}
	if clipboardMayHaveChanged {
		message += "; the clipboard may have changed"
	}
	return message + "; no slot was saved."
}

func slotName(cfg config.Config, id string) string {
	for _, slot := range cfg.Slots {
		if slot.ID == id {
			return slot.Name
		}
	}
	return "selected slot"
}

func foregroundFailureMessage(err error) string {
	if errors.Is(err, contract.ErrPermissionDenied) {
		return "Windows denied access to the foreground target."
	}
	return "PasteSlot could not capture a usable foreground target."
}

var errPasteTargetMissing = errors.New("paste target is unavailable")
var errSaveTargetMissing = errors.New("save target is unavailable")

func beginPasteWorkflow(coordinator *appcore.Coordinator, target contract.TargetToken) error {
	if target == "" {
		return errPasteTargetMissing
	}
	if coordinator == nil {
		return appcore.ErrInvalidAction
	}
	return coordinator.Dispatch(appcore.OpenPopup{Mode: appcore.ModePaste}).Err
}

func selectPasteEffect(coordinator *appcore.Coordinator, slotID string) (appcore.Effect, error) {
	if coordinator == nil {
		return appcore.Effect{}, appcore.ErrInvalidAction
	}
	transition := coordinator.Dispatch(appcore.SelectSlot{SlotID: slotID})
	if transition.Err != nil {
		return appcore.Effect{}, transition.Err
	}
	if transition.Effect == nil || transition.Effect.Kind != appcore.EffectPaste {
		return appcore.Effect{}, appcore.ErrInvalidAction
	}
	return *transition.Effect, nil
}

func cancelPasteWorkflow(coordinator *appcore.Coordinator) error {
	if coordinator == nil {
		return appcore.ErrInvalidAction
	}
	return coordinator.Dispatch(appcore.Cancel{}).Err
}

func completePasteEffect(coordinator *appcore.Coordinator, id appcore.OperationID, succeeded bool) bool {
	if coordinator == nil || coordinator.Dispatch(appcore.OperationCompleted{ID: id, Succeeded: succeeded}).Err != nil {
		return false
	}
	return true
}

func beginSaveWorkflow(coordinator *appcore.Coordinator, target contract.TargetToken) (appcore.Effect, error) {
	if coordinator == nil || target == "" {
		return appcore.Effect{}, errSaveTargetMissing
	}
	if transition := coordinator.Dispatch(appcore.OpenPopup{Mode: appcore.ModeSave}); transition.Err != nil {
		return appcore.Effect{}, transition.Err
	}
	transition := coordinator.Dispatch(appcore.BeginCapture{})
	if transition.Err != nil || transition.Effect == nil || transition.Effect.Kind != appcore.EffectCapture {
		_ = coordinator.Dispatch(appcore.Cancel{})
		if transition.Err == nil {
			transition.Err = appcore.ErrInvalidAction
		}
		return appcore.Effect{}, transition.Err
	}
	return *transition.Effect, nil
}

func continueSaveCapture(coordinator *appcore.Coordinator) (appcore.Effect, error) {
	if coordinator == nil {
		return appcore.Effect{}, appcore.ErrInvalidAction
	}
	transition := coordinator.Dispatch(appcore.ContinueWithoutClipboardRestore{})
	if transition.Err != nil || transition.Effect == nil || transition.Effect.Kind != appcore.EffectCapture || !transition.Effect.AllowClipboardReplacement {
		if transition.Err == nil {
			transition.Err = appcore.ErrInvalidAction
		}
		return appcore.Effect{}, transition.Err
	}
	return *transition.Effect, nil
}

func cancelSaveWorkflow(coordinator *appcore.Coordinator) error {
	if coordinator == nil {
		return appcore.ErrInvalidAction
	}
	return coordinator.Dispatch(appcore.Cancel{}).Err
}

func completeSaveEffect(coordinator *appcore.Coordinator, id appcore.OperationID, succeeded bool) bool {
	if coordinator == nil || coordinator.Dispatch(appcore.OperationCompleted{ID: id, Succeeded: succeeded}).Err != nil {
		return false
	}
	return true
}

func persistSaveEffect(effect appcore.Effect, persist func(config.Config) error) error {
	if effect.Kind != appcore.EffectSave || effect.Candidate == nil || persist == nil {
		return appcore.ErrInvalidAction
	}
	return persist(*effect.Candidate)
}

// runAsyncWithUI runs potentially blocking work away from the UI thread and
// delivers its result through the supplied asynchronous UI dispatcher.
func runAsyncWithUI[T any](post func(func()), operation func() (T, error), complete func(T, error)) {
	go func() {
		result, err := operation()
		post(func() { complete(result, err) })
	}()
}
