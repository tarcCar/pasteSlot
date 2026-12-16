package linuxx11probe

import "testing"

func TestClipboardPolicy(t *testing.T) {
	if !CanReplace(0) || CanReplace(42) || FreshOwner(4, 4) || !FreshOwner(4, 5) || FreshOwner(4, 0) || VerifiedCapture(4, 5) {
		t.Fatal("unsafe clipboard decision")
	}
}

func TestLockVariants(t *testing.T) {
	got := LockVariants(4, 2, 16)
	if len(got) != 4 || got[3] != 22 {
		t.Fatal(got)
	}
	if got := LockVariants(4, 0, 0); len(got) != 1 {
		t.Fatal(got)
	}
}
