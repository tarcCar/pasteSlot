//go:build windows

package windows

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"
)

var instanceTestID atomic.Uint64

func TestSingleInstanceAcquisitionDuplicateAndRelease(t *testing.T) {
	name := fmt.Sprintf(`Local\PasteSlot.Test.%d.%d`, os.Getpid(), instanceTestID.Add(1))
	first, err := acquireSingleInstance(name)
	if err != nil {
		t.Fatalf("first acquisition: %v", err)
	}
	defer first.Close()

	if second, err := acquireSingleInstance(name); err != ErrAlreadyRunning {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("duplicate acquisition = (%v, %v), want ErrAlreadyRunning", second, err)
	}

	if err := first.Close(); err != nil {
		t.Fatalf("release first acquisition: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("repeat release: %v", err)
	}

	third, err := acquireSingleInstance(name)
	if err != nil {
		t.Fatalf("reacquisition after release: %v", err)
	}
	if err := third.Close(); err != nil {
		t.Fatalf("release reacquired mutex: %v", err)
	}
}
