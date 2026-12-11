//go:build windows

package main

import (
	"log"

	"github.com/golang-gui/goui/ui"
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
	if err := ui.Run("com.pasteslot.app", func(app ui.App) ui.RootView {
		lastAction := ui.MakeState("Choose a mode to open the shared slot list.")

		return ui.Window("main").
			Title("PasteSlot popup prototype").
			Size(520, 300).
			Content(ui.VBox(
				ui.Label("PasteSlot shared popup prototype"),
				ui.Label("Open a mode menu, then select a sample slot. Escape closes the menu."),
				ui.HBox(
					ui.MenuButton("Open paste popup").Menu(slotMenu("Paste", &lastAction)...),
					ui.MenuButton("Open save popup").Menu(slotMenu("Save", &lastAction)...),
				).Spacing(12),
				ui.Label("").BindText(&lastAction),
			).Padding(20).Spacing(16))
	}); err != nil {
		log.Fatal(err)
	}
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
