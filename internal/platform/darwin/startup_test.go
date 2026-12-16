package darwin

import (
	"context"
	"errors"
	"pasteslot/internal/platform"
	"testing"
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
