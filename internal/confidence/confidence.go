// Package confidence summarizes the evidence currently recorded for a crate.
package confidence

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/coverage"
)

// Report is the confidence evidence summary.
type Report struct {
	Exports          int      `json:"exports"`
	ExportsWithCases int      `json:"exports_with_cases"`
	Cases            int      `json:"cases"`
	Errors           int      `json:"errors"`
	CoverageMeasured bool     `json:"coverage_measured"`
	CoveragePercent  float64  `json:"coverage_percent"`
	Notes            []string `json:"notes,omitempty"`
}

// Check reads the crate evidence and returns a report.
func Check(crateDir string) (Report, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return Report{}, err
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return Report{}, fmt.Errorf("manifest: %w", err)
	}
	list, err := cases.Read(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return Report{}, err
	}
	byFn := map[string]int{}
	errors := 0
	for _, c := range list {
		byFn[c.Fn]++
		if c.Err != "" || c.Panic != "" {
			errors++
		}
	}
	r := Report{Cases: len(list), Errors: errors}
	var missing []string
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		r.Exports++
		if byFn[e.Name] > 0 {
			r.ExportsWithCases++
		} else {
			missing = append(missing, e.Name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		r.Notes = append(r.Notes, "exports with no recorded case: "+join(missing))
	}
	if raw, err := os.ReadFile(filepath.Join(crateDir, "coverage.json")); err == nil {
		var cov coverage.Line
		if err := json.Unmarshal(raw, &cov); err != nil {
			return Report{}, fmt.Errorf("coverage.json: %w", err)
		}
		if err := coverage.Validate(cov); err != nil {
			return Report{}, fmt.Errorf("coverage.json: %w", err)
		}
		r.CoverageMeasured = cov.Measured
		r.CoveragePercent = cov.Percent
	} else if !os.IsNotExist(err) {
		return Report{}, err
	}
	if !r.CoverageMeasured {
		r.Notes = append(r.Notes, "original line coverage is not measured")
	}
	return r, nil
}

func join(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

// JSON renders the report as stable pretty JSON.
func (r Report) JSON() ([]byte, error) { return json.MarshalIndent(r, "", "  ") }
