//go:build windows

package main

import (
	"errors"
	"fmt"

	"pasteslot/internal/config"
	platform "pasteslot/internal/platform/windows"
)

type shortcutRegistrar interface {
	Rebind(platform.Action, platform.Binding) error
}

var errShortcutRollback = errors.New("one or more shortcut registrations could not be restored")

type shortcutChange struct {
	action platform.Action
	old    platform.Binding
	new    platform.Binding
}

func registerConfiguredShortcuts(registrar shortcutRegistrar, cfg config.Config) []string {
	var statuses []string
	for _, item := range []struct {
		action platform.Action
		name   string
		value  config.Shortcut
	}{
		{platform.Paste, "Paste", cfg.Shortcuts.Paste},
		{platform.Save, "Save", cfg.Shortcuts.Save},
	} {
		binding, err := platform.BindingForShortcut(item.value)
		if err == nil {
			err = registrar.Rebind(item.action, binding)
		}
		if err != nil {
			if errors.Is(err, platform.ErrShortcutConflict) {
				statuses = append(statuses, item.name+" shortcut conflict; change it in Settings.")
			} else {
				statuses = append(statuses, item.name+" shortcut unavailable; review it in Settings.")
			}
			continue
		}
		statuses = append(statuses, item.name+" shortcut registered from configuration.")
	}
	return statuses
}

// updateConfigAndShortcuts applies native registrations before persistence. If
// either stage fails, successful native changes are restored in reverse order.
func updateConfigAndShortcuts(current, candidate config.Config, registrar shortcutRegistrar, persist func(config.Config) error) error {
	if err := candidate.Validate(); err != nil {
		return fmt.Errorf("validate settings: %w", err)
	}
	if registrar == nil || persist == nil {
		return errors.New("settings update dependencies are unavailable")
	}
	oldBindings, err := shortcutBindings(current)
	if err != nil {
		return fmt.Errorf("convert active shortcuts: %w", err)
	}
	newBindings, err := shortcutBindings(candidate)
	if err != nil {
		return fmt.Errorf("convert candidate shortcuts: %w", err)
	}
	changes := make([]shortcutChange, 0, 2)
	pasteOld, saveOld := oldBindings[platform.Paste], oldBindings[platform.Save]
	pasteNew, saveNew := newBindings[platform.Paste], newBindings[platform.Save]
	if pasteOld != saveOld && pasteNew == saveOld && saveNew == pasteOld {
		var temporary platform.Binding
		var lastConflict error
		for _, possible := range temporarySwapBindings(pasteOld, saveOld, pasteNew, saveNew) {
			err := registrar.Rebind(platform.Paste, possible)
			if errors.Is(err, platform.ErrShortcutConflict) {
				lastConflict = err
				continue
			}
			if err != nil {
				return fmt.Errorf("reserve temporary shortcut for swap: %w", err)
			}
			temporary = possible
			changes = append(changes, shortcutChange{action: platform.Paste, old: pasteOld, new: temporary})
			break
		}
		if temporary == (platform.Binding{}) {
			if lastConflict == nil {
				lastConflict = platform.ErrShortcutConflict
			}
			return fmt.Errorf("find a temporary shortcut for binding swap: %w", lastConflict)
		}
		if err := rebindWithRollback(registrar, &changes, platform.Save, saveOld, pasteOld); err != nil {
			return err
		}
		if err := rebindWithRollback(registrar, &changes, platform.Paste, temporary, saveOld); err != nil {
			return err
		}
	} else {
		order := []platform.Action{platform.Paste, platform.Save}
		if pasteNew == saveOld && saveNew != saveOld {
			order = []platform.Action{platform.Save, platform.Paste}
		}
		for _, action := range order {
			oldBinding, newBinding := oldBindings[action], newBindings[action]
			if err := rebindWithRollback(registrar, &changes, action, oldBinding, newBinding); err != nil {
				return err
			}
		}
	}
	if err := persist(candidate); err != nil {
		return errors.Join(fmt.Errorf("persist settings: %w", err), rollbackShortcuts(registrar, changes))
	}
	return nil
}

func rebindWithRollback(registrar shortcutRegistrar, changes *[]shortcutChange, action platform.Action, old, next platform.Binding) error {
	if err := registrar.Rebind(action, next); err != nil {
		primary := fmt.Errorf("register %s shortcut: %w", action, err)
		rollbackErr := rollbackShortcuts(registrar, *changes)
		if errors.Is(err, platform.ErrRebindRollback) {
			rollbackErr = errors.Join(rollbackErr, errShortcutRollback)
		}
		return errors.Join(primary, rollbackErr)
	}
	if old != next {
		*changes = append(*changes, shortcutChange{action: action, old: old, new: next})
	}
	return nil
}

// temporarySwapBindings returns short-lived candidate chords to free both
// existing registrations while swapping their actions. The caller attempts
// each through the event-driven adapter and retries only conflicts.
func temporarySwapBindings(oldPaste, oldSave, newPaste, newSave platform.Binding) []platform.Binding {
	bindings := make([]platform.Binding, 0, 11)
	for key := 23; key >= 13; key-- {
		shortcut := config.Shortcut{
			Modifiers: []config.Modifier{config.ModifierControl, config.ModifierAlt, config.ModifierShift},
			Key:       fmt.Sprintf("F%d", key),
		}
		binding, err := platform.BindingForShortcut(shortcut)
		if err != nil || binding == oldPaste || binding == oldSave || binding == newPaste || binding == newSave {
			continue
		}
		bindings = append(bindings, binding)
	}
	return bindings
}

func shortcutBindings(cfg config.Config) (map[platform.Action]platform.Binding, error) {
	bindings := make(map[platform.Action]platform.Binding, 2)
	for _, item := range []struct {
		action platform.Action
		value  config.Shortcut
	}{
		{platform.Paste, cfg.Shortcuts.Paste},
		{platform.Save, cfg.Shortcuts.Save},
	} {
		binding, err := platform.BindingForShortcut(item.value)
		if err != nil {
			return nil, fmt.Errorf("%s shortcut is unsupported", item.action)
		}
		bindings[item.action] = binding
	}
	return bindings, nil
}

func rollbackShortcuts(registrar shortcutRegistrar, changes []shortcutChange) error {
	var failures []error
	for i := len(changes) - 1; i >= 0; i-- {
		change := changes[i]
		if err := registrar.Rebind(change.action, change.old); err != nil {
			failures = append(failures, fmt.Errorf("%w: restore %s shortcut after update failure: %v", errShortcutRollback, change.action, err))
		}
	}
	return errors.Join(failures...)
}
