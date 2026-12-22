package recording

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DiffHistoryFile is where diff runs are appended, relative to the crate: one JSON object per
// line with the port file's hash, how many cases matched, the case total, and optionally the
// comparison profile that produced the count.
const DiffHistoryFile = ".golang-anything/diff-history.jsonl"

// DiffHistoryRuns is how many recent runs the trend looks at.
const DiffHistoryRuns = 10

// StallAfter is the number of consecutive changes to the port that gain no matching case before
// a run still below total is reported as stalled.
const StallAfter = 3

// Trend is the recent progress of a port, ported from upstream's Trend.
type Trend struct {
	// Passed holds the cases matching after each change to the port file, oldest first (the
	// last DiffHistoryRuns).
	Passed []int `json:"passed"`
	Total  int   `json:"total"`
	// Stalled is set when the last StallAfter changes gained nothing over the best earlier run
	// while cases still fail.
	Stalled bool `json:"stalled"`
}

// historyRun is one stored diff-history line, validated and ready to be merged into the trend.
type historyRun struct {
	fields map[string]json.RawMessage
	port   string
	passed int
}

// Track records one diff run for the crate's port.go under no comparison profile, and returns
// the trend. Rerunning diff on an unchanged port is not another attempt, so it replaces the last
// run instead of appending. It returns nil when port.go cannot be read, matching upstream's
// `track`.
func Track(crateDir string, passed, total int) *Trend {
	hash, ok := portHash(crateDir)
	if !ok {
		return nil
	}
	trend := trackRun(filepath.Join(crateDir, DiffHistoryFile), hash, passed, total, nil)
	return &trend
}

// TrackProfile is Track under a comparison profile. The profile identifies the recording and
// comparison policy that turned exact results into the count; a run under another profile is
// not bridged by the trend, so a change to a setting cannot read as progress. Upstream builds
// that profile from the manifest and known differences; Go has no comparison-profile builder
// yet, so its crates record runs through Track, which stores no profile field.
func TrackProfile(crateDir string, passed, total int, profile string) *Trend {
	hash, ok := portHash(crateDir)
	if !ok {
		return nil
	}
	trend := trackRun(filepath.Join(crateDir, DiffHistoryFile), hash, passed, total, &profile)
	return &trend
}

// portHash is the SHA-256 hex of the crate's port.go, the Go counterpart of upstream's
// sha256_hex(read("src/port.rs")).
func portHash(crateDir string) (string, bool) {
	port, err := os.ReadFile(filepath.Join(crateDir, "port.go"))
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(port)
	return hex.EncodeToString(sum[:]), true
}

// TrackIn records a diff run in the history file at path for a port file with the given hash,
// without a comparison profile, and returns the trend. A rerun with the same hash replaces the
// last entry; other entries are kept while their total agrees and they remain a contiguous
// suffix, so a change that makes the old counts incomparable is never bridged.
func TrackIn(path, hash string, passed, total int) Trend {
	return trackRun(path, hash, passed, total, nil)
}

// trackRun is upstream's track_run: read the last runs that form a contiguous compatible suffix,
// replace the tail when the port file did not change, append otherwise, keep the last
// DiffHistoryRuns, write the file whole, and compute the trend.
func trackRun(path, hash string, passed, total int, profile *string) Trend {
	data, _ := os.ReadFile(path)
	lines := rustLines(string(data))
	var runs []historyRun
	for i := len(lines) - 1; i >= 0 && len(runs) < DiffHistoryRuns; i-- {
		run, ok := parseHistoryRun(lines[i], total, profile)
		if !ok {
			break
		}
		runs = append(runs, run)
	}
	for i, j := 0, len(runs)-1; i < j; i, j = i+1, j-1 {
		runs[i], runs[j] = runs[j], runs[i]
	}
	if n := len(runs); n > 0 && runs[n-1].port == hash {
		runs[n-1] = newHistoryRun(hash, passed, total, profile)
	} else {
		runs = append(runs, newHistoryRun(hash, passed, total, profile))
	}
	if keep := len(runs) - DiffHistoryRuns; keep > 0 {
		runs = runs[keep:]
	}
	var text strings.Builder
	for _, run := range runs {
		line, err := json.Marshal(run.fields)
		if err != nil {
			continue
		}
		text.Write(line)
		text.WriteByte('\n')
	}
	writeHistory(path, []byte(text.String()))
	passedCounts := make([]int, len(runs))
	for i, run := range runs {
		passedCounts[i] = run.passed
	}
	return trendOf(passedCounts, total)
}

