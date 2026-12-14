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
	mainWindowID = "main"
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
		loadStatus = "Configuration could not be loaded; using defaults for this session. " + loadErr.Error()
	}

	return withPlatformResources(
		func() (hotkeyRuntime, error) { return platform.Start() },
		func() (trayRuntime, error) {
			return startTrayWithNotice(func() (trayRuntime, error) { return platform.StartTray() }, platform.ShowMessageBox)
		},
		func(hotkeys hotkeyRuntime, tray trayRuntime) error {
			startup := []string{fmt.Sprintf("Configuration path: %s", configPath)}
			if firstRun {
				loadStatus = fmt.Sprintf("First-run defaults ready (%d slots); selected-text saving is unavailable until task 3.7.", len(initialConfig.Slots))
			}
			startup = append(startup, loadStatus)
			activeShortcuts, shortcutStatuses := registerConfiguredShortcuts(hotkeys, initialConfig)
			startup = append(startup, shortcutStatuses...)
			coordinator, coordinatorErr := appcore.NewCoordinator(initialConfig)
			if coordinatorErr != nil {
				return coordinatorErr
			}

			return ui.Run("com.pasteslot.app", func(app ui.App) ui.RootView {
				lastAction := ui.MakeState("Choose a mode to open the shared slot list.")
				settingsVisible := ui.MakeState(false)
				popupVisible := ui.MakeState(false)
				var pasteTarget contract.TargetToken
				var settingsView ui.View
				if loadErr != nil {
					settingsView = ui.Label("Settings are unavailable until the configuration file is repaired. The original file was left untouched.")
				} else {
					settingsSession, settingsErr := pasteui.NewSettingsSession(initialConfig, nil)
					if settingsErr != nil {
						settingsView = ui.Label("Settings are unavailable because configuration could not be initialized.")
					} else {
						settingsFields := pasteui.NewSettingsFields(initialConfig)
						settingsView, settingsErr = pasteui.SettingsAsync(settingsSession, settingsFields, nil, func(candidate config.Config, complete func(bool, string)) {
							runAsyncWithUI(app.Post,
								func() (string, error) {
									err := updateConfigAndShortcuts(candidate, activeShortcuts, hotkeys, func(cfg config.Config) error {
										return persistence.SaveConfig(configPath, cfg)
									})
									if err == nil {
										return "Settings saved and shortcuts updated.", nil
									}
									if errors.Is(err, platform.ErrShortcutConflict) {
										if errors.Is(err, errShortcutRollback) {
											return "Shortcut conflict; one or more previous shortcuts could not be restored. Restart PasteSlot after resolving the conflict.", err
										}
										return "Shortcut conflict. Previous settings remain active; choose another chord and retry.", err
									}
									if errors.Is(err, errShortcutRollback) {
										return "Settings update failed and one or more previous shortcuts could not be restored. Restart PasteSlot after resolving the issue.", err
									}
									return "Settings could not be applied. Previous settings remain active; check the shortcut and storage settings, then retry.", err
								},
								func(message string, err error) {
									if err == nil {
										if updated, updateErr := appcore.NewCoordinator(candidate); updateErr == nil {
											coordinator = updated
										}
									}
									complete(err == nil, message)
									lastAction.Set(message)
								},
							)
						})
						if settingsErr != nil {
							settingsView = ui.Label("Settings view could not be created.")
						}
					}
				}
				if len(startup) != 0 {
					lastAction.Set(strings.Join(startup, " | "))
				}
				openPaste := func(target contract.TargetToken) {
					if err := beginPasteWorkflow(coordinator, target); err != nil {
						if errors.Is(err, errPasteTargetMissing) {
							lastAction.Set("Paste shortcut received no usable foreground target.")
						} else {
							lastAction.Set("A paste operation is already active.")
						}
						return
					}
					pasteTarget = target
					settingsVisible.Set(false)
					popupVisible.Set(true)
					if window := app.FindWindow(mainWindowID); window != nil {
						if err := window.Show(); err != nil {
							_ = coordinator.Dispatch(appcore.Cancel{})
							pasteTarget = ""
							popupVisible.Set(false)
							lastAction.Set("Paste popup could not be shown.")
							return
						}
					}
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
					if window := app.FindWindow(mainWindowID); window != nil {
						window.RequestState(gui.WindowStateHidden)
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
				selectPasteSlot := func(slotID string) {
					effect, err := selectPasteEffect(coordinator, slotID)
					if err != nil {
						lastAction.Set("That slot is unavailable for pasting.")
						return
					}
					target := pasteTarget
					pasteTarget = ""
					popupVisible.Set(false)
					name := slotName(coordinator.State().Config, effect.SlotID)
					lastAction.Set("Pasting the " + name + ".")
					if window := app.FindWindow(mainWindowID); window != nil {
						window.RequestState(gui.WindowStateHidden)
					}
					runAsyncWithUI(app.Post,
						func() (contract.PasteResult, error) {
							return hotkeys.PasteText(context.Background(), target, effect.Text)
						},
						func(result contract.PasteResult, err error) {
							succeeded := result.TextDelivered
							if !completePasteEffect(coordinator, effect.ID, succeeded) {
								return
							}
							lastAction.Set(pasteCompletionMessage(name, result, err))
						},
					)
				}
				go func() {
					for event := range hotkeys.Events() {
						event := event
						if event.Action == platform.Save {
							app.Post(func() { lastAction.Set("Save capture is unavailable until the Windows save shortcut is verified.") })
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
							settingsVisible.Set(true)
							lastAction.Set("Settings opened from the tray.")
							if window := app.FindWindow(mainWindowID); window != nil {
								_ = window.Show()
							}
						},
						openPaste: func() {
							runAsyncWithUI(app.Post,
								func() (contract.TargetToken, error) { return hotkeys.Capture(context.Background()) },
								func(target contract.TargetToken, err error) {
									if err != nil {
										lastAction.Set(foregroundFailureMessage(err))
										return
									}
									openPaste(target)
								},
							)
						},
						quit: app.Quit,
					})
				})

				return ui.Window(mainWindowID).
					Title("PasteSlot").
					Size(640, 760).
					Content(ui.Build(func() ui.View {
						if popupVisible.Get() {
							popup, popupErr := pasteui.Popup(appcore.ModePaste, coordinator.State().Config.Slots, selectPasteSlot, cancelPaste)
							if popupErr != nil {
								return ui.Label("Paste popup could not be created.")
							}
							return popup
						}
						rows := []ui.View{
							ui.Label("PasteSlot"),
							ui.Label("Global shortcuts are stored in the local configuration and edited in Settings."),
							ui.HBox(
								ui.Button("Settings").OnClick(func() { settingsVisible.Set(true) }),
							).Spacing(12),
							ui.Label("").BindText(&lastAction),
						}
						if settingsVisible.Get() {
							rows = append(rows, settingsView)
						} else {
							rows = append(rows, ui.Label("Use the configured paste shortcut or the tray menu to choose a slot."))
						}
						return ui.VBox(rows...).Padding(20).Spacing(16)
					}))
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
	Close() error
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
	openSettings func()
	openPaste    func()
	quit         func()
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
	case contract.TrayQuit:
		if handlers.quit != nil {
			handlers.quit()
		}
	}
}

func showBuildInfo(display func(title, message string) error) error {
	if display == nil {
		return errors.New("build information display is unavailable")
	}
	return display("PasteSlot build information", buildinfo.Summary())
}

func pasteCompletionMessage(slotName string, result contract.PasteResult, err error) string {
	if result.TextDeliveryAmbiguous {
		if result.ClipboardRestored {
			return "Paste may have occurred after partial input. Check the target before retrying."
		}
		return "Paste may have occurred after partial input. Check the target and clipboard before retrying."
	}
	if result.TextDelivered && result.ClipboardRestored {
		if err != nil {
			return "Text was pasted and clipboard contents were restored; the operation ended early."
		}
		return "Pasted the " + slotName + "; previous clipboard contents were restored."
	}
	if result.TextDelivered {
		return "Text was pasted, but clipboard contents changed or could not be restored."
	}
	return "Paste failed before text delivery."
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

// runAsyncWithUI runs potentially blocking work away from the UI thread and
// delivers its result through the supplied asynchronous UI dispatcher.
func runAsyncWithUI[T any](post func(func()), operation func() (T, error), complete func(T, error)) {
	go func() {
		result, err := operation()
		post(func() { complete(result, err) })
	}()
}
