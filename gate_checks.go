package main

import (
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

// acceptedDiffReview is the bounded Go port of upstream gate.rs's accepted-diffs check. Each
// entry in known-diffs.json turns one recorded case that differs into a match, so the entries are
// decisions a person must be able to name.
type acceptedDiffReview struct {
	Entries      int
	Accepted     int
	Total        int
	Named        int
	Passed       bool
	Detail       string
	OwnerOptions string
}

// checkAcceptedDiffs applies the share rule upstream uses: more than a tenth of the recorded
// cases may not be accepted as known differences unless the owner names that many entries with
// --accept-known-diffs. Unlike upstream's reviewed_diffs_check, this Go gate has no tests baseline
// with known-difference identities, so entries newly added since the last passing gate are not
// detected here. A crate with no entries has nothing to review and gets no check.
func checkAcceptedDiffs(crateDir string, entries, accepted, total, named int) *acceptedDiffReview {
	if entries <= 0 {
		return nil
	}
	if accepted < 0 {
		accepted = 0
	}
	if total < 0 {
		total = 0
	}
	kind := "known differences"
	if accepted == 1 {
		kind = "a known difference"
	}
	entryWord := "entries"
	if entries == 1 {
		entryWord = "entry"
	}
	detail := fmt.Sprintf(
		"%d of %d cases accepted as %s, %d %s in known-diffs.json",
		accepted, total, kind, entries, entryWord,
	)
	if named > 0 {
		detail += fmt.Sprintf("; %d named by --accept-known-diffs", named)
	}
	review := &acceptedDiffReview{
		Entries:  entries,
		Accepted: accepted,
		Total:    total,
		Named:    named,
		Passed:   true,
		Detail:   detail,
	}
	if accepted > total/10 && accepted > named {
		denominator := total
		if denominator < 1 {
			denominator = 1
		}
		percent := accepted * 100 / denominator
		review.Passed = false
		review.Detail = fmt.Sprintf(
			"%d of %d recorded cases (%d%%) are accepted as known differences, more than a tenth: that is a different port, not an intended change",
			accepted, total, percent,
		)
		review.OwnerOptions = fmt.Sprintf(
			"read them, and if they are meant, run `golang-anything gate %s --accept-known-diffs %d`",
			app.CLIPath(crateDir), accepted,
		)
	}
	return review
}

// failureLine renders the check the way a failed gate reports it: the finding, then the one
// command that lets the owner make the decision explicit.
func (r *acceptedDiffReview) failureLine() string {
	if r == nil || r.Passed {
		return ""
	}
	line := r.Detail
	if r.OwnerOptions != "" {
		line += "; " + r.OwnerOptions
	}
	return strings.TrimSpace(line)
}
