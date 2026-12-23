package recording

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// verifiedPriorLines returns the number of lines in prior when recorded-from.json still
// describes the first recorded lines of that text. Cases appended after the recording are
// allowed, so prior may hold more lines than the recorded count.
func verifiedPriorLines(saved map[string]any, prior string) (int, bool) {
	priorN := len(rustLines(prior))
	recorded, ok := minimizedInt(saved["cases"])
	if !ok {
		return 0, false
	}
	storedHash, ok := saved["cases_hash"].(string)
	if !ok {
		return 0, false
	}
	if priorN < recorded || casesHashOf(prior, recorded) != storedHash {
		return 0, false
	}
	return priorN, true
}

// validMinimizeCounts reports whether the note describes a real minimization of prior into
// afterN cases: it started at the number of nonblank prior lines and dropped at least one case.
func validMinimizeCounts(prior string, afterN int, note map[string]any) bool {
	before := 0
	for _, line := range rustLines(prior) {
		if strings.TrimSpace(line) != "" {
			before++
		}
	}
	from, ok := minimizedInt(note["from"])
	if !ok {
		return false
	}
	dropped, ok := minimizedInt(note["dropped"])
	if !ok {
		return false
	}
	if from != before || dropped == 0 || dropped > before {
		return false
	}
	return before-dropped == afterN
}

// verifiedMinimizeHashes returns the source and destination case hashes when the saved
// recording still matches prior and the note accounts for every case the rewrite removed.
func verifiedMinimizeHashes(saved map[string]any, prior, cases string, afterN int, note map[string]any) (string, string, bool) {
	priorN, ok := verifiedPriorLines(saved, prior)
	if !ok || !validMinimizeCounts(prior, afterN, note) {
		return "", "", false
	}
	return casesHashOf(prior, priorN), casesHashOf(cases, afterN), true
}

// RehashCases saves the hash of cases.jsonl as it is now in recorded-from.json, with note under
// `minimized`, after `cases --minimize --write` rewrote it. The saved case count and hash are
// updated only when recorded-from.json still described prior and note accounts for every case
// the rewrite removed; otherwise only the note is saved. A recording made before cases were
// hashed stays without a hash. A crate without a readable recorded-from.json is left untouched.
func RehashCases(crateDir, prior string, note map[string]any) error {
	path := filepath.Join(crateDir, RecordedFromFile)
	text, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(text) {
		return nil
	}
	decoded, err := decodeJSONValue(text)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	saved, ok := decoded.(map[string]any)
	if !ok {
		// Indexing a JSON value that is not an object turns it into one, as upstream's
		// serde_json Value does before the note is stored.
		saved = map[string]any{}
	}
	if note == nil {
		note = map[string]any{}
	}
	if _, hasHash := saved["cases_hash"]; hasHash {
		casesPath := filepath.Join(crateDir, CasesFile)
		raw, err := os.ReadFile(casesPath)
		if err != nil {
			return err
		}
		if !utf8.Valid(raw) {
			return fmt.Errorf("reading %s: stream did not contain valid UTF-8", casesPath)
		}
		cases := string(raw)
		afterN := len(rustLines(cases))
		if fromHash, toHash, ok := verifiedMinimizeHashes(saved, prior, cases, afterN, note); ok {
			saved["cases"] = afterN
			saved["cases_hash"] = toHash
			note["from_hash"] = fromHash
			note["to_hash"] = toHash
		}
	}
	saved["minimized"] = note
	return writeRecordedFromFile(crateDir, path, saved)
}
