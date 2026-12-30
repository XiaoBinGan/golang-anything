// Package worthit turns a profile report into a simple port-worth-it recommendation.
package worthit

import (
	"encoding/json"
	"fmt"

	"github.com/XiaoBinGan/golang-anything/internal/profile"
)

// Result is the worth-it recommendation.
type Result struct {
	Repo    string        `json:"repo"`
	Target  float64       `json:"target"`
	Hottest *profile.Hot  `json:"hottest,omitempty"`
	Verdict string        `json:"verdict"`
	Reasons []string      `json:"reasons,omitempty"`
	Hot     []profile.Hot `json:"hot,omitempty"`
}

// Choose picks the hottest portable unit from a profile report. It reports "candidate" when such a
// unit exists, otherwise "skip" with the reason.
func Choose(repo string, rep profile.Report, target float64) Result {
	r := Result{Repo: repo, Target: target, Hot: rep.Hot}
	for i := range rep.Hot {
		h := rep.Hot[i]
		if h.Unit == "" || !h.Portable || h.PortableReason != "" {
			continue
		}
		r.Hottest = &h
		r.Verdict = "candidate"
		r.Reasons = append(r.Reasons, fmt.Sprintf("hottest portable unit %s has %.1f%% of samples", h.Unit, h.Share))
		if h.Share < 5 {
			r.Reasons = append(r.Reasons, "hot share is below 5%; measure a longer workload before committing")
		}
		if target > 1 {
			r.Reasons = append(r.Reasons, fmt.Sprintf("speedup target %.2fx; measure bench before/after before deciding", target))
		}
		return r
	}
	r.Verdict = "skip"
	r.Reasons = append(r.Reasons, "no portable hot unit in the profile")
	return r
}

// JSON renders a result as stable pretty JSON.
func (r Result) JSON() ([]byte, error) { return json.MarshalIndent(r, "", "  ") }
