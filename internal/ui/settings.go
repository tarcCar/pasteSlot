package ui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"

	"pasteslot/internal/config"
)

const (
	settingsReadyMessage      = ""
	settingsSavedMessage      = "Settings saved."
	settingsCanceledMessage   = "Changes canceled."
	settingsValidationMessage = "Settings are invalid. Review slot names, quick keys, and shortcuts, then try again."
	settingsSaveFailedMessage = "Settings could not be saved. Your changes are still available to retry."
	settingsSavingMessage     = "Applying settings…"
	startupUnavailableMessage = "Start on login is unavailable on this platform. The saved preference does not change OS startup behavior."
	startupUnknownMessage     = "Windows startup state could not be read. The control is unavailable until the state can be checked."
	startupMismatchMessage    = "A Start on login entry exists for a different executable. Choose an explicit repair or removal."
	startupLogonDelayMessage  = "Windows may delay starting apps after sign-in."
)

// SettingsSession owns a defensive active configuration and an editable draft.
// The persistence callback is supplied by the application owner so this shared
// UI package does not write files or call platform APIs.
type SettingsSession struct {
	active  config.Config
	draft   config.Config
	status  string
	persist func(config.Config) error
	saving  bool
}

// NewSettingsSession validates cfg and creates an isolated editing session.
func NewSettingsSession(cfg config.Config, persist func(config.Config) error) (*SettingsSession, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.New("ui: invalid settings configuration")
	}
	copy := cloneSettingsConfig(cfg)
	return &SettingsSession{active: copy, draft: cloneSettingsConfig(copy), persist: persist}, nil
}

// Active returns the last successfully persisted configuration.
func (s *SettingsSession) Active() config.Config {
	if s == nil {
		return config.Config{}
	}
	return cloneSettingsConfig(s.active)
}

// Draft returns a defensive copy of the current editable candidate.
func (s *SettingsSession) Draft() config.Config {
	if s == nil {
		return config.Config{}
	}
	return cloneSettingsConfig(s.draft)
}

// SetDraft replaces the editable candidate without changing active settings.
func (s *SettingsSession) SetDraft(candidate config.Config) {
	if s == nil || s.saving {
		return
	}
	s.draft = cloneSettingsConfig(candidate)
	s.status = settingsReadyMessage
}

// Status returns content-free user-facing feedback.
func (s *SettingsSession) Status() string {
	if s == nil {
		return settingsValidationMessage
	}
	return s.status
}

// Save validates and persists the draft. Active state changes only after the
// callback succeeds. Returned errors are safe categories and never contain
// slot text or callback-supplied error details.
func (s *SettingsSession) Save() error {
	if s == nil {
		return errors.New("ui: settings session is unavailable")
	}
	if err := s.draft.Validate(); err != nil {
		s.status = settingsValidationMessage
		return errors.New("ui: settings are invalid")
	}
	if s.persist == nil {
		s.status = settingsSaveFailedMessage
		return errors.New("ui: settings persistence is unavailable")
	}
	candidate := cloneSettingsConfig(s.draft)
	if err := s.persist(cloneSettingsConfig(candidate)); err != nil {
		s.status = settingsSaveFailedMessage
		return errors.New("ui: settings could not be saved")
	}
	s.active = cloneSettingsConfig(candidate)
	s.draft = cloneSettingsConfig(candidate)
	s.status = settingsSavedMessage
	return nil
}

// BeginSave validates and snapshots the current draft for asynchronous work.
// The active configuration is unchanged until CompleteSave reports success.
func (s *SettingsSession) BeginSave() (config.Config, error) {
	if s == nil {
		return config.Config{}, errors.New("ui: settings session is unavailable")
	}
	if s.saving {
		return config.Config{}, errors.New("ui: settings update is already in progress")
	}
	if err := s.draft.Validate(); err != nil {
		s.status = settingsValidationMessage
		return config.Config{}, errors.New("ui: settings are invalid")
	}
	s.saving = true
	s.status = settingsSavingMessage
	return cloneSettingsConfig(s.draft), nil
}

