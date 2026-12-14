// Package ui contains shared declarative GOUI views.
package ui

import (
	"github.com/golang-gui/goui/ui"
)

// ClipboardReplacementConsent asks for one-time consent before a copy that
// cannot preserve the current clipboard. Escape follows the cancel path.
func ClipboardReplacementConsent(onContinue, onCancel func()) ui.View {
	return ui.VBox(
		ui.Label("PasteSlot cannot safely restore the current clipboard formats."),
		ui.Label("Continue once to copy the selected text. The clipboard may change."),
		ui.HBox(
			ui.Button("Continue once").OnClick(onContinue),
			ui.Button("Cancel").OnClick(onCancel),
		).Spacing(12),
	).Spacing(12).Padding(16).Focusable(true).
		Shortcuts(ui.Shortcut(ui.KeyEscape).OnActivate(cancelHandler(onCancel)))
}

// OverwriteConfirmation confirms replacing a populated slot. Declining returns
// to slot selection; Escape cancels the whole save workflow.
func OverwriteConfirmation(slotName string, onConfirm, onDecline, onCancel func()) ui.View {
	return ui.VBox(
		ui.Label("Replace the saved text in "+slotName+"?"),
		ui.HBox(
			ui.Button("Replace").OnClick(onConfirm),
			ui.Button("Keep current slot").OnClick(onDecline),
		).Spacing(12),
	).Spacing(12).Padding(16).Focusable(true).
		Shortcuts(ui.Shortcut(ui.KeyEscape).OnActivate(cancelHandler(onCancel)))
}
