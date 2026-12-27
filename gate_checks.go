package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// knownDiffBaselineFile holds the parts of upstream's tests baseline needed to review accepted
// differences and known failures by identity. It lives beside this Go port's other per-crate state.
const knownDiffBaselineFile = ".golang-anything/tests.json"

// knownDiffBaseline holds the parts of upstream's tests baseline this port has reached: the
// known-difference and known-failure identities, and the Go test counts that detect weakened
// tests. Pointer fields distinguish an older baseline that did not keep a value from one that
// reviewed or counted zero.
type knownDiffBaseline struct {
	KnownDiffs         *int      `json:"known_diffs,omitempty"`
	KnownDiffIDs       *[]string `json:"known_diff_ids,omitempty"`
	KnownDiffsAccepted *int      `json:"known_diffs_accepted,omitempty"`
	// DroppedAccepted is the --accept-dropped count the passing gate reviewed, so later trust
	// checks can tell that the owner accepted inputs record could not store.
	DroppedAccepted *uint64   `json:"dropped_accepted,omitempty"`
	KnownFailures   *[]string `json:"known_failures,omitempty"`
	Tests           *int      `json:"tests,omitempty"`
	Asserts         *int      `json:"asserts,omitempty"`
	Ignored         *int      `json:"ignored,omitempty"`
	PanicRecoveries *int      `json:"panic_recoveries,omitempty"`
	// RecordedCases and SourceCases let the next gate notice a recording that shrank. SourceCases
	// is kept even when zero so the lost-only-source-cases exception can be decided later.
	RecordedCases *int `json:"recorded_cases,omitempty"`
	SourceCases   *int `json:"source_cases,omitempty"`
}

// knownDiffID is the digest of the permission an accepted difference grants: the function and
// arguments, and nothing else. Reordering entries or editing the reason leaves it unchanged;
// changing a call produces a new identity even when the list length stays the same.
func knownDiffID(d knownDiff) string {
	permission, _ := json.Marshal([]any{d.Fn, d.Args})
	sum := sha256.Sum256(permission)
	return hex.EncodeToString(sum[:])
}

// loadKnownDiffIDs reads the identities of the calls currently accepted in known-diffs.json and
// known-diffs.jsonl. Both forms grant the same permission, so a review baseline must name both:
// adding an entry in the other file must not inherit an earlier passing gate.
func loadKnownDiffIDs(crateDir string) ([]string, error) {
	entries, err := loadKnownDiffEntries(crateDir)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, d := range entries {
		ids = append(ids, knownDiffID(d))
	}
	jsonl, err := loadKnownDiffJSONLIDs(crateDir)
	if err != nil {
		return nil, err
	}
	ids = append(ids, jsonl...)
	sort.Strings(ids)
	return ids, nil
}

// loadKnownDiffJSONLIDs hashes what a known-diffs.jsonl entry permits: the function, arguments,
// listed result and when-class, without its reason. It is upstream's permission_ids digest.
func loadKnownDiffJSONLIDs(crateDir string) ([]string, error) {
	entries, err := recording.KnownDiffs(crateDir)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		permission, err := json.Marshal([]any{entry["fn"], entry["args"], entry["actual"], entry["when"]})
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(permission)
		ids = append(ids, hex.EncodeToString(sum[:]))
	}
	sort.Strings(ids)
	return ids, nil
}

// readKnownDiffBaseline follows upstream's tests_baseline: a missing or malformed file is no
// baseline. Every current entry then needs review, so failing closed does not require trusting
// the damaged state.
func readKnownDiffBaseline(crateDir string) *knownDiffBaseline {
	raw, err := os.ReadFile(filepath.Join(crateDir, filepath.FromSlash(knownDiffBaselineFile)))
	if err != nil {
		return nil
	}
	var baseline knownDiffBaseline
	if json.Unmarshal(raw, &baseline) != nil {
		return nil
	}
	return &baseline
}

// knownDiffsAdded counts current identities not matched one-for-one by the baseline. Duplicates
// are retained: adding a second copy of a reviewed entry is still another permission.
func knownDiffsAdded(current []string, baseline *knownDiffBaseline) int {
	if baseline == nil || baseline.KnownDiffIDs == nil {
		return len(current)
	}
	remaining := make(map[string]int, len(*baseline.KnownDiffIDs))
	for _, id := range *baseline.KnownDiffIDs {
		remaining[id]++
	}
	added := 0
	for _, id := range current {
		if remaining[id] > 0 {
			remaining[id]--
		} else {
			added++
		}
	}
	return added
}

// knownFailureIDs reads the identities of the calls currently listed in known-failures.txt.
func knownFailureIDs(crateDir string) ([]string, error) {
	entries, err := knownfailures.Read(crateDir)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID())
	}
	sort.Strings(ids)
	return ids, nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// saveGateBaseline records the identities the passing gate reviewed. It re-reads both lists