// CompleteSave ends one asynchronous update. On failure it keeps active state
// unchanged and preserves the editable draft for correction or retry.
func (s *SettingsSession) CompleteSave(candidate config.Config, succeeded bool, message string) {
	if s == nil || !s.saving {
		return
	}
	s.saving = false
	if !succeeded {
		s.status = message
		if s.status == "" {
			s.status = settingsSaveFailedMessage
		}
		return
	}
	if err := candidate.Validate(); err != nil {
		s.status = settingsValidationMessage
		return
	}
	s.active = cloneSettingsConfig(candidate)
	s.draft = cloneSettingsConfig(candidate)
	s.status = message
	if s.status == "" {
		s.status = settingsSavedMessage
	}
}

// Saving reports whether an asynchronous save is in progress.
func (s *SettingsSession) Saving() bool { return s != nil && s.saving }

// Cancel discards the editable candidate and restores the last active config.
func (s *SettingsSession) Cancel() {
	if s == nil {
		return
	}
	if s.saving {
		s.status = "Settings are still being applied. Wait for the result before canceling."
		return
	}
	s.draft = cloneSettingsConfig(s.active)
	s.status = settingsCanceledMessage
}

// SettingsFields is the mutable input state owned by one settings view.
// Callers should create a new instance for each view/session.
type SettingsFields struct {
	Slots                         []slotSettingsFields
	PasteModifiers                ui.State[string]
	PasteKey                      ui.State[string]
	SaveModifiers                 ui.State[string]
	SaveKey                       ui.State[string]
	ConfirmOverwrite              ui.State[bool]
	Theme                         ui.State[string]
	StartOnLogin                  ui.State[bool]
	Status                        ui.State[string]
	StartupChanged                bool
	startupSupported              bool
	startupMismatch               bool
	startupInitially              bool
	startupInitiallyMismatchValue bool
	startupMessage                string
}

type slotSettingsFields struct {
	ID       string
	Name     ui.State[string]
	Text     ui.State[string]
	QuickKey ui.State[string]
}

// NewSettingsFields creates form-bound edit buffers from cfg.
func NewSettingsFields(cfg config.Config) *SettingsFields {
	fields := &SettingsFields{
		Slots:            make([]slotSettingsFields, len(cfg.Slots)),
		PasteModifiers:   ui.MakeState(formatModifiers(cfg.Shortcuts.Paste.Modifiers)),
		PasteKey:         ui.MakeState(cfg.Shortcuts.Paste.Key),
		SaveModifiers:    ui.MakeState(formatModifiers(cfg.Shortcuts.Save.Modifiers)),
		SaveKey:          ui.MakeState(cfg.Shortcuts.Save.Key),
		ConfirmOverwrite: ui.MakeState(cfg.Settings.ConfirmOverwrite),
		Theme:            ui.MakeState(string(cfg.Settings.Theme)),
		StartOnLogin:     ui.MakeState(cfg.Settings.StartOnLogin),
		Status:           ui.MakeState(""),
		startupMessage:   startupUnavailableMessage,
	}
	for i, slot := range cfg.Slots {
		fields.Slots[i] = slotSettingsFields{
			ID:       slot.ID,
			Name:     ui.MakeState(slot.Name),
			Text:     ui.MakeState(slot.Text),
			QuickKey: ui.MakeState(slot.QuickKey),
		}
	}
	return fields
}

// NewSettingsFieldsWithStartup initializes the Windows startup control from
// the observed OS state. A mismatched entry remains explicit until the user
// chooses to replace it or remove it.
func NewSettingsFieldsWithStartup(cfg config.Config, enabled, mismatched bool) *SettingsFields {
	fields := NewSettingsFields(cfg)
	fields.startupSupported = true
	fields.startupMismatch = mismatched
	fields.startupInitially = enabled
	fields.startupInitiallyMismatchValue = mismatched
	fields.StartOnLogin.Set(enabled)
	fields.startupMessage = startupLogonDelayMessage
	if mismatched {
		fields.startupMessage = startupMismatchMessage
	}
	return fields
}

// NewSettingsFieldsWithStartupUnavailable keeps the regular settings usable
// while presenting an unknown startup state instead of incorrectly showing Off.
func NewSettingsFieldsWithStartupUnavailable(cfg config.Config, message string) *SettingsFields {
	fields := NewSettingsFields(cfg)
	fields.startupMessage = strings.TrimSpace(message)
	if fields.startupMessage == "" {
		fields.startupMessage = startupUnknownMessage
	}
	return fields
}

