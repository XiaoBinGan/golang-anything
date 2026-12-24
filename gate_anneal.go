package main

import (
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/anneal"
)

// gateAnnealReview is the gate line for an Anneal result or for a setting that cannot be
// checked. The core lives in internal/anneal; this wrapper keeps the gate's historical
// checkGateAnneal API and maps the core's check onto the audit fields.
type gateAnnealReview struct {
	Passed       bool
	Skipped      bool
	Detail       string
	Fix          string
	OwnerOptions string
	Reason       string
	Outcome      anneal.ClaimOutcome
	Proof        *anneal.Proof
	Claims       []anneal.Claim
}

func (r *gateAnnealReview) failureLine() string {
	if r == nil {
		return ""
	}
	line := r.Detail
	if r.Fix != "" {
		line += "; " + r.Fix
	}
	return strings.TrimSpace(line)
}

// checkGateAnneal is the gate's integration of upstream anneal::check. The mode comes from
// gate-settings.json (missing file and missing key use upstream's default, report). Unsafe uses
// are counted in the Go port's own sources: only uses with a preceding // SAFETY: comment are
// passed as kept, as upstream's crate_unsafe does for Rust. A report-mode skipped result is a
// note; require mode turns every skipped result into a failed check. loadGateSettings has
// already rejected other modes.
func checkGateAnneal(crateDir string) (note string, review *gateAnnealReview) {
	settings, err := loadGateSettings(crateDir)
	if err != nil {
		return "", &gateAnnealReview{
			Detail: err.Error(),
			Fix:    fmt.Sprintf("fix %s in the crate folder", gateSettingsFile),
		}
	}
	mode := anneal.ModeReport
	if settings != nil {
		mode, err = anneal.ParseMode(settings.Anneal)
		if err != nil {
			return "", &gateAnnealReview{
				Detail: err.Error(),
				Fix:    fmt.Sprintf("fix %s in the crate folder", gateSettingsFile),
			}
		}
	}
	if mode == anneal.ModeOff {
		return "", nil
	}
	allowedUnsafe, _ := anneal.CountUnsafe(crateDir)
	var notes []string
	check := anneal.Check(crateDir, allowedUnsafe, mode, &notes)
	note = strings.Join(notes, "\n")
	if check != nil {
		review = &gateAnnealReview{
			Passed:       check.Passed,
			Skipped:      check.Skipped,
			Detail:       check.Detail,
			Fix:          check.Fix,
			OwnerOptions: check.OwnerOptions,
			Reason:       check.Reason,
			Outcome:      check.Outcome,
			Proof:        check.Proof,
			Claims:       append([]anneal.Claim(nil), check.Claims...),
		}
	}
	return note, review
}
