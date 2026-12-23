package recording

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// SaveFingerprint saves the fingerprint of the original next to cases.jsonl, with how much of it
// the recorded cases ran when that was measured, and the recorded cases' own hash. It does nothing
// when the unit is not there or cannot be read, as upstream's save_fingerprint does.
func SaveFingerprint(crateDir string, manifest VerifyManifest, coverage map[string]any) error {
	snapshot, ok := snapshotForSave(manifest)
	if !ok {
		return nil
	}
	return SaveRecordedFrom(crateDir, manifest, snapshot, coverage, nil)
}

// SaveRecordedFrom writes recorded-from.json in one step: the snapshot of the unit (its
// fingerprint and each file's digest), the comparison settings, the time zone the original ran
// in, the hash of cases.jsonl as it is now, the coverage, and the entries of counts such as
// generated and dropped. A reader sees the old file or the whole new one.
func SaveRecordedFrom(
	crateDir string,
	manifest VerifyManifest,
	snapshot Snapshot,
	coverage map[string]any,
	counts map[string]any,
) error {
	path := filepath.Join(crateDir, RecordedFromFile)
	saved := map[string]any{
		"unit":           manifest.Unit,
		"files":          snapshot.Files,
		"fingerprint":    snapshot.Hash,
		FileDigestsField: snapshot.Digests,
		closureField:     closureVersion,
		"loosened": map[string]any{
			"float_tolerance":  manifest.FloatTolerance,
			"ignore_key_order": manifest.IgnoreKeyOrder,
			"messages":         manifest.Messages,
			"no_messages":      manifest.NoMessages,
		},
		"time_zone": TimeZone(crateDir),
		"locale":    Locale(),
	}
	if raw, err := os.ReadFile(filepath.Join(crateDir, CasesFile)); err == nil && utf8.Valid(raw) {
		text := string(raw)
		n := len(rustLines(text))
		saved["cases"] = n
		saved["cases_hash"] = casesHashOf(text, n)
	}
	if coverage != nil {
		saved["coverage"] = coverage
	}
	for key, value := range counts {
		saved[key] = value
	}
	return writeRecordedFromFile(crateDir, path, saved)
}

func snapshotForSave(manifest VerifyManifest) (Snapshot, bool) {
	files, found, err := manifestUnitFiles(manifest)
	if err != nil || !found {
		return Snapshot{}, false
	}
	snapshot, err := SnapshotOf(manifest.Root, files, manifest.Language)
	if err != nil {
		return Snapshot{}, false
	}
	return snapshot, true
}

// writeRecordedFromFile writes the JSON object to a temporary file next to path and renames it
// into place, so a reader sees the old recording or the whole new one.
func writeRecordedFromFile(crateDir, path string, saved map[string]any) error {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(saved); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	tmp := filepath.Join(crateDir, fmt.Sprintf(".%s.%d.tmp", RecordedFromFile, os.Getpid()))
	if err := os.WriteFile(tmp, out.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
