package darwin

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"pasteslot/internal/platform"
)

type fakeLogin struct {
	value int
	fail  bool
}

func (f *fakeLogin) status() int { return f.value }
func (f *fakeLogin) set(enabled bool) bool {
	if f.fail {
		return false
	}
	if enabled {
		f.value = loginEnabled
	} else {
		f.value = loginAbsent
	}
	return true
}
func TestLoginChange(t *testing.T) {
	f := &fakeLogin{}
	c, err := changeLogin(f, true)
	if err != nil || !c.State().Enabled {
		t.Fatal("enable failed", err)
	}
	f.value = loginApproval
	if err = c.Rollback(context.Background()); !errors.Is(err, platform.ErrStale) {
		t.Fatal("external change overwritten", err)
	}
	if _, err = changeLogin(f, true); !errors.Is(err, platform.ErrPermissionRequired) {
		t.Fatal("approval not reported", err)
	}
	f.value = loginAbsent
	f.fail = true
	if _, err = changeLogin(f, true); !errors.Is(err, platform.ErrFailed) {
		t.Fatal("failure not reported", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = (&Adapter{}).SetEnabled(ctx, true); !errors.Is(err, platform.ErrCancelled) {
		t.Fatal("cancellation not reported", err)
	}
}

type approvalLogin struct {
	value        int
	failRollback bool
}

func (f *approvalLogin) status() int { return f.value }
func (f *approvalLogin) set(enabled bool) bool {
	if enabled {
		f.value = loginApproval
		return true
	}
	if f.failRollback {
		return false
	}
	f.value = loginAbsent
	return true
}
func TestLoginApprovalRollback(t *testing.T) {
	f := &approvalLogin{}
	if _, err := changeLogin(f, true); !errors.Is(err, platform.ErrPermissionRequired) || f.value != loginAbsent {
		t.Fatal("approval rollback failed", err)
	}
	f.failRollback = true
	if _, err := changeLogin(f, true); !errors.Is(err, platform.ErrFailed) {
		t.Fatal("rollback failure hidden", err)
	}
	f.failRollback = false
	if _, err := changeLogin(f, false); err != nil || f.value != loginAbsent {
		t.Fatal("pending item could not be disabled", err)
	}
}

type checkedContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (c *checkedContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}

func TestLoginCancellationWhileWaiting(t *testing.T) {
	for _, operation := range []string{"set", "rollback"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			observed := &checkedContext{Context: ctx, checked: make(chan struct{})}
			service := &fakeLogin{value: loginAbsent}
			change := &loginChange{service: service, before: loginEnabled, after: loginAbsent}
			result := make(chan error, 1)
			loginMu.Lock()
			go func() {
				if operation == "set" {
					_, err := (&Adapter{}).SetEnabled(observed, true)
					result <- err
				} else {
					result <- change.Rollback(observed)
				}
			}()
			select {
			case <-observed.checked:
			case <-time.After(5 * time.Second):
				loginMu.Unlock()
				t.Fatal("operation did not check cancellation")
			}
			cancel()
			loginMu.Unlock()
			select {
			case err := <-result:
				if !errors.Is(err, platform.ErrCancelled) {
					t.Fatalf("expected cancellation, got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("operation did not finish")
			}
			if service.value != loginAbsent {
				t.Fatal("cancelled rollback changed registration")
			}
		})
	}
}
