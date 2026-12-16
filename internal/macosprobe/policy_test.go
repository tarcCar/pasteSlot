package macosprobe

import "testing"

func TestClassifySnapshot(t *testing.T) {
	tests := []struct {
		name            string
		items, types    int
		plain, readable bool
		want            SnapshotKind
	}{
		{"empty", 0, 0, false, false, Empty},
		{"text", 1, 1, true, true, PlainText},
		{"unreadable", 1, 1, true, false, Unsupported},
		{"non-text", 1, 1, false, true, Unsupported},
		{"multiple formats", 1, 2, true, true, Unsupported},
		{"multiple items", 2, 1, true, true, Unsupported},
		{"unknown", -1, 0, false, false, Unsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifySnapshot(tt.items, tt.types, tt.plain, tt.readable); got != tt.want {
				t.Fatalf("ClassifySnapshot() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCountDecisions(t *testing.T) {
	for _, tt := range []struct {
		name           string
		before, after  int64
		fresh, restore bool
	}{
		{"unchanged", 5, 5, false, true},
		{"changed", 5, 6, true, false},
		{"older", 5, 4, false, false},
		{"invalid", -1, -1, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if Fresh(tt.before, tt.after) != tt.fresh || CanRestore(tt.before, tt.after) != tt.restore {
				t.Fatal("unexpected count decision")
			}
		})
	}
}
