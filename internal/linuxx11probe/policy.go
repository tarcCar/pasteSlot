package linuxx11probe

// Snapshot permits the probe to change an empty selection only. X11 selections
// are served by clients, so arbitrary formats cannot be copied safely here.
func CanReplace(owner uint32) bool { return owner == 0 }

// FreshOwner is evidence of a change, never proof of the writer's identity.
func FreshOwner(before, after uint32) bool { return after != 0 && after != before }

// LockVariants covers Caps Lock and Num Lock when their masks are known.
func LockVariants(base, caps, num uint16) []uint16 {
	var result []uint16
	seen := map[uint16]bool{}
	for _, mask := range []uint16{base, base | caps, base | num, base | caps | num} {
		if !seen[mask] {
			seen[mask] = true
			result = append(result, mask)
		}
	}
	return result
}

// VerifiedCapture stays false until writer attribution is available.
func VerifiedCapture(_, _ uint32) bool { return false }
