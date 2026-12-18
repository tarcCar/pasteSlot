//go:build windows

package windows

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"pasteslot/internal/platform"
)

func TestWindowsPasteChoosesDirectTypingBeforeClipboardAccess(t *testing.T) {
	for _, tc := range []struct {
		name   string
		text   string
		direct bool
		reject bool
	}{
		{name: "url", direct: true, text: "https://example.invalid/pasteslot"},
		{name: "accented text and emoji", direct: true, text: "a caf\u00e9 \U0001F680"},
		{name: "at UTF-16 limit", direct: true, text: strings.Repeat("\U0001F680", maxDirectTypingUnits/2)},
		{name: "beyond UTF-16 limit", text: strings.Repeat("\U0001F680", maxDirectTypingUnits/2) + "a"},
		{name: "newline", text: "a\nb"},
		{name: "carriage return", text: "a\rb"},
		{name: "tab", text: "a\tb"},
		{name: "Unicode paragraph separator", text: "a\u2029b"},
		{name: "NUL", text: "a\x00b", reject: true},
		{name: "invalid UTF-8", text: "a\xff", reject: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakePasteOps{}
			foreground, _ := newTestForeground(ops)
			token, err := foreground.Capture(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			result, err := foreground.PasteText(context.Background(), token, tc.text)
			switch {
			case tc.direct:
				if err != nil || result != (platform.PasteResult{InputSubmitted: true, ClipboardUntouched: true}) ||
					!reflect.DeepEqual(ops.calls, []string{"focus", "verify-input", "type"}) {
					t.Fatalf("direct typing: result=%+v, err=%v, calls=%v", result, err, ops.calls)
				}
			default:
				if tc.reject {
					if err == nil || len(ops.calls) != 0 {
						t.Fatalf("invalid text: err=%v, calls=%v", err, ops.calls)
					}
				} else if !reflect.DeepEqual(ops.calls, []string{"owner", "snapshot-write", "close-owner"}) {
					t.Fatalf("expected clipboard route, calls=%v", ops.calls)
				}
			}
		})
	}
}

func TestDirectTypingStopsOnFocusFailureBlockedInputOrPartialSubmission(t *testing.T) {
	for _, tc := range []struct {
		name, fail string
		delivery   inputDelivery
		calls      []string
	}{
		{name: "activation", fail: "focus", calls: []string{"focus"}},
		{name: "target changed", fail: "foreground", calls: []string{"focus", "verify-input"}},
		{name: "held modifiers", fail: "modifiers", calls: []string{"focus", "verify-input"}},
		{name: "blocked input", fail: "send", calls: []string{"focus", "verify-input", "type"}},
		{name: "partial input", delivery: inputDeliveryAmbiguous, calls: []string{"focus", "verify-input", "type"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakePasteOps{fail: tc.fail, delivery: tc.delivery}
			got, err := typeWithContext(context.Background(), ops, 42, "fixture", func() bool { return true })
			if err == nil || got.InputSubmitted || !got.ClipboardUntouched ||
				got.TextDeliveryAmbiguous != (tc.delivery == inputDeliveryAmbiguous) || !reflect.DeepEqual(ops.calls, tc.calls) {
				t.Fatalf("result=%+v, err=%v, calls=%v", got, err, ops.calls)
			}
		})
	}
	ops := &fakePasteOps{}
	validations := 0
	_, err := typeWithContext(context.Background(), ops, 42, "fixture", func() bool {
		validations++
		return validations == 1
	})
	if !errors.Is(err, platform.ErrStale) || !reflect.DeepEqual(ops.calls, []string{"focus"}) {
		t.Fatalf("stale target after activation: err=%v, calls=%v", err, ops.calls)
	}
}

func TestUnicodeInputUsesUTF16PairsWithoutVirtualKeys(t *testing.T) {
	inputs := unicodeInputs(" :\u00e9\U0001F680")
	want := []uint16{' ', ':', 0xE9, 0xD83D, 0xDE80}
	if len(inputs) != 2*len(want) {
		t.Fatalf("got %d events, want %d", len(inputs), 2*len(want))
	}
	for i, unit := range want {
		for j, flag := range []uint32{keyUnicode, keyUnicode | keyUp} {
			event := &inputs[2*i+j]
			key := *(*keyboardInput)(unsafe.Pointer(&event.Data[0]))
			if event.Type != inputKeyboard || key != (keyboardInput{ScanCode: unit, Flags: flag}) {
				t.Fatalf("event %d/%d: type=%d input=%+v", i, j, event.Type, key)
			}
		}
	}
}

func TestUnicodeInputOnlyReleasesAnUnmatchedDownEvent(t *testing.T) {
	inputs := unicodeInputs("ab")
	for _, n := range []uintptr{0, 1, 2, 3, 4} {
		var calls [][]input
		delivery, _ := sendUnicodeWith(func(events []input) (uintptr, error) {
			calls = append(calls, events)
			if len(calls) == 1 {
				return n, nil
			}
			return 1, nil
		}, inputs)
		want := inputDeliveryAmbiguous
		if n == 0 {
			want = inputNotDelivered
		} else if n == 4 {
			want = inputSubmitted
		}
		if delivery != want {
			t.Fatalf("prefix %d: got %v, want %v", n, delivery, want)
		}
		if n%2 != 0 {
			if len(calls) != 2 || !reflect.DeepEqual(calls[1], inputs[n:n+1]) {
				t.Fatalf("prefix %d: cleanup sent %v", n, calls)
			}
		} else if len(calls) != 1 {
			t.Fatalf("prefix %d: expected one batch, got %d", n, len(calls))
		}
	}
}

func TestPacedUnicodeKeepsSurrogatePairsTogetherAndStopsWhenFocusChanges(t *testing.T) {
	var groups []int
	var checks, waits int
	delivery, err := sendPacedUnicode("a\U0001F680b", func(inputs []input) (uintptr, error) {
		groups = append(groups, len(inputs))
		return uintptr(len(inputs)), nil
	}, func() error {
		checks++
		if checks == 3 {
			return platform.ErrStale
		}
		return nil
	}, func() error {
		waits++
		return nil
	})
	if delivery != inputDeliveryAmbiguous || !errors.Is(err, platform.ErrStale) ||
		waits != 2 || !reflect.DeepEqual(groups, []int{2, 4}) {
		t.Fatalf("delivery=%v, err=%v, groups=%v, waits=%d", delivery, err, groups, waits)
	}
}
