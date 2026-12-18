package ui

import (
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"
)

const privacyWarning = "Warning: Do not save passwords, API keys, tokens, or confidential information. Slot data is stored as unencrypted plain text in a local JSON file."

func privacyNotice() ui.View {
	return ui.VBox(ui.Label(privacyWarning).WrapMode(gui.WrapWordChar)).Padding(10).Style("inset").CrossAlign(layout.CrossStretch)
}
