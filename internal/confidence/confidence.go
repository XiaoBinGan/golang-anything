// Package confidence summarizes the recorded evidence currently held for a crate.
package confidence

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/coverage"
	"github.com/XiaoBinGan/golang-anything/internal/evidence"
)

// Report is the confidence evidence summary. The original export/case/coverage fields remain
// unchanged; recording, replay, gate and mutation add the evidence chain behind them.
type Report struct {
	Exports          int      `json:"exports"`
	ExportsWithCases int      `json:"exports_with_cases"`
	Cases            int      `json:"cases"`
	Errors           int      `json:"errors"`
	CoverageMeasured bool     `json:"coverage_measured"`
	CoveragePercent  float64  `json:"coverage_percent"`
	Notes            []string `json:"notes,omitempty"`

	Functions  int                        `json:"functions,omitempty"`
	Classes    int                        `json:"classes,omitempty"`
	Recording  string                     `json:"recording,omitempty"`
	Assessment string                     `json:"assessment,omitempty"`
	Replay     Evidence[ReplayEvidence]   `json:"replay"`
	Gate       Evidence[GateEvidence]     `json:"gate"`
	Mutation   Evidence[MutationEvidence] `json:"mutation"`
}

type confidenceManifest struct {
	Root           string   `json:"root"`
	Unit           string   `json:"unit"`
	Language       string   `json:"language"`
	Kind           string   `json:"kind"`
	Files          []string `json:"files"`
	FloatTolerance *float64 `json:"float_tolerance"`
	IgnoreKeyOrder bool     `json:"ignore_key_order"`
	Messages       bool     `json:"messages"`
	NoMessages     bool     `json:"no_messages"`
	Exports        []struct {
		Name    string `json:"name"`
		Blocked string `json:"blocked"`
	} `json:"exports"`
	Classes []struct {
		Name string `json:"name"`
	} `json:"classes"`
}

func (m confidenceManifest) ExportedNames() []string {
	out := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked == "" {
			out = append(out, e.Name)
		}
	}
	return out
}

func (m confidenceManifest) ClassNames() []string {
	out := make([]string, 0, len(m.Classes))
	for _, c := range m.Classes {
		out = append(out, c.Name)
	}
	return out
}

// Check reads the crate evidence and returns a report.
func Check(crateDir string) (Report, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return Report{}, err
	}
	var m confidenceManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Report{}, fmt.Errorf("manifest: %w", err)
	}
	list, err := cases.ReadRecorded(crateDir)
	if err != nil {
		return Report{}, err
	}
	byFn := map[string]int{}
	errors := 0
	for _, c := range list {
		row := map[string]any(c)
		if fn, ok := row["fn"].(string); ok {
			byFn[fn]++
		}
		if recordedError(row) {
			errors++
		}
	}
	r := Report{Cases: len(list), Errors: errors, Functions: len(m.Exports), Classes: len(m.Classes)}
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
	if rawCov, err := os.ReadFile(filepath.Join(crateDir, "coverage.json")); err == nil {
		var cov coverage.Line
		if err := json.Unmarshal(rawCov, &cov); err != nil {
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

	recordingWhy := ""
	r.Recording, recordingWhy = recordingStatus(crateDir, m)
	if recordingWhy != "" {
		r.Notes = append(r.Notes, "recording: "+recordingWhy)
	}
	currentPort := evidence.PortVersion(crateDir)
	currentInput := inputID(crateDir)
	r.Replay = readReplay(crateDir, currentPort, currentInput, len(list))
	r.Gate = readGate(crateDir, currentPort, currentInput, len(list))
	r.Mutation = readMutation(crateDir, currentPort, currentInput, len(list))
	r.Assessment = assess(r, len(missing))
	return r, nil
}

func recordedError(row map[string]any) bool {
	if _, ok := row["error"]; ok {
		return true
	}
	if _, ok := row["panic"]; ok {
		return true
	}
	if results, ok := row["results"].([]any); ok {
		for _, raw := range results {
			result, _ := raw.(map[string]any)
			if _, ok := result["error"]; ok {
				return true
			}
			if _, ok := result["panic"]; ok {
				return true
			}
		}
	}
	return false
}

func assess(r Report, missing int) string {
	switch r.Recording {
	case "missing":
		return "incomplete"
	case "unverified":
		return "blocked"
	}
	if missing > 0 {
		return "incomplete"
	}
	if r.Replay.Status == Current && r.Replay.Data != nil && (r.Replay.Data.Failed > 0 || r.Replay.Data.MissingExports > 0) {
		return "blocked"
	}
	if r.Gate.Status == Current && r.Gate.Data != nil && !r.Gate.Data.Passed {
		return "blocked"
	}
	if r.Replay.Status != Current || r.Gate.Status != Current {
		return "incomplete"
	}
	if r.Mutation.Status == Current && r.Mutation.Data != nil &&
		(r.Mutation.Data.Surviving > 0 || r.Mutation.Data.Invalid > 0 || r.Mutation.Data.Inconclusive > 0) {
		return "review"
	}
	if r.Replay.Data != nil && (r.Replay.Data.Accepted > 0 || r.Replay.Data.KnownFailing > 0) {
		return "review"
	}
	if r.Gate.Data != nil {
		if r.Gate.Data.HeldOut == nil || r.Gate.Data.HeldOut.Compared() == 0 || r.Gate.Data.HeldOut.Accepted > 0 {
			return "review"
		}
	}
	return "checked"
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
