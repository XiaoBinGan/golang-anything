// Package next suggests the next migration step for a crate from its recorded evidence.
package next

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// Suggestion is the next command candidate and the reasons it was chosen.
type Suggestion struct {
	Command string   `json:"command"`
	Reasons []string `json:"reasons"`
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
		return Suggestion{Command: fmt.Sprintf("record --unit %s %s", m.Unit, crateDir), Reasons: []string{"no cases.jsonl yet"}}, nil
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
		return Suggestion{Command: fmt.Sprintf("record --unit %s %s", m.Unit, crateDir), Reasons: []string{"cases.jsonl is empty"}}, nil
	}
	if len(missing) > 0 {
		return Suggestion{Command: fmt.Sprintf("record --unit %s %s", m.Unit, crateDir), Reasons: []string{"exports with no recorded case: " + join(missing)}}, nil
	}
	var cov struct {
		Measured bool    `json:"measured"`
		Percent  float64 `json:"percent"`
	}
	if raw, err := os.ReadFile(filepath.Join(crateDir, "coverage.json")); err == nil && json.Unmarshal(raw, &cov) == nil && cov.Measured && cov.Percent < 100 {
		return Suggestion{Command: "record", Reasons: []string{fmt.Sprintf("original coverage is %.1f%%; add real inputs if needed", cov.Percent)}}, nil
	}
	return Suggestion{Command: fmt.Sprintf("gate %s", crateDir), Reasons: []string{"all non-blocked exports have recorded cases"}}, nil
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
