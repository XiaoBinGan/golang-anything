package main

import (
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

// enableGuardCases applies the switch-on rule for cases accepted through known differences.
// This is the Go port of upstream enable::guard_cases, scoped to the diff evidence the Go
// architecture computes; --force records the overridden check in the notes and audit entry.
func enableGuardCases(crateDir string, out diff.Outcome, force bool, notes *[]string) error {
	if out.Accepted <= 0 {
		return nil
	}
	ids, err := loadKnownDiffIDs(crateDir)
	if err != nil {
		return err
	}
	review := checkAcceptedDiffs(crateDir, ids, out.Accepted, out.Cases, 0)
	if review == nil {
		return nil
	}
	if !review.Passed {
		problem := review.failureLine()
		if problem == "" {
			problem = review.Detail
		}
		if !force {
			return fmt.Errorf("not switching on: %s", problem)
		}
		*notes = append(*notes, "FORCED past a failing check: "+enableFirstLine(problem))
		return nil
	}
	kind := "known differences"
	if out.Accepted == 1 {
		kind = "a known difference"
	}
	*notes = append(*notes, fmt.Sprintf("%d of %d cases accepted as %s (known-diffs.jsonl)",
		out.Accepted, out.Cases, kind))
	return nil
}

func enableFirstLine(text string) string {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return text[:i]
	}
	return text
}
