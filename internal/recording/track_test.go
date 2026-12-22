package recording

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeHistoryLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readHistoryLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

func TestTrackReplacesUnchangedPortAndStallsAfterThreeFlatChanges(t *testing.T) {
	crate := t.TempDir()
	if err := os.WriteFile(filepath.Join(crate, "port.go"), []byte("package p\n\nconst Version = 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	trend := Track(crate, 4, 10)
	if trend == nil {
		t.Fatal("Track returned nil for a crate with port.go")
	}
	if want := []int{4}; !reflect.DeepEqual(trend.Passed, want) || trend.Total != 10 || trend.Stalled {
		t.Fatalf("first run = %+v, want passed %v total 10 not stalled", trend, want)
	}
	history := filepath.Join(crate, DiffHistoryFile)
	lines := readHistoryLines(t, history)
	if len(lines) != 1 {
		t.Fatalf("history has %d lines, want 1", len(lines))
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("history line is not JSON: %v", err)
	}
	if entry["passed"] != float64(4) || entry["total"] != float64(10) || entry["port"] == "" {
		t.Fatalf("history entry = %v", entry)
	}
	if _, hasProfile := entry["profile"]; hasProfile {
		t.Fatalf("Track stored a profile without a comparison policy: %v", entry)
	}
	// Rerunning diff on an unchanged port replaces the tail rather than recording another try.
	if again := Track(crate, 4, 10); !reflect.DeepEqual(again.Passed, []int{4}) {
		t.Fatalf("unchanged port appended a run: %+v", again)
	}
	if lines := readHistoryLines(t, history); len(lines) != 1 {
		t.Fatalf("unchanged port left %d history lines, want 1", len(lines))
	}

	// Each change to port.go is another attempt.
	changePort := func(version, passed int) Trend {
		t.Helper()
		body := fmt.Sprintf("package p\n\nconst Version = %d\n", version)
		if err := os.WriteFile(filepath.Join(crate, "port.go"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		got := Track(crate, passed, 10)
		if got == nil {
			t.Fatal("Track returned nil")
		}
		return *got
	}
	if got := changePort(1, 4); !reflect.DeepEqual(got.Passed, []int{4, 4}) || got.Stalled {
		t.Fatalf("two flat runs = %+v, want not stalled", got)
	}
	if got := changePort(2, 4); !reflect.DeepEqual(got.Passed, []int{4, 4, 4}) || got.Stalled {
		t.Fatalf("three flat runs = %+v, want not stalled (StallAfter is 3, needs more than 3 runs)", got)
	}
	if got := changePort(3, 4); !reflect.DeepEqual(got.Passed, []int{4, 4, 4, 4}) || !got.Stalled {
		t.Fatalf("four flat runs = %+v, want stalled", got)
	}
	if got := changePort(4, 6); !reflect.DeepEqual(got.Passed, []int{4, 4, 4, 4, 6}) || got.Stalled {
		t.Fatalf("a run that gained = %+v, want not stalled", got)
	}
	changePort(5, 6)
	changePort(6, 6)
	if got := changePort(7, 6); !reflect.DeepEqual(got.Passed, []int{4, 4, 4, 4, 6, 6, 6, 6}) || !got.Stalled {
		t.Fatalf("flat runs at a new best = %+v, want stalled", got)
	}
}

func TestTrackInKeepsOnlyACompatibleContiguousSuffix(t *testing.T) {
	total := 5
	tests := []struct {
		name  string
		lines []string
		want  []int
	}{
		{
			name:  "malformed tail stops the suffix",
			lines: []string{`{"port":"a","passed":1,"total":5}`, `{"port":"b","passed":2,"total":5}`, `not json`},
			want:  []int{2},
		},
		{
			name:  "non-object tail stops the suffix",
			lines: []string{`{"port":"a","passed":1,"total":5}`, `null`},
			want:  []int{2},
		},
		{
			name:  "another total stops the suffix",
			lines: []string{`{"port":"a","passed":1,"total":5}`, `{"port":"b","passed":2,"total":4}`},
			want:  []int{2},
		},
		{
			name:  "passed above total is invalid",
			lines: []string{`{"port":"a","passed":1,"total":5}`, `{"port":"b","passed":6,"total":5}`},
			want:  []int{2},
		},
		{
			name:  "float and string counts are not unsigned integers",
			lines: []string{`{"port":"a","passed":1,"total":5}`, `{"port":"b","passed":2.0,"total":5}`},
			want:  []int{2},
		},
		{
			name:  "missing port is incompatible",
			lines: []string{`{"passed":2,"total":5}`},
			want:  []int{2},
		},
		{
			name:  "a profile is not bridged by a run without one",
			lines: []string{`{"port":"a","passed":1,"total":5,"profile":"p"}`},
			want:  []int{2},
		},
		{
			name:  "an empty profile string is still a profile",
			lines: []string{`{"port":"a","passed":1,"total":5,"profile":""}`},
			want:  []int{2},
		},
		{
			name:  "non-string profile counts as no profile",
			lines: []string{`{"port":"a","passed":1,"total":5,"profile":7}`, `{"port":"b","passed":3,"total":5}`},
			want:  []int{1, 3, 2},
		},
		{
			name:  "compatible suffix is kept in order",
			lines: []string{`{"port":"z","passed":0,"total":5}`, `{"port":"a","passed":1,"total":5}`, `{"port":"b","passed":3,"total":5}`},
			want:  []int{0, 1, 3, 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.jsonl")
			writeHistoryLines(t, path, tt.lines...)
			got := TrackIn(path, "new", 2, total)
			if !reflect.DeepEqual(got.Passed, tt.want) || got.Total != total {
				t.Fatalf("TrackIn = %+v, want passed %v total %d", got, tt.want, total)
			}
			if lines := readHistoryLines(t, path); len(lines) != len(tt.want) {
				t.Fatalf("history has %d lines, want %d: %v", len(lines), len(tt.want), lines)
			}
		})
	}
}

func TestTrackInReplacesTheTailWhenThePortDidNotChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")
	writeHistoryLines(t, path,
		`{"port":"a","passed":1,"total":5}`,
		`{"port":"b","passed":2,"total":5}`,
	)
	if got := TrackIn(path, "b", 4, 5); !reflect.DeepEqual(got.Passed, []int{1, 4}) {
		t.Fatalf("same port rerun = %+v, want [1 4]", got)
	}
	if got := TrackIn(path, "c", 4, 5); !reflect.DeepEqual(got.Passed, []int{1, 4, 4}) {
		t.Fatalf("new port = %+v, want [1 4 4]", got)
	}
	lines := readHistoryLines(t, path)
	if !strings.Contains(lines[1], `"port":"b"`) || !strings.Contains(lines[1], `"passed":4`) {
		t.Fatalf("replaced tail = %s", lines[1])
	}
	if !strings.Contains(lines[2], `"port":"c"`) {
		t.Fatalf("appended tail = %s", lines[2])
	}
}

func TestTrackProfileOnlyBridgesTheSameProfile(t *testing.T) {
	crate := t.TempDir()
	if err := os.WriteFile(filepath.Join(crate, "port.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	history := filepath.Join(crate, DiffHistoryFile)
	changePort := func(version int) {
		t.Helper()
		body := fmt.Sprintf("package p\n\nconst Version = %d\n", version)
		if err := os.WriteFile(filepath.Join(crate, "port.go"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first := TrackProfile(crate, 1, 4, "p1")
	if first == nil || !reflect.DeepEqual(first.Passed, []int{1}) {
		t.Fatalf("first profiled run = %+v", first)
	}
	lines := readHistoryLines(t, history)
	if !strings.Contains(lines[0], `"profile":"p1"`) {
		t.Fatalf("profiled entry has no profile: %s", lines[0])
	}
	changePort(1)
	if got := TrackProfile(crate, 2, 4, "p1"); !reflect.DeepEqual(got.Passed, []int{1, 2}) {
		t.Fatalf("same profile after a port change = %+v, want [1 2]", got)
	}
	// A different profile must not chain with the runs before it, even at the same total.
	changePort(2)
	if got := TrackProfile(crate, 3, 4, "p2"); !reflect.DeepEqual(got.Passed, []int{3}) {
		t.Fatalf("other profile = %+v, want [3]", got)
	}
	// A profile-less run must not chain with a profiled one either.
	changePort(3)
	if got := Track(crate, 1, 4); !reflect.DeepEqual(got.Passed, []int{1}) {
		t.Fatalf("profile-less run = %+v, want [1]", got)
	}
	// An empty profile is a profile: it is stored and chains with itself only.
	changePort(4)
	if got := TrackProfile(crate, 2, 4, ""); !reflect.DeepEqual(got.Passed, []int{2}) {
		t.Fatalf("empty-profile run = %+v, want [2]", got)
	}
	lines = readHistoryLines(t, history)
	if !strings.Contains(lines[0], `"profile":""`) {
		t.Fatalf("empty profile was omitted: %s", lines[0])
	}
	changePort(5)
	if got := TrackProfile(crate, 3, 4, ""); !reflect.DeepEqual(got.Passed, []int{2, 3}) {
		t.Fatalf("second empty-profile run = %+v, want [2 3]", got)
	}
	if got := TrackIn(history, "h", 3, 4); !reflect.DeepEqual(got.Passed, []int{3}) {
		t.Fatalf("TrackIn after empty-profile runs = %+v, want [3]", got)
	}
}

func TestTrackHistoryKeepsLastTenRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")
	var got Trend
	for i := 0; i < 12; i++ {
		got = TrackIn(path, fmt.Sprintf("h%d", i), i, 20)
	}
	want := []int{2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	if !reflect.DeepEqual(got.Passed, want) || got.Total != 20 {
		t.Fatalf("trend = %+v, want passed %v", got, want)
	}
	lines := readHistoryLines(t, path)
	if len(lines) != DiffHistoryRuns {
		t.Fatalf("history has %d lines, want %d", len(lines), DiffHistoryRuns)
	}
	for i, line := range lines {
		var entry struct {
			Port string `json:"port"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		if wantPort := fmt.Sprintf("h%d", i+2); entry.Port != wantPort {
			t.Fatalf("line %d port = %q, want %q", i, entry.Port, wantPort)
		}
	}
}

func TestLastDiffReadsTheNewestEntry(t *testing.T) {
	crate := t.TempDir()
	if _, _, ok := LastDiff(crate); ok {
		t.Fatal("LastDiff found a history in an empty crate")
	}
	path := filepath.Join(crate, DiffHistoryFile)
	TrackIn(path, "a", 1, 5)
	TrackIn(path, "b", 4, 5)
	if passed, total, ok := LastDiff(crate); !ok || passed != 4 || total != 5 {
		t.Fatalf("LastDiff = %d/%d ok=%v, want 4/5 true", passed, total, ok)
	}
	// A malformed, incomplete or float-counted newest line is not a usable last diff.
	for _, bad := range []string{
		`not json`,
		`{"port":"c","passed":2}`,
		`{"port":"c","passed":2.0,"total":5}`,
		`{"port":"c","passed":-1,"total":5}`,
		`{"port":"c","passed":2,"total":5.5}`,
	} {
		writeHistoryLines(t, path, `{"port":"good","passed":4,"total":5}`, bad)
		if passed, total, ok := LastDiff(crate); ok {
			t.Fatalf("LastDiff(%q) = %d/%d, want no entry", bad, passed, total)
		}
	}
	// Rust's lines(): a final blank line is an empty last line, not the entry before it.
	if err := os.WriteFile(path, []byte("{\"port\":\"good\",\"passed\":4,\"total\":5}\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if passed, total, ok := LastDiff(crate); ok {
		t.Fatalf("LastDiff after blank line = %d/%d, want no entry", passed, total)
	}
}

func TestTrackReturnsNilWithoutPortFile(t *testing.T) {
	crate := t.TempDir()
	if got := Track(crate, 1, 2); got != nil {
		t.Fatalf("Track without port.go = %+v, want nil", got)
	}
	if got := TrackProfile(crate, 1, 2, "p"); got != nil {
		t.Fatalf("TrackProfile without port.go = %+v, want nil", got)
	}
	if _, err := os.Stat(filepath.Join(crate, DiffHistoryFile)); !os.IsNotExist(err) {
		t.Fatalf("Track wrote history without a port file: %v", err)
	}
}

func TestTrendOfStallBoundary(t *testing.T) {
	tests := []struct {
		passed  []int
		total   int
		stalled bool
	}{
		{nil, 0, false},
		{[]int{1, 1, 1}, 5, false},
		{[]int{1, 1, 1, 1}, 5, true},
		{[]int{1, 1, 1, 1}, 0, false}, // every case passes already
		{[]int{4, 4, 4, 4}, 5, true},
		{[]int{1, 2, 2, 3}, 5, false}, // the last run gained over all earlier runs
		{[]int{5, 5, 5, 4}, 10, true}, // a backwards run gained nothing either
		{[]int{0, 1, 0, 1}, 5, false}, // the last three include the earlier best (1)
		{[]int{1, 0, 0, 0}, 5, true},  // no run after the first gains anything
	}
	for _, tt := range tests {
		got := trendOf(tt.passed, tt.total)
		if got.Stalled != tt.stalled || got.Total != tt.total || !reflect.DeepEqual(got.Passed, tt.passed) {
			t.Fatalf("trendOf(%v, %d) = %+v, want stalled=%v", tt.passed, tt.total, got, tt.stalled)
		}
	}
}
