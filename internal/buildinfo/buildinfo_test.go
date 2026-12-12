package buildinfo

import "testing"

func TestSummaryIncludesBuildMetadata(t *testing.T) {
	oldVersion, oldCommit, oldBuildTime := Version, Commit, BuildTime
	t.Cleanup(func() {
		Version, Commit, BuildTime = oldVersion, oldCommit, oldBuildTime
	})

	Version, Commit, BuildTime = "1.2.3", "abc123", "2026-12-12T10:00:00Z"
	want := "PasteSlot 1.2.3 (commit abc123, built 2026-12-12T10:00:00Z)"
	if got := Summary(); got != want {
		t.Fatalf("Summary() = %q, want %q", got, want)
	}
}

func TestSummaryHasDevelopmentDefaults(t *testing.T) {
	oldVersion, oldCommit, oldBuildTime := Version, Commit, BuildTime
	t.Cleanup(func() {
		Version, Commit, BuildTime = oldVersion, oldCommit, oldBuildTime
	})

	Version, Commit, BuildTime = "dev", "unknown", "unknown"
	want := "PasteSlot dev (commit unknown, built unknown)"
	if got := Summary(); got != want {
		t.Fatalf("Summary() = %q, want %q", got, want)
	}
}
