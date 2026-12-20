// Package coverage reports the recorded original-line coverage and per-function case counts for a crate.
package coverage

import (
	"encoding/json"
	"fmt"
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
}

func load(crateDir string) (Report, error) {
	var r Report
	raw, err := os.ReadFile(filepath.Join(crateDir, "coverage.json"))
	if err == nil {
		if err := json.Unmarshal(raw, &r.Lines); err != nil {
			return r, fmt.Errorf("coverage.json: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return r, err
	}
	list, err := cases.Read(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return r, err
	}
	counts := map[string]int{}
	for _, c := range list {
		counts[c.Fn]++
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
