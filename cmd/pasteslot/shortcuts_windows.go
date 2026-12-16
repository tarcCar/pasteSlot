//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"

	"pasteslot/internal/config"
	contract "pasteslot/internal/platform"
	platform "pasteslot/internal/platform/windows"
)

type shortcutRegistrar interface {
	Rebind(platform.Action, platform.Binding) error
	Remove(platform.Action) error
}

var errShortcutRollback = errors.New("one or more shortcut registrations could not be restored")
var errStartupRollback = errors.New("startup registration could not be restored")
var errStartupConfigUnavailable = errors.New("configuration is unavailable for startup settings")

// shortcutRegistrations tracks the actual native registrations, independently
// of the persisted config. A configured binding may be absent when Windows
// rejects the key or reports an external conflict.
type shortcutRegistrations struct {
	byAction map[platform.Action]platform.Binding
}

func newShortcutRegistrations() *shortcutRegistrations {
	return &shortcutRegistrations{byAction: make(map[platform.Action]platform.Binding)}
}

type shortcutChange struct {
	action    platform.Action
	old       platform.Binding
	wasActive bool
}

func registerConfiguredShortcuts(registrar shortcutRegistrar, cfg config.Config) (*shortcutRegistrations, []string) {
	active := newShortcutRegistrations()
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
		active.byAction[item.action] = binding
		statuses = append(statuses, item.name+" shortcut registered from configuration.")
	}
	return active, statuses
}

// updateConfigAndShortcuts applies native registrations before persistence. The
// active set is authoritative for rollback, because config shortcuts can be
// valid in the portable schema but unavailable on this Windows build.
func updateConfigAndShortcuts(candidate config.Config, active *shortcutRegistrations, registrar shortcutRegistrar, persist func(config.Config) error) error {
	if err := candidate.Validate(); err != nil {
		return fmt.Errorf("validate settings: %w", err)
	}
	if active == nil || registrar == nil || persist == nil {
		return errors.New("settings update dependencies are unavailable")
	}
	newBindings, err := shortcutBindings(candidate)
	if err != nil {
		return fmt.Errorf("convert candidate shortcuts: %w", err)
	}
	if active.byAction == nil {
		active.byAction = make(map[platform.Action]platform.Binding)
	}
	changes := make([]shortcutChange, 0, 3)
	pasteOld, pasteActive := active.byAction[platform.Paste]
	saveOld, saveActive := active.byAction[platform.Save]
	pasteNew, saveNew := newBindings[platform.Paste], newBindings[platform.Save]

	if pasteActive && saveActive && pasteOld != saveOld && pasteNew == saveOld && saveNew == pasteOld {
		if err := swapRegisteredShortcuts(active, registrar, &changes, pasteOld, saveOld, pasteNew, saveNew); err != nil {
			return err
		}
	} else {
		order := []platform.Action{platform.Paste, platform.Save}
		if saveActive && pasteNew == saveOld && saveNew != saveOld {
			order = []platform.Action{platform.Save, platform.Paste}
		} else if pasteActive && saveNew == pasteOld && pasteNew != pasteOld {
			order = []platform.Action{platform.Paste, platform.Save}
		}
		for _, action := range order {
			if err := rebindWithRollback(registrar, active, &changes, action, newBindings[action]); err != nil {
				return err
			}
		}
	}
	if err := persist(candidate); err != nil {
		return errors.Join(fmt.Errorf("persist settings: %w", err), rollbackShortcuts(registrar, active, changes))
	}
	return nil
}

// updateConfigAndShortcutsAndStartup applies an explicitly requested startup
// change before persisting the config. If a later shortcut or persistence step
// fails, the startup adapter restores its opaque prior registration snapshot.
func updateConfigAndShortcutsAndStartup(
	ctx context.Context,
	candidate config.Config,
	active *shortcutRegistrations,
	registrar shortcutRegistrar,
	startup contract.Startup,
	startupChanged bool,
	persist func(config.Config) error,
) error {
	if err := candidate.Validate(); err != nil {
		return fmt.Errorf("validate settings: %w", err)
	}
	if !startupChanged {
		return updateConfigAndShortcuts(candidate, active, registrar, persist)
	}
	if startup == nil {
		return errors.New("startup settings are unavailable")
	}
	change, err := startup.SetEnabled(ctx, candidate.Settings.StartOnLogin)
	if err != nil {
		return fmt.Errorf("apply Windows startup setting: %w", err)
	}
	if change == nil {
		return errors.New("startup update returned no verification state")
	}
	state := change.State()
	if !startupStateMatches(state, candidate.Settings.StartOnLogin) {
		return errors.Join(contract.ErrStartupFailed, rollbackStartup(ctx, change))
	}
	if err := updateConfigAndShortcuts(candidate, active, registrar, persist); err != nil {
		return errors.Join(err, rollbackStartup(ctx, change))
	}
	return nil
}

func startupStateMatches(state contract.StartupState, enabled bool) bool {
	if enabled {
		return state.Enabled && state.Registered
	}
	return !state.Registered
}

