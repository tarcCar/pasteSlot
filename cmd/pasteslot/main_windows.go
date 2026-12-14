//go:build windows

package main

import (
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
	platform "pasteslot/internal/platform/windows"
	pasteui "pasteslot/internal/ui"
)

const (
	pasteMenuWidgetID = "paste-menu-button"
	saveMenuWidgetID  = "save-menu-button"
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
	target     *uintptr
	captured   *string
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

	hotkeys, err := platform.Start()
	if err != nil {
		return err
	}
	defer func() {
		if err := hotkeys.Close(); err != nil {
			log.Printf("shortcut cleanup failed: %v", err)
		}
	}()

	startup := []string{fmt.Sprintf("Configuration path: %s", configPath)}
	if firstRun {
		loadStatus = fmt.Sprintf("First-run defaults ready (%d slots); saving is not implemented yet.", len(initialConfig.Slots))
	}
	startup = append(startup, loadStatus)
	activeShortcuts, shortcutStatuses := registerConfiguredShortcuts(hotkeys, initialConfig)
	startup = append(startup, shortcutStatuses...)

	return ui.Run("com.pasteslot.app", func(app ui.App) ui.RootView {
		lastAction := ui.MakeState("Choose a mode to open the shared slot list.")
		var currentTarget uintptr
		var capturedText string
		var saveBusy atomic.Bool
		state := sampleMenuState{lastAction: &lastAction, target: &currentTarget, captured: &capturedText}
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
					if !saveBusy.CompareAndSwap(false, true) {
						app.Post(func() { lastAction.Set("A save capture is already in progress.") })
						continue
					}
					runAsyncWithUI(app.Post,
						func() (string, error) {
							return platform.CopySelectedText(event.Target)
						},
						func(text string, err error) {
							currentTarget = event.Target
							if err != nil {
								cancelCapturedSave(&capturedText)
								saveBusy.Store(false)
								lastAction.Set("Save capture failed: " + err.Error())
								return
							}
							capturedText = text
							if err := openSampleMenu(app, platform.Save, state); err != nil {
								cancelCapturedSave(&capturedText)
								saveBusy.Store(false)
								lastAction.Set(fmt.Sprintf("Save shortcut could not open its menu: %v", err))
								return
							}
							lastAction.Set("Fresh selected text captured. Choose an empty slot or confirm replacement.")
						},
					)
					continue
				}
				app.Post(func() {
					currentTarget = event.Target
					if currentTarget == 0 {
						lastAction.Set("Paste shortcut received no foreground target.")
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

		return ui.Window("main").
			Title("PasteSlot popup prototype").
			Size(640, 760).
			Content(ui.VBox(
				ui.Label("PasteSlot shared popup prototype"),
				ui.Label("Global shortcuts are stored in the local configuration and edited below."),
				ui.Label("Save requests Ctrl+C from the prior foreground app; Escape cancels without changing a sample slot."),
				ui.HBox(
					ui.MenuButton("Open paste popup").ID(pasteMenuWidgetID).Menu(slotMenu(app, "Paste", state)...).OnClosed(clearCaptureAfterMenuClose),
					ui.MenuButton("Open save popup").ID(saveMenuWidgetID).Menu(slotMenu(app, "Save", state)...).OnClosed(clearCaptureAfterMenuClose),
				).Spacing(12),
				ui.Label("").BindText(&lastAction),
				settingsView,
			).Padding(20).Spacing(16))
	})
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
				*state.target = 0
				if slot.text == "" {
					state.lastAction.Set("Empty sample slots cannot be pasted.")
					return
				}
				slotName, slotText := snapshotSlotForPaste(slot)
				state.lastAction.Set("Pasting the " + slotName + " sample slot.")
				runAsyncWithUI(app.Post,
					func() (struct{}, error) {
						return struct{}{}, platform.PasteText(target, slotText)
					},
					func(_ struct{}, err error) {
						if err != nil {
							state.lastAction.Set("Paste failed: " + err.Error())
							return
						}
						state.lastAction.Set("Pasted the " + slotName + " sample slot; previous plain-text clipboard contents were restored.")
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
