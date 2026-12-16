// Package macosprobe contains conservative clipboard decisions for the experimental
// macOS prototype. It does not access the desktop or hold clipboard contents.
package macosprobe

// SnapshotKind describes the only pasteboard states the prototype can preserve.
type SnapshotKind int

const (
	Unsupported SnapshotKind = iota
	Empty
	PlainText
)

// ClassifySnapshot accepts an empty board or one readable plain-text item.
// Other representations may contain data that cannot safely be reproduced.
func ClassifySnapshot(items, types int, plainText, readable bool) SnapshotKind {
	if items == 0 && types == 0 {
		return Empty
	}
	if items == 1 && types == 1 && plainText && readable {
		return PlainText
	}
	return Unsupported
}

// Fresh reports a change after an explicit copy request. It does not establish
// which application changed the pasteboard.
func Fresh(before, after int64) bool {
	return before >= 0 && after > before
}

// CanRestore permits restoration only while the recorded write count is current.
// The check is best effort because the pasteboard has no atomic compare-and-set.
func CanRestore(owned, current int64) bool {
	return owned >= 0 && owned == current
}