func rollbackStartup(ctx context.Context, change contract.StartupChange) error {
	if change == nil {
		return nil
	}
	if err := change.Rollback(ctx); err != nil {
		return errors.Join(errStartupRollback, err)
	}
	return nil
}

type startupToggleResult struct {
	config    config.Config
	state     contract.StartupState
	known     bool
	committed bool
}

// toggleStartupAndPersistIfConfigLoaded refuses to change the OS startup
// registration when the active config came from the invalid-file fallback.
// Saving the fallback defaults would otherwise replace the user's recovery
// file with an unrelated configuration.
func toggleStartupAndPersistIfConfigLoaded(
	ctx context.Context,
	configLoaded bool,
	current config.Config,
	active *shortcutRegistrations,
	registrar shortcutRegistrar,
	startup contract.Startup,
	persist func(config.Config) error,
) (startupToggleResult, error) {
	if !configLoaded {
		return startupToggleResult{}, errStartupConfigUnavailable
	}
	return toggleStartupAndPersist(ctx, current, active, registrar, startup, persist)
}

// toggleStartupAndPersist derives the next value from the OS-observed state,
// then commits the matching config preference through the same rollback-safe
// settings transaction used by the Settings form.
func toggleStartupAndPersist(
	ctx context.Context,
	current config.Config,
	active *shortcutRegistrations,
	registrar shortcutRegistrar,
	startup contract.Startup,
	persist func(config.Config) error,
) (startupToggleResult, error) {
	if startup == nil {
		return startupToggleResult{}, errors.New("startup settings are unavailable")
	}
	state, err := startup.State(ctx)
	if err != nil {
		return startupToggleResult{}, fmt.Errorf("read Windows startup state: %w", err)
	}
	candidate := current
	candidate.Settings.StartOnLogin = !state.Enabled
	if err := updateConfigAndShortcutsAndStartup(ctx, candidate, active, registrar, startup, true, persist); err != nil {
		observed, observeErr := startup.State(ctx)
		return startupToggleResult{config: current, state: observed, known: observeErr == nil}, err
	}
	observed, err := startup.State(ctx)
	if err != nil {
		return startupToggleResult{config: candidate, committed: true}, fmt.Errorf("verify Windows startup state: %w", err)
	}
	if !startupStateMatches(observed, candidate.Settings.StartOnLogin) {
		return startupToggleResult{config: candidate, state: observed, known: true, committed: true}, contract.ErrStartupFailed
	}
	return startupToggleResult{config: candidate, state: observed, known: true, committed: true}, nil
}

func swapRegisteredShortcuts(active *shortcutRegistrations, registrar shortcutRegistrar, changes *[]shortcutChange, pasteOld, saveOld, pasteNew, saveNew platform.Binding) error {
	var temporary platform.Binding
	var lastConflict error
	for _, possible := range temporarySwapBindings(pasteOld, saveOld, pasteNew, saveNew) {
		if err := rebindWithRollback(registrar, active, changes, platform.Paste, possible); err != nil {
			if errors.Is(err, platform.ErrShortcutConflict) && !errors.Is(err, errShortcutRollback) {
				lastConflict = err
				continue
			}
			return err
		}
		temporary = possible
		break
	}
	if temporary == (platform.Binding{}) {
		if lastConflict == nil {
			lastConflict = platform.ErrShortcutConflict
		}
		return fmt.Errorf("find a temporary shortcut for binding swap: %w", lastConflict)
	}
	if err := rebindWithRollback(registrar, active, changes, platform.Save, pasteOld); err != nil {
		return err
	}
	return rebindWithRollback(registrar, active, changes, platform.Paste, saveOld)
}

func rebindWithRollback(registrar shortcutRegistrar, active *shortcutRegistrations, changes *[]shortcutChange, action platform.Action, next platform.Binding) error {
	old, wasActive := active.byAction[action]
	if wasActive && old == next {
		return nil
	}
	if err := registrar.Rebind(action, next); err != nil {
		primary := fmt.Errorf("register %s shortcut: %w", action, err)
		rollbackErr := rollbackShortcuts(registrar, active, *changes)
		if errors.Is(err, platform.ErrRebindRollback) {
			rollbackErr = errors.Join(rollbackErr, errShortcutRollback)
		}
		return errors.Join(primary, rollbackErr)
	}
	*changes = append(*changes, shortcutChange{action: action, old: old, wasActive: wasActive})
	active.byAction[action] = next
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

func rollbackShortcuts(registrar shortcutRegistrar, active *shortcutRegistrations, changes []shortcutChange) error {
	var failures []error
	for i := len(changes) - 1; i >= 0; i-- {
		change := changes[i]
		var err error
		if change.wasActive {
			err = registrar.Rebind(change.action, change.old)
		} else {
			err = registrar.Remove(change.action)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%w: restore %s shortcut after update failure: %v", errShortcutRollback, change.action, err))
			continue
		}
		if change.wasActive {
			active.byAction[change.action] = change.old
		} else {
			delete(active.byAction, change.action)
		}
	}
	return errors.Join(failures...)
}
