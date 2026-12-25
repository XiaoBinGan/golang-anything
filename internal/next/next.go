// Package next suggests the next migration step for a crate from its recorded evidence.
package next

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/confidence"
	"github.com/XiaoBinGan/golang-anything/internal/coverage"
)

// Suggestion is the next command candidate and the reasons it was chosen. Code and ReviewRequired
// are additive: earlier callers continue to read Command and Reasons.
type Suggestion struct {
	Code           string   `json:"code,omitempty"`
	Command        string   `json:"command"`
	Reasons        []string `json:"reasons"`
	ReviewRequired bool     `json:"review_required,omitempty"`
}

// Suggest reads a crate's manifest, cases and optional coverage and returns a conservative next step.
func Suggest(crateDir string) (Suggestion, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return Suggestion{}, err
	}
	var m struct {
		Unit    string `json:"unit"`
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return Suggestion{}, fmt.Errorf("manifest: %w", err)
	}
	list, err := cases.Read(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return recordSuggestion(m.Unit, crateDir, "no cases.jsonl yet"), nil
	}
	seen := map[string]int{}
	for _, c := range list {
		seen[c.Fn]++
	}
	var missing []string
	for _, e := range m.Exports {
		if e.Blocked == "" && seen[e.Name] == 0 {
			missing = append(missing, e.Name)
		}
	}
	sort.Strings(missing)
	if len(list) == 0 {
		return recordSuggestion(m.Unit, crateDir, "cases.jsonl is empty"), nil
	}
	if len(missing) > 0 {
		return recordSuggestion(m.Unit, crateDir, "exports with no recorded case: "+join(missing)), nil
	}
	var cov struct {
		Measured bool    `json:"measured"`
		Percent  float64 `json:"percent"`
	}
	if raw, err := os.ReadFile(filepath.Join(crateDir, "coverage.json")); err == nil && json.Unmarshal(raw, &cov) == nil && cov.Measured && cov.Percent < 100 {
		return Suggestion{Code: "expand_coverage", Command: "record", Reasons: []string{fmt.Sprintf("original coverage is %.1f%%; add real inputs if needed", cov.Percent)}}, nil
	}
	if s, ok := evidenceSuggestion(crateDir); ok {
		return s, nil
	}
	return Suggestion{Code: "gate", Command: fmt.Sprintf("gate %s", crateDir), Reasons: []string{"all non-blocked exports have recorded cases"}}, nil
}

// SuggestWithIntervals is Suggest followed by an input audit using the selected intervals. An
// interval is only added to the suggested coverage command after the gate evidence is current and
// the audit finds a gap worth reviewing.
func SuggestWithIntervals(crateDir string, specs []string) (Suggestion, error) {
	s, err := Suggest(crateDir)
	if err != nil || len(specs) == 0 {
		return s, err
	}
	// A missing or incomplete recording has a more fundamental next step than an interval
	// audit. Only override an evidence-backed gate/mutation suggestion.
	if s.Code != "gate" && s.Code != "mutate" {
		return s, nil
	}
	parsed := make([]coverage.Interval, 0, len(specs))
	for _, spec := range specs {
		iv, err := coverage.ParseInterval(spec)
		if err != nil {
			return Suggestion{}, err
		}
		parsed = append(parsed, iv)
	}
	audit, ok, err := coverage.AuditIfRecorded(crateDir, parsed)
	if err != nil {
		return Suggestion{}, err
	}
	if !ok || !auditNeedsReview(audit) {
		return s, nil
	}
	args := []string{"coverage", "--json"}
	for _, spec := range specs {
		args = append(args, "--interval", spec)
	}
	args = append(args, crateDir)
	return Suggestion{Code: "expand_coverage", Command: strings.Join(args, " "),
		Reasons: []string{auditReason(audit)}, ReviewRequired: true}, nil
}

func recordSuggestion(unit, crateDir, reason string) Suggestion {
	if unit == "" {
		unit = "."
	}
	return Suggestion{Code: "record", Command: fmt.Sprintf("record --unit %s %s", unit, crateDir), Reasons: []string{reason}}
}