// Settings builds the shared settings view. It edits a local form draft and
// submits a validated defensive copy through session's persistence callback.
// Startup is displayed as unavailable by default. Windows callers can provide
// observed startup fields while other platforms remain explicit about support.
func Settings(session *SettingsSession, fields *SettingsFields, onCancel func()) (ui.View, error) {
	return settingsView(session, fields, onCancel, nil)
}

// SettingsAsync builds the settings form with non-blocking save delivery. The
// submit function runs when the user saves and must call complete once the
// update finishes, typically through ui.App.Post.
func SettingsAsync(session *SettingsSession, fields *SettingsFields, onCancel func(), submit func(config.Config, func(bool, string))) (ui.View, error) {
	if submit == nil {
		return nil, errors.New("ui: asynchronous settings submit callback is required")
	}
	return settingsView(session, fields, onCancel, submit)
}

func settingsView(session *SettingsSession, fields *SettingsFields, onCancel func(), submit func(config.Config, func(bool, string))) (ui.View, error) {
	if session == nil || fields == nil {
		return nil, errors.New("ui: settings session and fields are required")
	}
	if len(fields.Slots) != len(session.Draft().Slots) {
		return nil, errors.New("ui: settings fields do not match the configuration")
	}
	section := ui.MakeState(0)
	selected := ui.MakeState(0)
	return ui.Build(func() ui.View {
		tabs := []ui.View{}
		for i, name := range []string{"Slots", "Shortcuts", "Preferences"} {
			index := i
			tabs = append(tabs, action(name, section.Get() == i, func() { section.Set(index) }))
		}
		var content ui.View
		switch section.Get() {
		case 0:
			list := []ui.View{}
			for i := range fields.Slots {
				index := i
				name := fields.Slots[i].Name.Get()
				if name == "" {
					name = fmt.Sprintf("Slot %d", i+1)
				}
				list = append(list, action(name, selected.Get() == i, func() { selected.Set(index) }))
			}
			index := selected.Get()
			if index >= 0 && index < len(fields.Slots) {
				slot := &fields.Slots[index]
				editor := ui.HBox(
					ui.ScrollView(ui.VBox(list...).Spacing(6).CrossAlign(layout.CrossStretch)).Direction(ui.ScrollVertical).MinWidth(155).MainWeight(0),
					ui.VBox(heading("Edit slot"), secondary("Name"), ui.TextInput().BindText(&slot.Name),
						secondary("Text"), ui.ScrollView(ui.TextView().BindText(&slot.Text)).Style("text-view").MinHeight(160),
						secondary("Quick key · one letter or digit"), ui.TextInput().BindText(&slot.QuickKey)).Spacing(8).MainWeight(1).CrossAlign(layout.CrossStretch),
				).Spacing(16).CrossAlign(layout.CrossStretch)
				content = ui.VBox(privacyNotice(), editor).Spacing(12).CrossAlign(layout.CrossStretch)
			} else {
				content = secondary("No slots configured.")
			}
		case 1:
			content = ui.VBox(heading("Global shortcuts"), secondary("Paste · modifiers and key"),
				ui.HBox(ui.TextInput().BindText(&fields.PasteModifiers), ui.TextInput().BindText(&fields.PasteKey)).Spacing(8),
				secondary("Save selected text · modifiers and key"),
				ui.HBox(ui.TextInput().BindText(&fields.SaveModifiers), ui.TextInput().BindText(&fields.SaveKey)).Spacing(8),
				secondary("Example modifiers · ctrl+shift")).Spacing(12)
		case 2:
			themes := []ui.View{}
			for _, theme := range []config.Theme{config.ThemeDark, config.ThemeLight, config.ThemeSystem} {
				value := string(theme)
				themes = append(themes, action(strings.ToUpper(value[:1])+value[1:], fields.Theme.Get() == value, func() { fields.Theme.Set(value) }))
			}
			content = ui.VBox(heading("Appearance"), ui.HBox(themes...).Spacing(8),
				ui.Button(overwriteButtonLabel(fields.ConfirmOverwrite.Get())).OnClick(func() {
					fields.ConfirmOverwrite.Set(!fields.ConfirmOverwrite.Peek())
				}), startupSettingsView(fields)).Spacing(12)
		}
		if section.Get() != 0 {
			content = ui.ScrollView(content).Direction(ui.ScrollVertical)
		}
		return ui.VBox(heading("Settings"), ui.HBox(tabs...).Spacing(8),
			ui.VBox(content).MainWeight(1).CrossAlign(layout.CrossStretch),
			ui.Label().BindText(&fields.Status),
			ui.HBox(
				ui.Button("Save settings").Style("primary").Padding(10).OnClick(func() {
					if submit != nil && session.Saving() {
						fields.Status.Set(settingsSavingMessage)
						return
					}
					candidate := session.Draft()
					if !applyFields(&candidate, fields) {
						fields.Status.Set(settingsValidationMessage)
						return
					}
					session.SetDraft(candidate)
					if submit != nil {
						candidate, err := session.BeginSave()
						if err != nil {
							fields.Status.Set(session.Status())
							return
						}
						fields.Status.Set(session.Status())
						submit(candidate, func(succeeded bool, message string) {
							session.CompleteSave(candidate, succeeded, message)
							if succeeded {
								fields.acceptStartupChange()
							}
							fields.Status.Set(session.Status())
						})
						return
					}
					if err := session.Save(); err == nil {
						fields.acceptStartupChange()
					}
					fields.Status.Set(session.Status())
				}),
				ui.Button("Cancel").Padding(10).OnClick(func() {
					if session.Saving() {
						fields.Status.Set("Settings are still being applied. Wait for the result before canceling.")
						return
					}
					session.Cancel()
					resetSettingsFields(fields, session.Draft())
					fields.Status.Set(session.Status())
					if onCancel != nil {
						onCancel()
					}
				}),
			).Spacing(8),
		).Spacing(12).Padding(20).CrossAlign(layout.CrossStretch)
	}), nil
}

