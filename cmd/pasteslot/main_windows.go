//go:build windows

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"strings"
	"sync/atomic"

	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/ui"
	"pasteslot/internal/buildinfo"
	"pasteslot/internal/config"
	"pasteslot/internal/persistence"
	contract "pasteslot/internal/platform"
	platform "pasteslot/internal/platform/windows"
	pasteui "pasteslot/internal/ui"
)

const (
	pasteMenuWidgetID = "paste-menu-button"
	saveMenuWidgetID  = "save-menu-button"
	mainWindowID      = "main"
)

type sampleSlot struct {
	key  string
	name string
	text string
}

var sampleSlots = []sampleSlot{
	{key: "1", name: "Email address", text: "hello@example.test"},
	{key: "2", name: "Meeting link", text: "https://example.test/meeting"},
	{key: "3", name: "Empty sample slot"},
}

type sampleMenuState struct {
	lastAction *ui.State[string]
	target     *contract.TargetToken
	captured   *string
	paster     contract.TextPaster
}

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
	loadStatus := "Configuration parsed and validated; the popup still uses prototype sample slots."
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
				loadStatus = fmt.Sprintf("First-run defaults ready (%d slots); saving is not implemented yet.", len(initialConfig.Slots))
			}
			startup = append(startup, loadStatus)
			activeShortcuts, shortcutStatuses := registerConfiguredShortcuts(hotkeys, initialConfig)
			startup = append(startup, shortcutStatuses...)

			return ui.Run("com.pasteslot.app", func(app ui.App) ui.RootView {
				lastAction := ui.MakeState("Choose a mode to open the shared slot list.")
				settingsVisible := ui.MakeState(false)
				var currentTarget contract.TargetToken
				var capturedText string
				var saveBusy atomic.Bool
				state := sampleMenuState{lastAction: &lastAction, target: &currentTarget, captured: &capturedText, paster: hotkeys}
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
				clearCaptureAfterMenuClose := func() {
					app.Post(func() {
						cancelCapturedSave(&capturedText)
						saveBusy.Store(false)
					})
				}
				go func() {
					for event := range hotkeys.Events() {
						event := event
						if event.Action == platform.Save {
							app.Post(func() { lastAction.Set("Save capture is unavailable until the Windows save shortcut is verified.") })
							continue
						}
						app.Post(func() {
							currentTarget = event.Target
							if currentTarget == "" {
								if event.TargetFailure == contract.FailurePermissionDenied {
									lastAction.Set("Paste target could not be captured because Windows denied access to that window.")
								} else {
									lastAction.Set("Paste shortcut received no usable foreground target.")
								}
								return
							}
							if err := openSampleMenu(app, event.Action, state); err != nil {
								lastAction.Set(fmt.Sprintf("%s shortcut could not open its menu: %v", actionLabel(event.Action), err))
								return
							}
							lastAction.Set(actionLabel(event.Action) + " global shortcut opened its menu.")
						})
					}
				}()
				go bridgeTrayEvents(tray.Events(), app.Post, func(action contract.TrayAction) {
					routeTrayAction(action, trayActionHandlers{
						openSettings: func() {
							settingsVisible.Set(true)
							lastAction.Set("Settings opened from the tray.")
						},
						openPaste: func() {
							settingsVisible.Set(false)
							if err := openSampleMenu(app, platform.Paste, state); err != nil {
								lastAction.Set("Paste popup could not be opened from the tray.")
								return
							}
							lastAction.Set("Paste popup opened from the tray.")
						},
						quit: app.Quit,
					})
				})

				return ui.Window(mainWindowID).
					Title("PasteSlot").
					Size(640, 760).
					Content(ui.Build(func() ui.View {
						rows := []ui.View{
							ui.Label("PasteSlot"),
							ui.Label("Global shortcuts are stored in the local configuration and edited in Settings."),
							ui.HBox(
								ui.Button("Settings").OnClick(func() { settingsVisible.Set(true) }),
								ui.MenuButton("Open paste popup").ID(pasteMenuWidgetID).Menu(slotMenu(app, "Paste", state)...).OnClosed(clearCaptureAfterMenuClose),
							).Spacing(12),
							ui.Label("").BindText(&lastAction),
						}
						if settingsVisible.Get() {
							rows = append(rows, settingsView)
						} else {
							rows = append(rows, ui.Label("Use the paste shortcut or Open paste popup to choose a slot."))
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

func actionLabel(action platform.Action) string {
	if action == platform.Save {
		return "Save"
	}
	return "Paste"
}

func openSampleMenu(app ui.App, action platform.Action, state sampleMenuState) error {
	return routeHotkeyToMenu(action, func(widgetID string) error {
		widget := app.FindWidget("main", widgetID)
		if widget == nil {
			return fmt.Errorf("menu widget %q is not mounted", widgetID)
		}
		button, ok := widget.(*gui.MenuButton)
		if !ok {
			return fmt.Errorf("widget %q has unexpected type %T", widgetID, widget)
		}
		mode := actionLabel(action)
		button.SetMenu(ui.Menu(slotMenu(app, mode, state)...))
		if err := button.Open(); err != nil {
			return fmt.Errorf("open menu widget %q: %w", widgetID, err)
		}
		return nil
	})
}

func routeHotkeyToMenu(action platform.Action, open func(widgetID string) error) error {
	var widgetID string
	switch action {
	case platform.Paste:
		widgetID = pasteMenuWidgetID
	case platform.Save:
		widgetID = saveMenuWidgetID
	default:
		return fmt.Errorf("unknown shortcut action %q", action)
	}
	if open == nil {
		return errors.New("menu opener is unavailable")
	}
	return open(widgetID)
}

func slotMenu(app ui.App, mode string, state sampleMenuState) []*ui.MenuItemView {
	items := make([]*ui.MenuItemView, 0, len(sampleSlots)+2)
	items = append(items, ui.MenuItem(mode+" mode — choose a slot").Enabled(false), ui.MenuSeparator())
	for index := range sampleSlots {
		slot := &sampleSlots[index]
		label := slot.key + "  " + slot.name
		if mode == "Paste" {
			items = append(items, ui.MenuItem(label, func() {
				target := *state.target
				*state.target = ""
				if slot.text == "" {
					state.lastAction.Set("Empty sample slots cannot be pasted.")
					return
				}
				slotName, slotText := snapshotSlotForPaste(slot)
				state.lastAction.Set("Pasting the " + slotName + " sample slot.")
				runAsyncWithUI(app.Post,
					func() (contract.PasteResult, error) {
						return state.paster.PasteText(context.Background(), target, slotText)
					},
					func(result contract.PasteResult, err error) {
						state.lastAction.Set(pasteCompletionMessage(slotName, result, err))
					},
				)
			}))
			continue
		}
		if slot.text == "" {
			items = append(items, ui.MenuItem(label+" (empty)", func() {
				if saveCapturedSlot(slot, *state.captured, false) {
					state.lastAction.Set("Saved selected text to " + slot.name + ".")
				} else {
					state.lastAction.Set("Save canceled; the sample slot was unchanged.")
				}
				cancelCapturedSave(state.captured)
			}))
			continue
		}
		items = append(items, ui.MenuItem(label).Submenu(
			ui.MenuItem("Replace with captured text", func() {
				if saveCapturedSlot(slot, *state.captured, true) {
					state.lastAction.Set("Replaced the " + slot.name + " sample slot after confirmation.")
				} else {
					state.lastAction.Set("Save canceled; the sample slot was unchanged.")
				}
				cancelCapturedSave(state.captured)
			}),
			ui.MenuItem("Keep current slot", func() {
				cancelCapturedSave(state.captured)
				state.lastAction.Set("Replacement declined; the sample slot was unchanged.")
			}),
		))
	}
	return items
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
		return "Pasted the " + slotName + " sample slot; previous clipboard contents were restored."
	}
	if result.TextDelivered {
		return "Text was pasted, but clipboard contents changed or could not be restored."
	}
	return "Paste failed before text delivery."
}

func snapshotSlotForPaste(slot *sampleSlot) (name, text string) {
	if slot == nil {
		return "", ""
	}
	return slot.name, slot.text
}

func saveCapturedSlot(slot *sampleSlot, captured string, confirmed bool) bool {
	if slot == nil || captured == "" || slot.text != "" && !confirmed {
		return false
	}
	slot.text = captured
	return true
}

func cancelCapturedSave(captured *string) {
	if captured != nil {
		*captured = ""
	}
}

// runAsyncWithUI runs potentially blocking work away from the UI thread and
// delivers its result through the supplied asynchronous UI dispatcher.
func runAsyncWithUI[T any](post func(func()), operation func() (T, error), complete func(T, error)) {
	go func() {
		result, err := operation()
		post(func() { complete(result, err) })
	}()
}
