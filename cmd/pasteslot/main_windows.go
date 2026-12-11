//go:build windows

package main

import (
	"log"

	"github.com/golang-gui/goui/ui"
)

func main() {
	if err := ui.Run("com.pasteslot.app", func(app ui.App) ui.RootView {
		return ui.Window("main").
			Title("PasteSlot").
			Size(480, 320).
			Content(ui.Label("PasteSlot proof of concept"))
	}); err != nil {
		log.Fatal(err)
	}
}