func resetSettingsFields(fields *SettingsFields, cfg config.Config) {
	if fields == nil || len(fields.Slots) != len(cfg.Slots) {
		return
	}
	for i, slot := range cfg.Slots {
		if fields.Slots[i].ID != slot.ID {
			return
		}
		fields.Slots[i].Name.Set(slot.Name)
		fields.Slots[i].Text.Set(slot.Text)
		fields.Slots[i].QuickKey.Set(slot.QuickKey)
	}
	fields.PasteModifiers.Set(formatModifiers(cfg.Shortcuts.Paste.Modifiers))
	fields.PasteKey.Set(cfg.Shortcuts.Paste.Key)
	fields.SaveModifiers.Set(formatModifiers(cfg.Shortcuts.Save.Modifiers))
	fields.SaveKey.Set(cfg.Shortcuts.Save.Key)
	fields.ConfirmOverwrite.Set(cfg.Settings.ConfirmOverwrite)
	fields.Theme.Set(string(cfg.Settings.Theme))
	fields.StartOnLogin.Set(fields.startupInitially)
	fields.StartupChanged = false
	fields.startupMismatch = fields.startupInitiallyMismatch()
}

func (fields *SettingsFields) acceptStartupChange() {
	if fields == nil || !fields.startupSupported || !fields.StartupChanged {
		return
	}
	fields.startupInitially = fields.StartOnLogin.Peek()
	fields.startupInitiallyMismatchValue = false
	fields.startupMismatch = false
	fields.StartupChanged = false
	fields.startupMessage = startupLogonDelayMessage
}

func applyFields(candidate *config.Config, fields *SettingsFields) bool {
	if candidate == nil || fields == nil || len(candidate.Slots) != len(fields.Slots) {
		return false
	}
	for i := range candidate.Slots {
		if candidate.Slots[i].ID != fields.Slots[i].ID {
			return false
		}
		candidate.Slots[i].Name = fields.Slots[i].Name.Peek()
		candidate.Slots[i].Text = fields.Slots[i].Text.Peek()
		candidate.Slots[i].QuickKey = fields.Slots[i].QuickKey.Peek()
	}
	pasteModifiers, ok := parseModifiers(fields.PasteModifiers.Peek())
	if !ok {
		return false
	}
	saveModifiers, ok := parseModifiers(fields.SaveModifiers.Peek())
	if !ok {
		return false
	}
	candidate.Shortcuts.Paste = config.Shortcut{Modifiers: pasteModifiers, Key: normalizeKey(fields.PasteKey.Peek())}
	candidate.Shortcuts.Save = config.Shortcut{Modifiers: saveModifiers, Key: normalizeKey(fields.SaveKey.Peek())}
	candidate.Settings.ConfirmOverwrite = fields.ConfirmOverwrite.Peek()
	candidate.Settings.Theme = config.Theme(fields.Theme.Peek())
	if fields.startupSupported && fields.StartupChanged {
		candidate.Settings.StartOnLogin = fields.StartOnLogin.Peek()
	}
	return true
}

