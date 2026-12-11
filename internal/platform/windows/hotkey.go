//go:build windows

package windows

import (
	"errors"
	"fmt"
	"strings"
)

// Action identifies one of the prototype's global shortcuts.
type Action string

const (
	Paste Action = "paste"
	Save  Action = "save"
)

// Binding is a Windows virtual key and its required modifiers.
type Binding struct {
	Modifiers uint32
	Key       uint32
}

const (
	modAlt      = 0x0001
	modControl  = 0x0002
	modShift    = 0x0004
	modWin      = 0x0008
	modNoRepeat = 0x4000
)

// ParseBinding accepts chords such as CTRL+SHIFT+V or ALT+F8.
func ParseBinding(value string) (Binding, error) {
	var binding Binding
	parts := strings.Split(strings.ToUpper(strings.TrimSpace(value)), "+")
	if len(parts) < 2 {
		return Binding{}, errors.New("shortcut must include a modifier and key, for example CTRL+SHIFT+V")
	}

	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			return Binding{}, errors.New("shortcut contains an empty or repeated component")
		}
		seen[part] = true
		switch part {
		case "CTRL", "CONTROL":
			if binding.Modifiers&modControl != 0 {
				return Binding{}, errors.New("shortcut repeats a modifier")
			}
			binding.Modifiers |= modControl
		case "SHIFT":
			if binding.Modifiers&modShift != 0 {
				return Binding{}, errors.New("shortcut repeats a modifier")
			}
			binding.Modifiers |= modShift
		case "ALT":
			if binding.Modifiers&modAlt != 0 {
				return Binding{}, errors.New("shortcut repeats a modifier")
			}
			binding.Modifiers |= modAlt
		case "WIN", "WINDOWS":
			if binding.Modifiers&modWin != 0 {
				return Binding{}, errors.New("shortcut repeats a modifier")
			}
			binding.Modifiers |= modWin
		default:
			if binding.Key != 0 {
				return Binding{}, errors.New("shortcut must contain exactly one key")
			}
			key, ok := virtualKey(part)
			if !ok {
				return Binding{}, fmt.Errorf("unsupported shortcut key %q", part)
			}
			binding.Key = key
		}
	}
	if binding.Modifiers == 0 || binding.Key == 0 {
		return Binding{}, errors.New("shortcut must include at least one modifier and exactly one key")
	}
	binding.Modifiers |= modNoRepeat
	return binding, nil
}

func virtualKey(key string) (uint32, bool) {
	if len(key) == 1 {
		if key[0] >= 'A' && key[0] <= 'Z' || key[0] >= '0' && key[0] <= '9' {
			return uint32(key[0]), true
		}
	}
	if strings.HasPrefix(key, "F") {
		var number int
		if _, err := fmt.Sscanf(key, "F%d", &number); err == nil && number >= 1 && number <= 24 && key == fmt.Sprintf("F%d", number) && number != 12 {
			return uint32(0x70 + number - 1), true
		}
	}
	switch key {
	case "SPACE":
		return 0x20, true
	case "TAB":
		return 0x09, true
	case "ENTER", "RETURN":
		return 0x0D, true
	case "ESC", "ESCAPE":
		return 0x1B, true
	case "BACKSPACE":
		return 0x08, true
	case "DELETE", "DEL":
		return 0x2E, true
	case "INSERT", "INS":
		return 0x2D, true
	case "HOME":
		return 0x24, true
	case "END":
		return 0x23, true
	case "PAGEUP":
		return 0x21, true
	case "PAGEDOWN":
		return 0x22, true
	case "UP":
		return 0x26, true
	case "DOWN":
		return 0x28, true
	case "LEFT":
		return 0x25, true
	case "RIGHT":
		return 0x27, true
	}
	return 0, false
}

type registrar interface {
	RegisterHotKey(id int, binding Binding) error
	UnregisterHotKey(id int) error
}

type registration struct {
	id      int
	binding Binding
}

// registry keeps a working binding active until its replacement is reserved.
type registry struct {
	native   registrar
	byAction map[Action]registration
	nextID   int
}

func newRegistry(native registrar) *registry {
	return &registry{native: native, byAction: make(map[Action]registration), nextID: 100}
}

func (r *registry) rebind(action Action, binding Binding) error {
	if action != Paste && action != Save {
		return fmt.Errorf("unknown shortcut action %q", action)
	}
	if current, ok := r.byAction[action]; ok && current.binding == binding {
		return nil
	}
	other := Save
	if action == Save {
		other = Paste
	}
	if current, ok := r.byAction[other]; ok && current.binding == binding {
		return fmt.Errorf("%s shortcut already uses that chord", other)
	}

	newID, err := r.nextIDAvailable()
	if err != nil {
		return err
	}
	if err := r.native.RegisterHotKey(newID, binding); err != nil {
		return fmt.Errorf("register %s shortcut: %w", action, err)
	}
	if current, ok := r.byAction[action]; ok {
		if err := r.native.UnregisterHotKey(current.id); err != nil {
			rollbackErr := r.native.UnregisterHotKey(newID)
			if rollbackErr != nil {
				return fmt.Errorf("unregister old %s shortcut: %w (also could not roll back replacement: %v)", action, err, rollbackErr)
			}
			return fmt.Errorf("unregister old %s shortcut: %w", action, err)
		}
	}
	r.byAction[action] = registration{id: newID, binding: binding}
	return nil
}

func (r *registry) nextIDAvailable() (int, error) {
	for attempts := 0; attempts < 0xBFFF; attempts++ {
		r.nextID++
		if r.nextID > 0xBFFF {
			r.nextID = 1
		}
		used := false
		for _, current := range r.byAction {
			if current.id == r.nextID {
				used = true
				break
			}
		}
		if !used {
			return r.nextID, nil
		}
	}
	return 0, errors.New("no Windows hotkey identifiers are available")
}

func (r *registry) actionForID(id int) (Action, bool) {
	for action, current := range r.byAction {
		if current.id == id {
			return action, true
		}
	}
	return "", false
}

func (r *registry) close() error {
	var failures []error
	for action, current := range r.byAction {
		if err := r.native.UnregisterHotKey(current.id); err != nil {
			failures = append(failures, fmt.Errorf("unregister %s shortcut: %w", action, err))
			continue
		}
		delete(r.byAction, action)
	}
	return errors.Join(failures...)
}
