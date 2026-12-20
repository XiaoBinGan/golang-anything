package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// CompareRow is one function's before/after measurement.
type CompareRow struct {
	Name             string  `json:"name"`
	BeforePortNS     float64 `json:"before_port_ns,omitempty"`
	AfterPortNS      float64 `json:"after_port_ns,omitempty"`
	BeforeOriginalNS float64 `json:"before_original_ns,omitempty"`
	AfterOriginalNS  float64 `json:"after_original_ns,omitempty"`
	BeforeSpeedup    float64 `json:"before_speedup"`
	AfterSpeedup     float64 `json:"after_speedup"`
}

// Comparison is the bench --compare report.
type Comparison struct {
	Rows []CompareRow `json:"rows"`
}

// Compare joins two saved bench JSON results by function name.
func CompareFiles(beforePath, afterPath string) (Comparison, error) {
	load := func(path string) (Result, error) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return Result{}, err
		}
		var r Result
		if err := json.Unmarshal(raw, &r); err != nil {
			return Result{}, fmt.Errorf("%s: %w", path, err)
		}
		return r, nil
	}
	a, err := load(beforePath)
	if err != nil {
		return Comparison{}, err
	}
	b, err := load(afterPath)
	if err != nil {
		return Comparison{}, err
	}
	am, bm := map[string]Row{}, map[string]Row{}
	for _, r := range a.Rows {
		am[r.Name] = r
	}
	for _, r := range b.Rows {
		bm[r.Name] = r
	}
	names := map[string]bool{}
	for n := range am {
		names[n] = true
	}
	for n := range bm {
		names[n] = true
	}
	var sorted []string
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	var out Comparison
	for _, n := range sorted {
		x, y := am[n], bm[n]
		out.Rows = append(out.Rows, CompareRow{Name: n, BeforePortNS: x.PortNS, AfterPortNS: y.PortNS,
			BeforeOriginalNS: x.OriginalNS, AfterOriginalNS: y.OriginalNS, BeforeSpeedup: x.Speedup, AfterSpeedup: y.Speedup})
	}
	return out, nil
}

// JSON renders a comparison.
func (c Comparison) JSON() ([]byte, error) { return json.MarshalIndent(c, "", "  ") }