func startupSettingsView(fields *SettingsFields) ui.View {
	if fields == nil || !fields.startupSupported {
		message := startupUnavailableMessage
		if fields != nil && fields.startupMessage != "" {
			message = fields.startupMessage
		}
		return ui.Label(message)
	}
	if fields.startupMismatch {
		return ui.VBox(
			ui.Label(fields.startupMessage),
			ui.Button("Use this executable at login").OnClick(func() {
				fields.StartOnLogin.Set(true)
				fields.StartupChanged = true
				fields.startupMismatch = false
				fields.startupMessage = "Save settings to replace the old startup entry."
			}),
			ui.Button("Remove the old startup entry").OnClick(func() {
				fields.StartOnLogin.Set(false)
				fields.StartupChanged = true
				fields.startupMismatch = false
				fields.startupMessage = "Save settings to remove the old startup entry."
			}),
		).Spacing(6)
	}
	return ui.VBox(
		ui.Button(startupButtonLabel(fields.StartOnLogin.Get(), fields.StartupChanged)).OnClick(func() {
			fields.StartOnLogin.Set(!fields.StartOnLogin.Peek())
			fields.StartupChanged = true
			fields.startupMessage = "Save settings to apply this startup change."
		}),
		ui.Label(fields.startupMessage),
	).Spacing(6)
}

func startupButtonLabel(enabled, pending bool) string {
	state := "Off"
	if enabled {
		state = "On"
	}
	if pending {
		return "Start on login: " + state + " (unsaved)"
	}
	return "Start on login: " + state
}

func (fields *SettingsFields) startupInitiallyMismatch() bool {
	return fields != nil && fields.startupSupported && fields.startupInitiallyMismatchValue
}

func parseModifiers(value string) ([]config.Modifier, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, false
	}
	value = strings.ReplaceAll(value, ",", "+")
	parts := strings.Split(value, "+")
	order := []config.Modifier{config.ModifierControl, config.ModifierAlt, config.ModifierShift, config.ModifierMeta}
	provided := make(map[config.Modifier]bool, len(parts))
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "" {
			return nil, false
		}
		var modifier config.Modifier
		switch part {
		case "ctrl", "control":
			modifier = config.ModifierControl
		case "alt":
			modifier = config.ModifierAlt
		case "shift":
			modifier = config.ModifierShift
		case "meta", "cmd", "command":
			modifier = config.ModifierMeta
		default:
			return nil, false
		}
		if provided[modifier] {
			return nil, false
		}
		provided[modifier] = true
	}
	result := make([]config.Modifier, 0, len(provided))
	for _, modifier := range order {
		if provided[modifier] {
			result = append(result, modifier)
		}
	}
	return result, true
}

func formatModifiers(modifiers []config.Modifier) string {
	parts := make([]string, len(modifiers))
	for i, modifier := range modifiers {
		parts[i] = string(modifier)
	}
	return strings.Join(parts, "+")
}

func normalizeKey(key string) string {
	key = strings.TrimSpace(key)
	if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
		return strings.ToUpper(key)
	}
	return key
}

func overwriteButtonLabel(enabled bool) string {
	if enabled {
		return "Overwrite confirmation: On"
	}
	return "Overwrite confirmation: Off"
}

func cloneSettingsConfig(cfg config.Config) config.Config {
	copy := cfg
	copy.Slots = append([]config.Slot(nil), cfg.Slots...)
	copy.Shortcuts.Paste.Modifiers = append([]config.Modifier(nil), cfg.Shortcuts.Paste.Modifiers...)
	copy.Shortcuts.Save.Modifiers = append([]config.Modifier(nil), cfg.Shortcuts.Save.Modifiers...)
	return copy
}
