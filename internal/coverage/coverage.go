// Package coverage reports the recorded original-line coverage and per-function case counts for a crate.
package coverage

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// Line is the coverage.json shape written by record.
type Line struct {
	Covered  int     `json:"covered"`
	Total    int     `json:"total"`
	Percent  float64 `json:"percent"`
	Measured bool    `json:"measured"`
	Note     string  `json:"note,omitempty"`
	SHA256   string  `json:"sha256,omitempty"`
}

// Function is the case count for one exported function.
type Function struct {
	Name  string `json:"name"`
	Cases int    `json:"cases"`
}

// Report is the data printed by the coverage command.
type Report struct {
	Lines     Line       `json:"lines"`
	Functions []Function `json:"functions"`
	Intervals []Interval `json:"intervals,omitempty"`
	// InputAudit is the recorded-input shape/range audit. It is additive: callers that only
	// need the original line and case summary keep the Lines, Functions and Intervals fields.
	InputAudit *AuditReport `json:"input_audit,omitempty"`
}

// Validate checks that a recorded line report is internally consistent. A percent
// outside 0..100, more covered lines than total lines, or a percent that disagrees
// with covered/total is a corrupted or hand-edited coverage.json, not a result.
func Validate(l Line) error {
	if l.Covered < 0 || l.Total < 0 {
		return fmt.Errorf("covered and total must not be negative (covered=%d total=%d)", l.Covered, l.Total)
	}
	if l.Covered > l.Total {
		return fmt.Errorf("covered (%d) is greater than total (%d)", l.Covered, l.Total)
	}
	if l.Percent < 0 || l.Percent > 100 {
		return fmt.Errorf("percent %.1f is outside 0..100", l.Percent)
	}
	if l.Total == 0 {
		if l.Percent != 0 {
			return fmt.Errorf("percent %.1f with zero total lines", l.Percent)
		}
		return nil
	}
	want := math.Round(float64(l.Covered)/float64(l.Total)*1000) / 10
	if math.Abs(l.Percent-want) > 0.051 {
		return fmt.Errorf("percent %.1f disagrees with covered/total %d/%d (want %.1f)", l.Percent, l.Covered, l.Total, want)
	}
	return nil
}

func load(crateDir string) (Report, error) {
	var r Report
	raw, err := os.ReadFile(filepath.Join(crateDir, "coverage.json"))
	if err == nil {
		if err := json.Unmarshal(raw, &r.Lines); err != nil {
			return r, fmt.Errorf("coverage.json: %w", err)
		}
		if err := Validate(r.Lines); err != nil {
			return r, fmt.Errorf("coverage.json: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return r, err
	}
	list, err := cases.ReadRecorded(crateDir)
	if err != nil {
		return r, err
	}
	counts := map[string]int{}
	for _, raw := range list {
		if fn, ok := map[string]any(raw)["fn"].(string); ok {
			counts[fn]++
		}
	}
	for name, n := range counts {
		r.Functions = append(r.Functions, Function{Name: name, Cases: n})
	}
	sort.Slice(r.Functions, func(i, j int) bool { return r.Functions[i].Name < r.Functions[j].Name })
	return r, nil
}

// Load reads coverage.json and cases.jsonl from a crate folder.
func Load(crateDir string) (Report, error) { return load(crateDir) }

// JSON encodes a report as stable pretty JSON.
func (r Report) JSON() ([]byte, error) { return json.MarshalIndent(r, "", "  ") }
