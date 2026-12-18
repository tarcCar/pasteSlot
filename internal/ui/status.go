package ui

import (
	"strings"

	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"

	"pasteslot/internal/config"
)

// StatusView presents the application status without exposing slot contents or paths.
func StatusView(cfg config.Config, status string, onSettings func()) ui.View {
	statusRows := []ui.View{heading("Status")}
	for _, message := range strings.Split(status, " | ") {
		if message != "" {
			statusRows = append(statusRows, secondary(message))
		}
	}
	return ui.VBox(
		ui.HBox(ui.Image(appIcon).ContentSize(40, 40), heading("PasteSlot")).Spacing(12),
		secondary("Local text slots"),
		panel(heading("Shortcuts"),
			ui.HBox(ui.Label("Paste"), badge(formatChord(cfg.Shortcuts.Paste))).Spacing(12).CrossAlign(layout.CrossCenter),
			ui.HBox(ui.Label("Save selected text"), badge(formatChord(cfg.Shortcuts.Save))).Spacing(12).CrossAlign(layout.CrossCenter)),
		panel(statusRows...),
		action("Settings", true, onSettings),
		secondary("Use the paste shortcut in your destination app, or open the picker from the tray."),
	).Spacing(16).Padding(20).CrossAlign(layout.CrossStretch)
}

func formatChord(chord config.Shortcut) string {
	parts := make([]string, 0, len(chord.Modifiers)+1)
	for _, modifier := range chord.Modifiers {
		switch modifier {
		case config.ModifierControl:
			parts = append(parts, "Ctrl")
		case config.ModifierAlt:
			parts = append(parts, "Alt")
		case config.ModifierShift:
			parts = append(parts, "Shift")
		case config.ModifierMeta:
			parts = append(parts, "Meta")
		}
	}
	return strings.Join(append(parts, chord.Key), "+")
}
