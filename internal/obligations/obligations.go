// Package obligations lists the source-level exports and basic obligations found in a repository.
package obligations

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// Unit is one unit's public exports.
type Unit struct {
	ID       string   `json:"unit"`
	Exports  []string `json:"exports"`
	Blocked  []string `json:"blocked,omitempty"`
	Language string   `json:"language,omitempty"`
}

// Report is the obligations inventory.
type Report struct {
	Repo    string `json:"repo"`
	Units   []Unit `json:"units"`
	Exports int    `json:"exports"`
}

// List reads the repository plan and returns its source exports.
func List(repo string) (Report, error) {
	plan, err := analyze.Run(repo)
	if err != nil {
		return Report{}, err
	}
	r := Report{Repo: repo}
	for _, u := range plan.Units {
		out := Unit{ID: u.ID, Language: plan.Language}
		for _, e := range u.Exports {
			if e.Blocked != "" {
				out.Blocked = append(out.Blocked, e.Name)
				continue
			}
			out.Exports = append(out.Exports, e.Name)
			r.Exports++
		}
		if len(out.Exports) > 0 || len(out.Blocked) > 0 {
			r.Units = append(r.Units, out)
		}
	}
	return r, nil
}

// JSON renders a report as stable pretty JSON.
func (r Report) JSON() ([]byte, error) { return json.MarshalIndent(r, "", "  ") }

// Text renders a short human list.
func (r Report) Text() string {
	out := fmt.Sprintf("obligations for %s: %d exports in %d units\n", r.Repo, r.Exports, len(r.Units))
	for _, u := range r.Units {
		out += fmt.Sprintf("  %s: %v\n", u.ID, u.Exports)
		if len(u.Blocked) > 0 {
			out += fmt.Sprintf("    blocked: %v\n", u.Blocked)
		}
	}
	return out
}

// WriteFile writes the JSON report to path.
func (r Report) WriteFile(path string) error {
	raw, err := r.JSON()
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}
