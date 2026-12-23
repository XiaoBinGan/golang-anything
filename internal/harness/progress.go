package harness

import (
	"sort"
	"strconv"
	"strings"
)

// AfterLines returns text after its first n lines. It is the Go form of
// upstream's after_lines, used to keep only the driver output written by the
// current replay round.
func AfterLines(text string, n int) string {
	for ; n > 0; n-- {
		end := strings.IndexByte(text, '\n')
		if end < 0 {
			return ""
		}
		text = text[end+1:]
	}
	return text
}

// ProgressCounts reads a driver's progress file. A driver writes N as it starts
// input N and "N invalid" when the arguments do not fit the original's declared
// parameter types. skip is how many inputs were recorded before this attempt,
// so reached and invalid count this attempt's inputs.
//
// lastStarted is the greatest N in the file; started reports whether any N was
// present. Invalid indices are deduplicated, shifted by skip, and sorted.
func ProgressCounts(progress string, skip int) (lastStarted int, started bool, reached int, invalid []int) {
	if skip < 0 {
		skip = 0
	}
	seenInvalid := make(map[int]bool)
	for _, line := range rustLines(progress) {
		words := strings.Fields(line)
		if len(words) == 0 {
			continue
		}
		index, ok := parseUsize(words[0])
		if !ok {
			continue
		}
		if !started || index > lastStarted {
			lastStarted = index
			started = true
		}
		if len(words) > 1 && words[1] == "invalid" && index >= skip {
			seenInvalid[index-skip] = true
		}
	}
	maxInt := int(^uint(0) >> 1)
	if started && lastStarted >= skip {
		if lastStarted == maxInt {
			reached = maxInt - skip
		} else {
			reached = lastStarted + 1 - skip
		}
	}
	invalid = make([]int, 0, len(seenInvalid))
	for index := range seenInvalid {
		invalid = append(invalid, index)
	}
	sort.Ints(invalid)
	return lastStarted, started, reached, invalid
}

// parseUsize accepts a non-negative decimal integer that fits in an int, as
// upstream's usize parse does on the host.
func parseUsize(word string) (int, bool) {
	// Rust's integer parser accepts one leading plus sign.
	word = strings.TrimPrefix(word, "+")
	parsed, err := strconv.ParseUint(word, 10, 64)
	if err != nil || parsed > uint64(^uint(0)>>1) {
		return 0, false
	}
	return int(parsed), true
}
