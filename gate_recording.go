package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// countRecordedCases is the Go counterpart of upstream gate.rs's recorded_cases and source_cases.
// recorded counts every non-empty line, as the tests baseline does; source counts the lines a
// record wrote from the source's constants or declared domains, marked by `from.source`.
// Go's recorder does not emit that marker yet, so Go recordings have no source cases to lose;
// reading it keeps the shrink rule faithful for a cases.jsonl written by a compatible recorder.
func countRecordedCases(crateDir string) (recorded, source int, ok bool) {
	f, err := os.Open(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	// The same limit cases.Read accepts for one case.
	scanner.Buffer(make([]byte, 0, 64*1024), 64<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		recorded++
		if isSourceCase(line) {
			source++
		}
	}
	return recorded, source, true
}

// isSourceCase matches upstream's inputs::BOUNDARY, inputs::DOMAIN and reach::SEARCH. A line that
// does not decode as JSON contributes to the recorded count but not to the source count, as
// upstream's filter_map(parse_deep) does.
func isSourceCase(line []byte) bool {
	var c struct {
		From struct {
			Source string `json:"source"`
		} `json:"from"`
	}
	if json.Unmarshal(line, &c) != nil {
		return false
	}
	switch c.From.Source {
	case "boundary", "domain", "search":
		return true
	}
	return false
}

// recordingShrinkReview is the Go port of upstream gate.rs's recording_shrink_outcome. Only the
// total count and the lost-source-cases exception are ported: Go's recorder writes and verifies
// a fingerprint rather than upstream's verification object, and it has no minimization record.
type recordingShrinkReview struct {
	Before       int
	Now          int
	SourceBefore int
	SourceNow    int
	Passed       bool
	Note         string
	Detail       string
	OwnerOptions string
}

// lostOnlySourceCases reports whether the recording lost cases only from the source's constants
// or declared domains: the number of other cases did not fall. Either source count missing means
// the exception is unavailable, as upstream's (Some, Some) match requires.
func lostOnlySourceCases(before *knownDiffBaseline, now, source int) bool {
	if before == nil || before.RecordedCases == nil || before.SourceCases == nil {
		return false
	}
	lost := *before.RecordedCases - *before.SourceCases
	remaining := now - source
	if lost < 0 {
		lost = 0
	}
	if remaining < 0 {
		remaining = 0
	}
	return remaining >= lost
}

// checkRecordingShrink fails a gate whose recording now holds fewer cases than the last passing
// gate. Fewer cases make the port easier to pass, so only a reviewed acceptance or losing nothing
// but source-derived cases lets it through. A baseline without counts has nothing to compare and
// does not fail; a passing gate then saves the counts.
func checkRecordingShrink(crateDir string, before *knownDiffBaseline, accepted bool) *recordingShrinkReview {
	return checkRecordingShrinkWithVerified(crateDir, before, accepted, nil)
}

// checkRecordingShrinkWithVerified is the modern-recording form. verification supplies the case
// count already checked for tampering and, when the recording was minimized with a receipt that
// names its current hash, lets that reviewed minimization stand in place of an unexplained
// shrink. A nil verification keeps the older Go metadata path and its exact checks.
func checkRecordingShrinkWithVerified(
	crateDir string,
	before *knownDiffBaseline,
	accepted bool,
	verification *recording.Verification,
) *recordingShrinkReview {
	now, source, ok := countRecordedCases(crateDir)
	if verification != nil {
		now = verification.Cases
		ok = true
	}
	if !ok || before == nil || before.RecordedCases == nil {
		return nil
	}
	old := *before.RecordedCases
	if now >= old {
		return nil
	}
	review := &recordingShrinkReview{Before: old, Now: now, Passed: true}
	if before.SourceCases != nil {
		review.SourceBefore = *before.SourceCases
	}
	review.SourceNow = source
	message := fmt.Sprintf("the recording has %d cases, %d at the last passing gate", now, old)
	if accepted {
		review.Note = message + ": accepted with --accept-smaller-recording"
		return review
	}
	if verification != nil {
		if minimized, ok := verification.MinimizedFrom(old); ok {
			review.Note = fmt.Sprintf("%s: accepted as minimized (%d dropped)", message, minimized.Dropped)
			return review
		}
	}
	if lostOnlySourceCases(before, now, source) {
		review.Note = message + ": it has fewer inputs made from the constants of the source, and no fewer others"
		return review
	}
	review.Passed = false
	review.Detail = fmt.Sprintf(
		"the recording shrank: %d cases at the last passing gate, %d now. A port passes more easily against fewer cases",
		old, now,
	)
	review.OwnerOptions = fmt.Sprintf(
		"if the original really lost behavior, run `golang-anything gate %s --accept-smaller-recording`",
		app.CLIPath(crateDir),
	)
	return review
}

// failureLine renders the shrink check the way the other gate reviews do.
func (r *recordingShrinkReview) failureLine() string {
	if r == nil || r.Passed {
		return ""
	}
	line := r.Detail
	if r.OwnerOptions != "" {
		line = strings.TrimSpace(line + "; " + r.OwnerOptions)
	}
	return line
}