// first, as upstream does, so an edit made while the gate ran is not silently banked.
func saveGateBaseline(crateDir string, reviewed, reviewedFailures []string, accepted int) error {
	return saveGateBaselineWithDropped(crateDir, reviewed, reviewedFailures, accepted, nil)
}

// saveGateBaselineWithDropped records the same reviewed identities plus the dropped-input
// acceptance the owner named. A gate run without --accept-dropped clears an earlier count, as
// upstream's write_baseline does.
func saveGateBaselineWithDropped(
	crateDir string, reviewed, reviewedFailures []string, accepted int, acceptedDropped *uint64,
) error {
	current, err := loadKnownDiffIDs(crateDir)
	if err != nil {
		return err
	}
	if !sameStrings(current, reviewed) {
		return fmt.Errorf("known-diffs.json changed while gate was running; review the changes and rerun gate")
	}
	currentFailures, err := knownFailureIDs(crateDir)
	if err != nil {
		return err
	}
	if !sameStrings(currentFailures, reviewedFailures) {
		return fmt.Errorf("known-failures.txt changed while gate was running; review the changes and rerun gate")
	}
	entries := len(current)
	counts := countPortTests(crateDir)
	recorded, source, hasCases := countRecordedCases(crateDir)
	baseline := knownDiffBaseline{
		KnownDiffs:      &entries,
		KnownDiffIDs:    &current,
		KnownFailures:   &currentFailures,
		Tests:           &counts.Tests,
		Asserts:         &counts.Asserts,
		Ignored:         &counts.Ignored,
		PanicRecoveries: &counts.PanicRecoveries,
	}
	if hasCases {
		baseline.RecordedCases = &recorded
		baseline.SourceCases = &source
	}
	if accepted > 0 {
		baseline.KnownDiffsAccepted = &accepted
	}
	if acceptedDropped != nil && *acceptedDropped > 0 {
		value := *acceptedDropped
		baseline.DroppedAccepted = &value
	}
	return state.Write(crateDir, knownDiffBaselineFile, baseline)
}

// saveKnownDiffBaseline saves a baseline for a gate that reviewed no known failures. The gate
// itself calls saveGateBaseline with both reviewed lists.
func saveKnownDiffBaseline(crateDir string, reviewed []string, accepted int) error {
	reviewedFailures, err := knownFailureIDs(crateDir)
	if err != nil {
		return err
	}
	return saveGateBaseline(crateDir, reviewed, reviewedFailures, accepted)
}

// knownFailureReview is the Go port of upstream gate.rs's known-failures review. A case that
// starts failing is a regression, so every entry added since the last passing gate needs an
// explicit count from the owner. Without a baseline every listed entry is new.
type knownFailureReview struct {
	Listed       int
	Added        int
	KnownFailing int
	Total        int
	Named        int
	HasBaseline  bool
	Passed       bool
	Detail       string
	Fix          string
	OwnerOptions string
	Note         string
}

// checkKnownFailures compares the listed known failures with the passing gate's baseline. The
// exact count matters when there is no baseline: an owner naming a different number has not
// reviewed what is there, and upstream fails closed on that case too.
func checkKnownFailures(crateDir string, ids []string, knownFailing, total, named int) *knownFailureReview {
	listed := len(ids)
	if listed == 0 {
		return nil
	}
	if named < 0 {
		named = 0
	}
	if knownFailing < 0 {
		knownFailing = 0
	}
	if total < 0 {
		total = 0
	}
	baseline := readKnownDiffBaseline(crateDir)
	hasBaseline := baseline != nil && baseline.KnownFailures != nil
	added := listed
	if hasBaseline {
		before := make(map[string]int, len(*baseline.KnownFailures))
		for _, id := range *baseline.KnownFailures {
			before[id]++
		}
		added = 0
		for _, id := range ids {
			if before[id] > 0 {
				before[id]--
			} else {
				added++
			}
		}
	}
	addedFails := added > named || (!hasBaseline && named != added)
	review := &knownFailureReview{
		Listed:       listed,
		Added:        added,
		KnownFailing: knownFailing,
		Total:        total,
		Named:        named,
		HasBaseline:  hasBaseline,
		Passed:       !addedFails,
	}
	if review.Passed {
		review.Detail = fmt.Sprintf(
			"%d of %d fail as listed in %s; the list is the work left",
			knownFailing, total, knownfailures.File,
		)
		if added > 0 {
			word := "entries"
			if added == 1 {
				word = "entry"
			}
			if hasBaseline {
				review.Note = fmt.Sprintf(
					"%d %s added to %s: accepted with --accept-known-failures",
					added, word, knownfailures.File,
				)
			} else {
				review.Note = fmt.Sprintf(
					"%d %s in %s accepted without a tests baseline (fresh clone or CI) with --accept-known-failures",
					added, word, knownfailures.File,
				)
			}
		}
		return review
	}
	word := "entries"
	if added == 1 {
		word = "entry"
	}
	if hasBaseline {
		review.Detail = fmt.Sprintf(
			"%d %s added to %s since the last passing gate: a case that fails now and passed before is a regression, not a known failure",
			added, word, knownfailures.File,
		)
	} else {
		review.Detail = fmt.Sprintf(
			"%d %s in %s cannot be compared because there is no tests baseline (as on a fresh clone or CI); every listed failure needs review",
			added, word, knownfailures.File,
		)
	}
	review.Fix = fmt.Sprintf(
		"fix the port so that these cases match, and remove their lines from %s",
		knownfailures.File,
	)
	review.OwnerOptions = fmt.Sprintf(
		"if these cases are meant to fail for now, run `golang-anything gate %s --accept-known-failures %d`",
		app.CLIPath(crateDir), added,
	)
	return review
}

