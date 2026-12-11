package windows

import "errors"

// trayIconLifecycle ensures a notification icon is added once and deleted
// once after a successful add. Failed deletion can be retried during shutdown.
type trayIconLifecycle struct {
	added   bool
	deleted bool
}

func (l *trayIconLifecycle) add(add func() error) error {
	if l.added && !l.deleted {
		return errors.New("tray icon is already active")
	}
	if err := add(); err != nil {
		return err
	}
	l.added = true
	l.deleted = false
	return nil
}

func (l *trayIconLifecycle) delete(remove func() error) error {
	if !l.added || l.deleted {
		return nil
	}
	if err := remove(); err != nil {
		return err
	}
	l.deleted = true
	return nil
}
