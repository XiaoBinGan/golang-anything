package recording

// Minimization is what a successful minimized recording reports: the case count before
// minimization, how many cases were dropped, and the case count recorded-from.json saved for
// the retained recording.
type Minimization struct {
	From          int
	Dropped       int
	RecordedCases int
}

// minimizedReceipt is the `minimized` object recorded-from.json carries after cases were
// minimized with --write. It is readable only when it describes the recording on disk.
type minimizedReceipt struct {
	from     int
	dropped  int
	fromHash string
	toHash   string
}

// parseMinimized reads the receipt only when it names the current recording: to_hash must be
// exactly currentHash, from_hash must be a different hex digest of the same length, and both
// counts and the saved case count must fit in an int. The kept case count is taken from
// recorded-from.json rather than from the receipt, so a receipt cannot claim cases that were
// not saved.
func parseMinimized(saved map[string]any, currentHash string) (Minimization, bool) {
	raw, ok := saved["minimized"]
	if !ok {
		return Minimization{}, false
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return Minimization{}, false
	}
	from, ok := minimizedInt(object["from"])
	if !ok {
		return Minimization{}, false
	}
	dropped, ok := minimizedInt(object["dropped"])
	if !ok {
		return Minimization{}, false
	}
	fromHash, ok := object["from_hash"].(string)
	if !ok {
		return Minimization{}, false
	}
	toHash, ok := object["to_hash"].(string)
	if !ok {
		return Minimization{}, false
	}
	receipt := minimizedReceipt{from: from, dropped: dropped, fromHash: fromHash, toHash: toHash}
	if !receipt.matchesCurrentHash(currentHash) {
		return Minimization{}, false
	}
	recordedCases, ok := minimizedInt(saved["cases"])
	if !ok {
		return Minimization{}, false
	}
	return Minimization{From: from, Dropped: dropped, RecordedCases: recordedCases}, true
}

// matchesCurrentHash keeps a receipt from an older recording from being credited to this one:
// the destination must be the exact current hash, the source must have the same length, differ
// from the destination, and consist only of ASCII hex digits.
func (r minimizedReceipt) matchesCurrentHash(currentHash string) bool {
	if currentHash == "" || r.toHash != currentHash || len(r.fromHash) != len(currentHash) {
		return false
	}
	if asciiEqualFold(r.fromHash, currentHash) {
		return false
	}
	for i := 0; i < len(r.fromHash); i++ {
		c := r.fromHash[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func asciiEqualFold(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := 0; i < len(left); i++ {
		a, b := left[i], right[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

// minimizedInt reads a nonnegative JSON integer that fits in this platform's int, matching the
// unsigned size fields upstream deserializes into usize.
func minimizedInt(value any) (int, bool) {
	n, ok := asUint64(value)
	if !ok || n > uint64(int(^uint(0)>>1)) {
		return 0, false
	}
	return int(n), true
}

// MinimizedFrom reports the minimization receipt carried by a successful, non-legacy
// verification. It is returned only when before is the case count before minimization, at
// least one case was dropped, and the retained count equals both the verified case count and
// the case count recorded-from.json saved. Appended cases, a stale or tampered recording, and a
// receipt with impossible counts are never credited.
func (v Verification) MinimizedFrom(before int) (Minimization, bool) {
	if !v.OK() || v.Legacy || v.minimized == nil {
		return Minimization{}, false
	}
	min := *v.minimized
	if min.From != before || min.Dropped == 0 || min.Dropped > min.From {
		return Minimization{}, false
	}
	retained := min.From - min.Dropped
	if retained != v.Cases || min.RecordedCases != v.Cases {
		return Minimization{}, false
	}
	return min, true
}
