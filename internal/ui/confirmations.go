// Package ui contains shared declarative GOUI views.
package ui

import (
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"
)

// ClipboardReplacementConsent asks for one-time consent before a copy that
// cannot preserve the current clipboard. Escape follows the cancel path.
func ClipboardReplacementConsent(onContinue, onCancel func()) ui.View {
	return ui.VBox(
		secondary("PasteSlot"), heading("Clipboard permission"),
		panel(secondary("PasteSlot cannot safely restore the current clipboard formats."),
			ui.Label("Continue once to copy the selected text. The clipboard may change.").WrapMode(gui.WrapWordChar)),
		ui.HBox(
			action("Cancel", false, onCancel), action("Continue once", true, onContinue),
		).Spacing(8).MainAlign(layout.MainEnd),
	).ID("picker-focus").Spacing(12).Padding(20).CrossAlign(layout.CrossStretch).Focusable(true).
		Shortcuts(ui.Shortcut(ui.KeyEscape).OnActivate(cancelHandler(onCancel)))
}

// OverwriteConfirmation confirms replacing a populated slot. Declining returns
// to slot selection; Escape cancels the whole save workflow.
func OverwriteConfirmation(slotName string, onConfirm, onDecline, onCancel func()) ui.View {
	return ui.VBox(
		secondary("PasteSlot"), heading("Replace slot?"),
		panel(ui.Label("Replace the saved text in "+slotName+"?").WrapMode(gui.WrapWordChar), secondary("The current saved text will be overwritten.")),
		ui.HBox(
			action("Keep current slot", false, onDecline), action("Replace", true, onConfirm),
		).Spacing(8).MainAlign(layout.MainEnd),
	).ID("picker-focus").Spacing(12).Padding(20).CrossAlign(layout.CrossStretch).Focusable(true).
		Shortcuts(ui.Shortcut(ui.KeyEscape).OnActivate(cancelHandler(onCancel)))
}