// failureLine renders the check with the one command that lets the owner accept the added
// known failures explicitly.
func (r *knownFailureReview) failureLine() string {
	if r == nil || r.Passed {
		return ""
	}
	line := r.Detail
	if r.Fix != "" {
		line += "; " + r.Fix
	}
	if r.OwnerOptions != "" {
		line += "; " + r.OwnerOptions
	}
	return strings.TrimSpace(line)
}

// acceptedDiffReview is the Go port of upstream gate.rs's accepted-diffs check. Each entry in
// known-diffs.json turns one recorded case that differs into a match, so the entries are
// decisions a person must be able to name.
type acceptedDiffReview struct {
	Entries      int
	Added        int
	Accepted     int
	Total        int
	Named        int
	Passed       bool
	Detail       string
	OwnerOptions string
}

// checkAcceptedDiffs applies both upstream review rules: entries added since the last passing
// gate need review even when their share is small, and more than a tenth of the recorded cases
// needs the owner to name that many entries. A missing baseline makes every entry new.
func checkAcceptedDiffs(crateDir string, ids []string, accepted, total, named int) *acceptedDiffReview {
	entries := len(ids)
	if entries == 0 {
		return nil
	}
	if accepted < 0 {
		accepted = 0
	}
	if total < 0 {
		total = 0
	}
	baseline := readKnownDiffBaseline(crateDir)
	added := knownDiffsAdded(ids, baseline)
	before := 0
	if baseline != nil && added == 0 && baseline.KnownDiffsAccepted != nil {
		before = *baseline.KnownDiffsAccepted
	}
	addedFails := added > named
	shareFails := accepted > total/10 && accepted > max(named, before)
	review := &acceptedDiffReview{
		Entries:  entries,
		Added:    added,
		Accepted: accepted,
		Total:    total,
		Named:    named,
		Passed:   !addedFails && !shareFails,
	}
	if review.Passed {
		kind := "known differences"
		if accepted == 1 {
			kind = "a known difference"
		}
		entryWord := "entries"
		if entries == 1 {
			entryWord = "entry"
		}
		review.Detail = fmt.Sprintf(
			"%d of %d cases accepted as %s, %d %s in known-diffs.json",
			accepted, total, kind, entries, entryWord,
		)
		if named > 0 {
			review.Detail += fmt.Sprintf("; %d named by --accept-known-diffs", named)
		}
		return review
	}
	var problems []string
	if addedFails {
		reason := ""
		if baseline == nil {
			reason = " (there is no baseline, so every entry counts)"
		} else if baseline.KnownDiffIDs == nil {
			reason = " (the old baseline did not identify the entries, so review them once)"
		}
		word := "entries were"
		if added == 1 {
			word = "entry was"
		}
		problems = append(problems, fmt.Sprintf(
			"%d %s added to known-diffs.json since the last passing gate%s: each one makes a case that differs count as a match",
			added, word, reason,
		))
	}
	if shareFails {
		denominator := total
		if denominator < 1 {
			denominator = 1
		}
		percent := accepted * 100 / denominator
		problems = append(problems, fmt.Sprintf(
			"%d of %d recorded cases (%d%%) are accepted as known differences, more than a tenth: that is a different port, not an intended change",
			accepted, total, percent,
		))
	}
	needed := 0
	switch {
	case addedFails && shareFails:
		needed = max(added, accepted)
	case addedFails:
		needed = added
	case shareFails:
		needed = accepted
	}
	review.Detail = strings.Join(problems, "\n")
	review.OwnerOptions = fmt.Sprintf(
		"read them, and if they are meant, run `golang-anything gate %s --accept-known-diffs %d`",
		app.CLIPath(crateDir), needed,
	)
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
