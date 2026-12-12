//go:build windows

package windows

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

type fakePasteOps struct {
	calls    []string
	target   uintptr
	previous string
	fail     string
}

func (f *fakePasteOps) createClipboardOwner() (uintptr, func(), error) {
	f.calls = append(f.calls, "owner")
	return 99, func() { f.calls = append(f.calls, "close-owner") }, nil
}

func (f *fakePasteOps) snapshotAndWrite(owner uintptr, text string) (string, error) {
	f.calls = append(f.calls, "snapshot-write")
	if owner != 99 || text != "sample text" {
		return "", errors.New("unexpected clipboard arguments")
	}
	if f.fail == "snapshot-write" {
		return "", errors.New("clipboard unavailable")
	}
	return f.previous, nil
}

func (f *fakePasteOps) restore(owner uintptr, text string) error {
	f.calls = append(f.calls, "restore")
	if owner != 99 || text != f.previous {
		return errors.New("unexpected clipboard restore arguments")
	}
	if f.fail == "restore" {
		return errors.New("clipboard unavailable")
	}
	return nil
}

func (f *fakePasteOps) focus(target uintptr) error {
	f.calls = append(f.calls, "focus")
	f.target = target
	if f.fail == "focus" {
		return errors.New("foreground denied")
	}
	return nil
}

func (f *fakePasteOps) sendCtrlV() error {
	f.calls = append(f.calls, "send")
	if f.fail == "send" {
		return errors.New("short input count")
	}
	return nil
}

func TestPasteWithOrdersClipboardFocusInputAndRestore(t *testing.T) {
	ops := &fakePasteOps{previous: "previous clipboard"}
	var delayed bool
	err := pasteWith(ops, 42, "sample text", func() { delayed = true })
	if err != nil {
		t.Fatal(err)
	}
	if !delayed {
		t.Fatal("paste delay was not observed before restoration")
	}
	want := []string{"owner", "snapshot-write", "focus", "send", "restore", "close-owner"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
	if ops.target != 42 {
		t.Fatalf("focus target = %d, want 42", ops.target)
	}
}

func TestCaptureHotkeyTargetBeforeDeliveringEvent(t *testing.T) {
	called := false
	event := captureHotkeyTarget(Paste, func() uintptr {
		called = true
		return 42
	})
	if !called || event.Action != Paste || event.Target != 42 {
		t.Fatalf("event = %+v, foreground captured = %v", event, called)
	}
}

func TestPasteWithFocusFailureRestoresClipboardWithoutSending(t *testing.T) {
	ops := &fakePasteOps{previous: "previous clipboard", fail: "focus"}
	err := pasteWith(ops, 42, "sample text", func() { t.Fatal("delay called after focus failure") })
	if err == nil || !strings.Contains(err.Error(), "restore target focus") {
		t.Fatalf("error = %v, want focus error", err)
	}
	want := []string{"owner", "snapshot-write", "focus", "restore", "close-owner"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
}

func TestPasteWithSendFailureRestoresClipboard(t *testing.T) {
	ops := &fakePasteOps{previous: "previous clipboard", fail: "send"}
	err := pasteWith(ops, 42, "sample text", func() { t.Fatal("delay called after send failure") })
	if err == nil || !strings.Contains(err.Error(), "send paste input") {
		t.Fatalf("error = %v, want send error", err)
	}
	want := []string{"owner", "snapshot-write", "focus", "send", "restore", "close-owner"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
}

func TestPasteWithSnapshotFailureDoesNotFocusOrSend(t *testing.T) {
	ops := &fakePasteOps{previous: "previous clipboard", fail: "snapshot-write"}
	err := pasteWith(ops, 42, "sample text", func() { t.Fatal("delay called after clipboard failure") })
	if err == nil || !strings.Contains(err.Error(), "clipboard snapshot or write") {
		t.Fatalf("error = %v, want clipboard error", err)
	}
	want := []string{"owner", "snapshot-write", "close-owner"}
	if !reflect.DeepEqual(ops.calls, want) {
		t.Fatalf("calls = %v, want %v", ops.calls, want)
	}
}

func TestPasteWithRestoreFailureReportsPartialPasteWithoutText(t *testing.T) {
	ops := &fakePasteOps{previous: "private text", fail: "restore"}
	err := pasteWith(ops, 42, "sample text", func() {})
	if err == nil || !strings.Contains(err.Error(), "could not be restored") {
		t.Fatalf("error = %v, want restoration failure", err)
	}
	if strings.Contains(err.Error(), "private text") || strings.Contains(err.Error(), "sample text") {
		t.Fatalf("error contains clipboard or slot text: %v", err)
	}
}

func TestPasteWithRejectsMissingTargetAndEmptySlot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target uintptr
		text   string
	}{
		{name: "missing target", text: "sample text"},
		{name: "empty slot", target: 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakePasteOps{}
			err := pasteWith(ops, tc.target, tc.text, func() {})
			if err == nil {
				t.Fatal("expected validation error")
			}
			if len(ops.calls) != 0 {
				t.Fatalf("native calls = %v, want none", ops.calls)
			}
		})
	}
}