func evidenceSuggestion(crateDir string) (Suggestion, bool) {
	r, err := confidence.Check(crateDir)
	if err != nil {
		return Suggestion{}, false
	}
	if r.Replay.Status == confidence.Current && r.Replay.Data != nil &&
		(r.Replay.Data.Failed > 0 || r.Replay.Data.MissingExports > 0) {
		return Suggestion{Code: "fix_replay", Command: fmt.Sprintf("diff %s", crateDir), ReviewRequired: true,
			Reasons: []string{fmt.Sprintf("%d recorded cases failed and %d exports are missing from the port", r.Replay.Data.Failed, r.Replay.Data.MissingExports)}}, true
	}
	g := r.Gate
	if g.Status != confidence.Current || g.Data == nil {
		return Suggestion{}, false
	}
	if !g.Data.Passed {
		if h := g.Data.HeldOut; h != nil && contains(g.Data.Failed, "held-out") && h.Requested > 0 {
			return Suggestion{Code: "reproduce_held_out", ReviewRequired: true,
				Command: fmt.Sprintf("gate --held-out-seed %d --held-out-cases %d --json %s", h.Seed, h.Requested, crateDir),
				Reasons: []string{"the saved gate failed its fresh-input check; reproduce the same seed and input budget"}}, true
		}
		failed := append([]string(nil), g.Data.Failed...)
		sort.Strings(failed)
		return Suggestion{Code: "fix_gate", Command: fmt.Sprintf("gate --json %s", crateDir), ReviewRequired: true,
			Reasons: []string{"the saved gate failed: " + join(failed)}}, true
	}
	if h := g.Data.HeldOut; h == nil || h.Compared() == 0 {
		return Suggestion{Code: "held_out_missing", Command: fmt.Sprintf("gate --json %s", crateDir), ReviewRequired: true,
			Reasons: []string{"the saved gate has no fresh held-out comparisons; run it with held-out inputs enabled"}}, true
	}
	m := r.Mutation
	if m.Status == confidence.Current && m.Data != nil &&
		(m.Data.Surviving > 0 || m.Data.Invalid > 0 || m.Data.Inconclusive > 0) {
		return Suggestion{Code: "review_mutants", Command: fmt.Sprintf("mutate --json %s", crateDir), ReviewRequired: true,
			Reasons: []string{fmt.Sprintf("mutation trials: %d detected, %d surviving, %d invalid, %d inconclusive", m.Data.Detected, m.Data.Surviving, m.Data.Invalid, m.Data.Inconclusive)}}, true
	}
	if audit, ok, err := coverage.AuditIfRecorded(crateDir, nil); err == nil && ok && auditNeedsReview(audit) {
		return Suggestion{Code: "expand_coverage", Command: fmt.Sprintf("coverage --json %s", crateDir), ReviewRequired: true,
			Reasons: []string{auditReason(audit)}}, true
	}
	if m.Status == confidence.Absent || m.Status == confidence.Stale || m.Status == confidence.Invalid {
		if _, err := os.Stat(filepath.Join(crateDir, "port.go")); err == nil {
			why := "the saved gate passed; test whether the recording catches deliberate changes in the port"
			if m.Status != confidence.Absent {
				why = "the saved mutation result is " + string(m.Status) + "; run it against this port and input set again"
			}
			return Suggestion{Code: "mutate", Command: fmt.Sprintf("mutate --json %s", crateDir), ReviewRequired: m.Status != confidence.Absent,
				Reasons: []string{why}}, true
		}
	}
	return Suggestion{}, false
}

func auditNeedsReview(a coverage.AuditReport) bool {
	if a.UnrecognizedCases > 0 || a.DistinctCountsCapped {
		return true
	}
	for _, f := range a.Findings {
		if f.Severity == "warning" || f.Code == "thin_interior" || f.Code == "thin_joint" {
			return true
		}
	}
	return false
}

func auditReason(a coverage.AuditReport) string {
	warnings := 0
	for _, f := range a.Findings {
		if f.Severity == "warning" {
			warnings++
		}
	}
	if a.UnrecognizedCases > 0 {
		return fmt.Sprintf("%d cases name exports outside the manifest", a.UnrecognizedCases)
	}
	if a.DistinctCountsCapped {
		return "input diversity counts reached their limit and are lower bounds"
	}
	return fmt.Sprintf("input audit reported %d warnings and %d findings", warnings, len(a.Findings))
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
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

// JSON renders a suggestion.
func (s Suggestion) JSON() ([]byte, error) { return json.MarshalIndent(s, "", "  ") }