// newHistoryRun builds the entry this run writes. The profile key is present only when a profile
// was supplied (an empty profile is still a profile), like upstream's Option<&str>.
func newHistoryRun(hash string, passed, total int, profile *string) historyRun {
	fields := map[string]json.RawMessage{}
	portJSON, _ := json.Marshal(hash)
	fields["port"] = portJSON
	passedJSON, _ := json.Marshal(passed)
	fields["passed"] = passedJSON
	totalJSON, _ := json.Marshal(total)
	fields["total"] = totalJSON
	if profile != nil {
		profileJSON, _ := json.Marshal(*profile)
		fields["profile"] = profileJSON
	}
	return historyRun{fields: fields, port: hash, passed: passed}
}

// parseHistoryRun returns the run on one history line when it is compatible with total and
// profile: total must equal the current case count, the profile must be the same (absent or
// non-string counts as no profile), port must be a string, and passed must be an unsigned count
// no larger than total. A malformed or incompatible line stops the suffix.
func parseHistoryRun(line string, total int, profile *string) (historyRun, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &fields); err != nil || fields == nil {
		return historyRun{}, false
	}
	runTotal, ok := historyUnsigned(fields["total"])
	if !ok || total < 0 || runTotal != uint64(total) {
		return historyRun{}, false
	}
	var storedProfile *string
	if raw, has := fields["profile"]; has {
		// serde_json's as_str gives None for every non-string JSON value, so a non-string profile
		// is treated as no profile rather than a malformed line.
		if err := json.Unmarshal(raw, &storedProfile); err != nil {
			storedProfile = nil
		}
	}
	if profile == nil {
		if storedProfile != nil {
			return historyRun{}, false
		}
	} else if storedProfile == nil || *storedProfile != *profile {
		return historyRun{}, false
	}
	var port *string
	if raw, has := fields["port"]; !has || json.Unmarshal(raw, &port) != nil || port == nil {
		return historyRun{}, false
	}
	runPassed, ok := historyUnsigned(fields["passed"])
	if !ok || runPassed > uint64(runTotal) {
		return historyRun{}, false
	}
	return historyRun{fields: fields, port: *port, passed: int(runPassed)}, true
}

// historyUnsigned reads a JSON unsigned integer the way serde_json's as_u64 does: only an
// integer spelling, not a float, exponent, negative number or string.
func historyUnsigned(raw json.RawMessage) (uint64, bool) {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return 0, false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
	}
	value, err := strconv.ParseUint(text, 10, 64)
	return value, err == nil
}

// trendOf is upstream's trend: stalled once there are more runs than StallAfter, cases still
// fail, and the last StallAfter runs gained nothing over the best earlier run.
func trendOf(passed []int, total int) Trend {
	n := len(passed)
	stalled := false
	if n > StallAfter && passed[n-1] < total {
		best := passed[0]
		for _, count := range passed[:n-StallAfter] {
			if count > best {
				best = count
			}
		}
		stalled = true
		for _, count := range passed[n-StallAfter:] {
			if count > best {
				stalled = false
				break
			}
		}
	}
	return Trend{Passed: passed, Total: total, Stalled: stalled}
}

// LastDiff returns the passed and total counts of the newest diff-history entry in the crate.
// The second result is false when there is no readable entry with both counts.
func LastDiff(crateDir string) (int, int, bool) {
	data, err := os.ReadFile(filepath.Join(crateDir, DiffHistoryFile))
	if err != nil {
		return 0, 0, false
	}
	lines := rustLines(string(data))
	if len(lines) == 0 {
		return 0, 0, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &fields); err != nil || fields == nil {
		return 0, 0, false
	}
	passed, ok := historyUnsigned(fields["passed"])
	if !ok {
		return 0, 0, false
	}
	total, ok := historyUnsigned(fields["total"])
	if !ok {
		return 0, 0, false
	}
	maxInt := uint64(^uint(0) >> 1)
	if passed > maxInt || total > maxInt {
		return 0, 0, false
	}
	return int(passed), int(total), true
}

// writeHistory writes the history whole through a temporary file and rename, so a run stopped
// while writing cannot leave a truncated file that loses every earlier count. Failures are
// ignored, as upstream's track_run does, and the returned trend still reflects this run.
func writeHistory(path string, data []byte) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return
	}
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)
		return
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
	}
}
