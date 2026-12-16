package darwin

import (
	"context"
	"sync"

	"pasteslot/internal/platform"
)

type loginService interface {
	status() int
	set(bool) bool
}

const (
	loginAbsent      = 0
	loginEnabled     = 1
	loginApproval    = 2
	loginUnavailable = 3
)

var loginMu sync.Mutex

func loginState(s loginService) (platform.StartupState, error) {
	if s == nil {
		return platform.StartupState{}, failure(platform.CapabilityStartup, "state", platform.FailureUnsupported)
	}
	switch s.status() {
	case loginAbsent:
		return platform.StartupState{}, nil
	case loginEnabled:
		return platform.StartupState{Enabled: true, Registered: true}, nil
	case loginApproval:
		return platform.StartupState{Registered: true}, nil
	default:
		return platform.StartupState{}, failure(platform.CapabilityStartup, "state", platform.FailureUnsupported)
	}
}

// State reads the current login item status from macOS.
func (a *Adapter) State(ctx context.Context) (platform.StartupState, error) {
	if err := cancelled(ctx, platform.CapabilityStartup, "state"); err != nil {
		return platform.StartupState{}, err
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	return loginState(newLoginService())
}

type loginChange struct {
	service       loginService
	before, after int
}

func (c *loginChange) State() platform.StartupState {
	return platform.StartupState{Enabled: c.after == loginEnabled, Registered: c.after == loginEnabled || c.after == loginApproval}
}
func (c *loginChange) Rollback(ctx context.Context) error {
	if err := cancelled(ctx, platform.CapabilityStartup, "rollback"); err != nil {
		return err
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	if err := cancelled(ctx, platform.CapabilityStartup, "rollback"); err != nil {
		return err
	}
	if c.service.status() != c.after {
		return failure(platform.CapabilityStartup, "rollback", platform.FailureStale)
	}
	if c.before == c.after {
		return nil
	}
	if !c.service.set(c.before != loginAbsent) || c.service.status() != c.before {
		return failure(platform.CapabilityStartup, "rollback", platform.FailureFailed)
	}
	return nil
}

func changeLogin(s loginService, enabled bool) (platform.StartupChange, error) {
	state, err := loginState(s)
	if err != nil {
		return nil, err
	}
	before := s.status()
	if before == loginApproval && enabled {
		return nil, failure(platform.CapabilityStartup, "set", platform.FailurePermissionRequired)
	}
	if state.Enabled == enabled && before != loginApproval {
		return &loginChange{s, before, before}, nil
	}
	if !s.set(enabled) {
		return nil, failure(platform.CapabilityStartup, "set", platform.FailureFailed)
	}
	after := s.status()
	if after == loginApproval {
		if before == loginAbsent {
			if !s.set(false) || s.status() != loginAbsent {
				return nil, failure(platform.CapabilityStartup, "rollback", platform.FailureFailed)
			}
		}
		return nil, failure(platform.CapabilityStartup, "set", platform.FailurePermissionRequired)
	}
	if (enabled && after != loginEnabled) || (!enabled && after != loginAbsent) {
		return nil, failure(platform.CapabilityStartup, "set", platform.FailureFailed)
	}
	return &loginChange{s, before, after}, nil
}

// SetEnabled changes the login item only after an explicit request.
func (a *Adapter) SetEnabled(ctx context.Context, enabled bool) (platform.StartupChange, error) {
	if err := cancelled(ctx, platform.CapabilityStartup, "set"); err != nil {
		return nil, err
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	if err := cancelled(ctx, platform.CapabilityStartup, "set"); err != nil {
		return nil, err
	}
	return changeLogin(newLoginService(), enabled)
}

var _ platform.Startup = (*Adapter)(nil)
