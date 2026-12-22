package recording

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SavedCoverage returns the coverage `record` saved in RecordedFromFile:
// {"lines", "reached", "files": [{"file", "lines", "reached", "missed"}]}.
// The result is the object under "coverage"; it reports false when the file
// is absent, malformed, or carries no coverage object.
func SavedCoverage(crateDir string) (map[string]any, bool) {
	raw, err := os.ReadFile(filepath.Join(crateDir, RecordedFromFile))
	if err != nil {
		return nil, false
	}
	var saved struct {
		Coverage json.RawMessage `json:"coverage"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil || len(saved.Coverage) == 0 {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(saved.Coverage))
	decoder.UseNumber()
	var coverage map[string]any
	if err := decoder.Decode(&coverage); err != nil || coverage == nil {
		return nil, false
	}
	return coverage, true
}

// CoverageLine is one line for a person: how much of the original the recorded
// cases ran, and where they did not reach. It reports false when coverage has
// no line count, no reached count, or zero lines.
func CoverageLine(coverage map[string]any) (string, bool) {
	lines, ok := unsignedField(coverage["lines"])
	if !ok {
		return "", false
	}
	reached, ok := unsignedField(coverage["reached"])
	if !ok || lines == 0 {
		return "", false
	}

	type missedFile struct {
		file   string
		missed string
		left   uint64
	}
	var files []missedFile
	if listed, ok := coverage["files"].([]any); ok {
		for _, entry := range listed {
			object, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			missed, ok := object["missed"].(string)
			if !ok || missed == "" {
				continue
			}
			file, ok := object["file"].(string)
			if !ok {
				file = "?"
			}
			fileLines, _ := unsignedField(object["lines"])
			fileReached, _ := unsignedField(object["reached"])
			left := uint64(0)
			if fileLines > fileReached {
				left = fileLines - fileReached
			}
			files = append(files, missedFile{file: file, missed: missed, left: left})
		}
	}
	// Rust's sort_by_key is stable: files that miss the same number of lines
	// keep the order record wrote them in.
	sort.SliceStable(files, func(i, j int) bool { return files[i].left > files[j].left })

	shown := files
	if len(shown) > 4 {
		shown = shown[:4]
	}
	missed := make([]string, 0, len(shown))
	for _, file := range shown {
		missed = append(missed, fmt.Sprintf("%s: %s", file.file, file.missed))
	}
	if len(files) > 4 {
		missed = append(missed, fmt.Sprintf("%s, listed in %s", countLines(uint64(len(files)-4), "more file"), RecordedFromFile))
	}

	line := fmt.Sprintf("the recorded cases ran %d of the original's %s (%s)",
		reached, countLines(lines, "line"), percent(reached, lines))
	if len(missed) > 0 {
		line += fmt.Sprintf("; never ran: %s (add inputs that reach them, e.g. `record --from-tests`)",
			strings.Join(missed, "; "))
	}
	return line, true
}

// percent is a whole-number share that never says "100%" unless the counts
// are equal. Below 100 the share is floored: 99.9% rounds to 99%, so a line
// that never ran is not reported as full coverage.
func percent(reached, lines uint64) string {
	if reached >= lines {
		return "100%"
	}
	// reached*100 overflows u64 near the top of the range, so the product is
	// formed as 128 bits. Below the divider the quotient always fits.
	hi, lo := bits.Mul64(reached, 100)
	share, _ := bits.Div64(hi, lo, lines)
	return fmt.Sprintf("%d%%", share)
}

// countLines is upstream report::count: "1 line"/"2 lines", "1 more file"/"2 more files".
func countLines(n uint64, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// unsignedField reads a JSON count the way serde_json's Value::as_u64 does:
// only a non-negative integer counts. A decoded json.Number keeps full u64
// precision; a Go integer is accepted for callers that build coverage maps.
func unsignedField(value any) (uint64, bool) {
	switch v := value.(type) {
	case json.Number:
		if n, err := strconv.ParseInt(string(v), 10, 64); err == nil {
			if n < 0 {
				return 0, false
			}
			return uint64(n), true
		}
		n, err := strconv.ParseUint(string(v), 10, 64)
		return n, err == nil
	case int:
		if v < 0 {
			return 0, false
		}
		return uint64(v), true
	case int64:
		if v < 0 {
			return 0, false
		}
		return uint64(v), true
	case uint:
		return uint64(v), true
	case uint64:
		return v, true
	}
	return 0, false
}
