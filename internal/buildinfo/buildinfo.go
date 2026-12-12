package buildinfo

import "fmt"

// These values can be set at link time with go build -ldflags.
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

// Summary returns build provenance without including application data.
func Summary() string {
	return fmt.Sprintf("PasteSlot %s (commit %s, built %s)", Version, Commit, BuildTime)
}
