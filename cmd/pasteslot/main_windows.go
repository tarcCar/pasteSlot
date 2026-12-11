//go:build windows

package main

import (
	"flag"
	"fmt"
	"log"
	"strings"

	"github.com/golang-gui/goui/ui"
	platform "pasteslot/internal/platform/windows"
)

type sampleSlot struct {
	key  string
	name string
}

var sampleSlots = []sampleSlot{
	{key: "1", name: "Email address"},
	{key: "2", name: "Meeting link"},
	{key: "3", name: "Terminal command"},
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	pasteChord := flag.String("paste-hotkey", "CTRL+SHIFT+V", "global shortcut for the paste sample")
	saveChord := flag.String("save-hotkey", "CTRL+SHIFT+C", "global shortcut for the save sample")
	flag.Parse()

	pasteBinding, err := platform.ParseBinding(*pasteChord)
	if err != nil {
		return fmt.Errorf("paste shortcut: %w", err)
	}
	saveBinding, err := platform.ParseBinding(*saveChord)
	if err != nil {
		return fmt.Errorf("save shortcut: %w", err)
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

	var startup []string
	if err := hotkeys.Rebind(platform.Paste, pasteBinding); err != nil {
		startup = append(startup, "Paste shortcut unavailable: "+err.Error())
	} else {
		startup = append(startup, "Paste shortcut registered: "+*pasteChord)
	}
	if err := hotkeys.Rebind(platform.Save, saveBinding); err != nil {
		startup = append(startup, "Save shortcut unavailable: "+err.Error())
	} else {
		startup = append(startup, "Save shortcut registered: "+*saveChord)
	}

	return ui.Run("com.pasteslot.app", func(app ui.App) ui.RootView {
		lastAction := ui.MakeState("Choose a mode to open the shared slot list.")
		if len(startup) != 0 {
			lastAction.Set(strings.Join(startup, " | "))
		}
		go func() {
			for event := range hotkeys.Events() {
				event := event
				app.Post(func() {
					mode := "Paste"
					if event.Action == platform.Save {
						mode = "Save"
					}
					lastAction.Set(mode + " global shortcut received. Use the matching sample menu to inspect its slot action.")
				})
			}
		}()

		return ui.Window("main").
			Title("PasteSlot popup prototype").
			Size(520, 300).
			Content(ui.VBox(
				ui.Label("PasteSlot shared popup prototype"),
				ui.Label("Global shortcuts are configurable at launch with -paste-hotkey and -save-hotkey."),
				ui.Label("Events arrive through the Windows message queue; Escape closes the sample menu."),
				ui.HBox(
					ui.MenuButton("Open paste popup").Menu(slotMenu("Paste", &lastAction)...),
					ui.MenuButton("Open save popup").Menu(slotMenu("Save", &lastAction)...),
				).Spacing(12),
				ui.Label("").BindText(&lastAction),
			).Padding(20).Spacing(16))
	})
}

func slotMenu(mode string, lastAction *ui.State[string]) []*ui.MenuItemView {
	items := make([]*ui.MenuItemView, 0, len(sampleSlots)+2)
	items = append(items, ui.MenuItem(mode+" mode — choose a slot").Enabled(false), ui.MenuSeparator())
	for _, slot := range sampleSlots {
		slot := slot
		items = append(items, ui.MenuItem(slot.key+"  "+slot.name, func() {
			lastAction.Set("Selected the " + slot.name + " sample slot in " + mode + " mode.")
		}))
	}
	return items
}
