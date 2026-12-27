package recording

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/restore"
)

// VerifyOptions is what a caller allows verification to let through; each allowance is
// reported in the verdict rather than silently changing it.
type VerifyOptions struct {
	// PerExport also fails an exported function or class with no recorded case.
	PerExport bool
	// AcceptDropped is the number of dropped generated inputs the caller has looked at.
	AcceptDropped *uint64
	// Runtime asks for the runtime-identity note: a different runtime version or ICU/tz data
	// does not fail the recording, but the verdict says when the original ran under another one.
	Runtime bool
}

// VerifyManifest is the part of a unit manifest verification needs: where the original is,
// its language and bridge kind, its exports, and the comparison settings the recording is
// judged under.
type VerifyManifest struct {
	InspectionManifest
	// Root is the repository root the unit and file digests are relative to.
	Root string
	// Unit is the original file or folder relative to Root.
	Unit string
	// FloatTolerance and IgnoreKeyOrder are the comparison settings now in effect.
	FloatTolerance *float64
	IgnoreKeyOrder bool
	// Messages compares error messages; NoMessages compares only that a Go, C or Swift call
	// fails, not its error text.
	Messages   bool
	NoMessages bool
	// Files are the files the recording covers, relative to Root. When nil, verification
	// falls back to the files under Unit; imported files outside the unit are not found by
	// that fallback.
	Files []string
}

// Verify reports whether the recording can be trusted: recorded-from.json is there and
// readable, the original has not changed since, no recorded line was edited or removed, the
// recording is not empty, no case was dropped, and with PerExport every export has a case.
// A missing or unreadable recorded-from.json is a failure, not "nothing to check": deleting
// it does not switch the other checks off. A zero verdict with no problem means there is no
// cases.jsonl at all; the caller reports "no recorded cases" itself.
func Verify(crateDir string, manifest VerifyManifest, opts VerifyOptions) Verification {
	var v Verification
	// A fuzz or held-out run that was killed left its fresh cases in cases.jsonl;
	// put the recording back before reading it. RecoverInterrupted does nothing
	// while a live run holds the recording lock.
	if msg, err := restore.RecoverInterrupted(crateDir); err != nil {
		v.Problems = append(v.Problems, fmt.Sprintf(
			"the recording could not be restored from the copy an interrupted `fuzz` left: %v", err))
		return v
	} else if msg != "" {
		fmt.Fprintln(os.Stderr, msg)
	}
	casesPath := filepath.Join(crateDir, CasesFile)
	data, err := os.ReadFile(casesPath)
	if err != nil {
		if !os.IsNotExist(err) {
			v.Problems = append(v.Problems, fmt.Sprintf("cannot read %s: %v", CasesFile, err))
			return v
		}
		if _, statErr := os.Stat(filepath.Join(crateDir, RecordedFromFile)); statErr == nil {
			v.Problems = append(v.Problems, fmt.Sprintf(
				"%s is missing although %s says a recording was made: run `rust-anything record %s` again",
				CasesFile, RecordedFromFile, crateDir,
			))
		}
		return v
	}
	text := string(data)
	// Upstream checks the verification depth before parsing any row. A recording deeper than
	// the bound is a readable JSON value to encoding/json, but verification still refuses it
	// instead of risking a stack-heavy inspect or accepting evidence upstream rejects.
	if problem := verificationDepthProblem(text); problem != "" {
		v.Problems = append(v.Problems, problem)
		return v
	}
	inspected := InspectCases(text, manifest.InspectionManifest, opts.PerExport, crateDir)
	v.Problems = append(v.Problems, inspected.Problems...)
	v.Cases = inspected.Cases

	legacy := legacyMarked(crateDir)
	saved, hasSaved := readRecordedFrom(crateDir)
	unverifiable := func(what string) string {
		return fmt.Sprintf(
			"%s, so the recording cannot be verified: the original may have changed or %s may "+
				"have been edited. Run `rust-anything record %s` again; only a recording made by an "+
				"older rust-anything may be marked `\"legacy_recording\": true` in %s",
			what, CasesFile, crateDir, ManifestFile,
		)
	}
	if !hasSaved {
		if legacy {
			v.Legacy = true
		} else {
			v.Problems = append(v.Problems, unverifiable(RecordedFromFile+" is missing or unreadable"))
		}
	} else {
		if generated, ok := asUint64(saved["generated"]); ok {
			value := generated
			v.Generated = &value
		}
		if dropped, ok := asUint64(saved["dropped"]); ok {
			value := dropped
			v.Dropped = &value
		}
		if opts.Runtime {
			if _, present := saved["runtime"]; present {
				if note, ok := runtimeNote(saved, RuntimeIdentity(manifest.Language), crateDir); ok {
					v.Notes = append(v.Notes, note)
				}
			}
		}
		if note, ok := zoneNote(saved, TimeZone(crateDir), crateDir); ok {
			v.Notes = append(v.Notes, note)
		}
		_, hasFingerprint := saved["fingerprint"].(string)
		casesNumber, hasCases := asUint64(saved["cases"])
		casesHash, hasCasesHash := saved["cases_hash"].(string)
		if !hasFingerprint || !hasCases || !hasCasesHash {
			if legacy {
				v.Legacy = true
			} else {
				v.Problems = append(v.Problems, unverifiable(
					RecordedFromFile+" has no fingerprint or case hash"))
			}
		} else {
			verifyOriginalSnapshot(&v, saved, manifest, crateDir)
			if problem := casesTamperedSince(text, casesNumber, casesHash); problem != "" {
				v.Problems = append(v.Problems, problem)
			} else if minimized, ok := parseMinimized(saved, casesHash); ok {
				v.minimized = &minimized
			}
		}
		verifyLoosening(&v, saved, manifest)
	}
	if v.Cases == 0 {
		v.Problems = append(v.Problems, fmt.Sprintf(
			"%s holds no recorded case: run `rust-anything record %s` (a port checked against "+
				"nothing proves nothing)", CasesFile, crateDir,
		))
	}
	accepted := uint64(0)
	if opts.AcceptDropped != nil {
		accepted = *opts.AcceptDropped
	}
	if v.Dropped != nil && *v.Dropped > accepted {
		generated := "some"
		if v.Generated != nil {
			generated = strconv.FormatUint(*v.Generated, 10)
		}
		v.Problems = append(v.Problems, fmt.Sprintf(
			"`record` could not record %d of the %s cases it generated (the driver could not "+
				"encode, decode or finish them), so the port is not checked on them: change the "+
				"inputs or the original so they record, then `rust-anything record %s` again; if you "+
				"have looked at them and they cannot be recorded, `gate --accept-dropped %d` says so "+
				"in the verdict and the audit log",
			*v.Dropped, generated, crateDir, *v.Dropped,
		))
	}
	if v.Legacy {
		v.Notes = append(v.Notes,
			"legacy recording: no fingerprint or case hash, so the stale and edited-recording checks did not run")
	}
	return v
}

// Stale returns why the original has changed since the recording was made, or the empty string
// when recorded-from.json says it is fresh or when that cannot be determined: no recorded-from.json,
// no saved fingerprint, or a unit that is not there or cannot be read. The check compares the
// saved fingerprint and file digests with the unit now, and a recording made by an older
// rust-anything is judged by the legacy fingerprint it actually used.
func Stale(crateDir string, manifest VerifyManifest) string {
	saved, ok := readRecordedFrom(crateDir)
	if !ok {
		return ""
	}
	if _, ok := saved["fingerprint"].(string); !ok {
		return ""
	}
	files, found, err := manifestUnitFiles(manifest)
	if err != nil || !found {
		return ""
	}
	ran, _ := ranIn(saved, manifest)
	now, err := snapshotForManifest(manifest, files, ran)
	if err != nil {
		return ""
	}
	return staleAgainst(saved, now, manifest, crateDir)
}

// SnapshotManifest returns the current snapshot of the original a manifest names: the unit's
// files, the repository files their static imports reach, and for a Go package its first-party
// module imports. The second result is false when the unit is absent or one of its files cannot
// be read. Unlike Stale it does not consult recorded-from.json; it is the snapshot
// SaveFingerprint would write now.
func SnapshotManifest(manifest VerifyManifest) (Snapshot, bool) {
	return snapshotForSave(manifest)
}

// Fingerprint returns the FNV-1a fingerprint and file count SnapshotManifest computes. The third
// result is false when the original is absent or cannot be read.
func Fingerprint(manifest VerifyManifest) (hash string, files int, ok bool) {
	snapshot, ok := SnapshotManifest(manifest)
	if !ok {
		return "", 0, false
	}
	return snapshot.Hash, snapshot.Files, true
}

// IsStaleProblem reports whether a verification problem says that the recording no longer
// describes the original: its files changed since it was recorded, or the legacy fingerprint
// never covered part of the unit. Callers that group or sort verification problems use it to
// separate stale recordings from edited cases and other damage.
func IsStaleProblem(problem string) bool {
	return strings.Contains(problem, "changed since it was recorded") ||
		strings.Contains(problem, "the recording's fingerprint does not cover")
}

// CasesTampered returns why the recorded lines of cases.jsonl are no longer what `record` wrote,
// or the empty string when they are intact or a recording was made before cases were hashed.
// Cases appended after the recorded ones are fine.
func CasesTampered(crateDir string) string {
	saved, ok := readRecordedFrom(crateDir)
	if !ok {
		return ""
	}
	n, ok := asUint64(saved["cases"])
	if !ok {
		return ""
	}
	hash, ok := saved["cases_hash"].(string)
	if !ok {
		return ""
	}
	text := ""
	if data, err := os.ReadFile(filepath.Join(crateDir, CasesFile)); err == nil {
		text = string(data)
	}
	return casesTamperedSince(text, n, hash)
}

// casesTamperedSince compares text with the first n recorded lines' hash. A recording with fewer
// lines than it recorded lost lines; appended lines do not change the hash of the prefix.
func casesTamperedSince(text string, n uint64, hash string) string {
	lines := uint64(len(rustLines(text)))
	if lines >= n && casesHashOf(text, int(n)) == hash {
		return ""
	}
	return fmt.Sprintf(
		"%s changed since `record` wrote it: its %d recorded lines were edited or "+
			"removed (appending cases is fine); record again instead of editing the recording",
		CasesFile, n,
	)
}

// staleAgainst is the stale-recording problem for the original as it is now: the fingerprint
// differs, or a file's digest does. A recording made by an older rust-anything is judged by its
// legacy fingerprint, which may still stand.
func staleAgainst(saved map[string]any, now Snapshot, manifest VerifyManifest, crateDir string) string {
	changes, haveChanges := FileChangesFrom(saved, now.Digests)
	savedFingerprint, _ := saved["fingerprint"].(string)
	if savedFingerprint == now.Hash && (!haveChanges || changes.IsEmpty()) {
		return ""
	}
	if problem, legacy := legacyVerdict(saved, manifest, crateDir); legacy {
		return problem
	}
	var shown *FileChanges
	if haveChanges {
		shown = &changes
	}
	return staleReason(manifest, crateDir, shown)
}

// verifyOriginalSnapshot compares the original's files with what recorded-from.json saved:
// the files the manifest covers, the repository files their static imports reach, and the `ran`
// files V8 coverage reported, which the import walk may not reach.
func verifyOriginalSnapshot(v *Verification, saved map[string]any, manifest VerifyManifest, crateDir string) {
	files := manifest.Files
	if files == nil {
		discovered, found, err := unitFiles(manifest.Root, manifest.Unit)
		if err != nil {
			v.Problems = append(v.Problems, fmt.Sprintf(
				"the original unit %s exists but could not be read, so the stale-recording check could not run",
				manifest.Unit,
			))
			return
		}
		if !found {
			v.Notes = append(v.Notes, fmt.Sprintf(
				"the original unit %s was not found, so the stale-recording check did not run",
				manifest.Unit,
			))
			return
		}
		files = discovered
	}
	ran, _ := ranIn(saved, manifest)
	now, err := snapshotForManifest(manifest, files, ran)
	if err != nil {
		path := filepath.Join(manifest.Root, filepath.FromSlash(manifest.Unit))
		if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
			v.Notes = append(v.Notes, fmt.Sprintf(
				"the original unit %s was not found, so the stale-recording check did not run",
				manifest.Unit,
			))
			return
		}
		v.Problems = append(v.Problems, fmt.Sprintf(
			"the original unit %s exists but could not be read, so the stale-recording check could not run",
			manifest.Unit,
		))
		return
	}
	if problem := staleAgainst(saved, now, manifest, crateDir); problem != "" {
		v.Problems = append(v.Problems, problem)
	}
}

// staleReason is the stale-recording problem: the unit changed since record, and which of
// its files did when the recording kept their digests. A file outside the unit is marked
// "(imported)": the recording covers what the unit imports, so a change there is stale too.
func staleReason(manifest VerifyManifest, crateDir string, changes *FileChanges) string {
	const shown = 5
	unit := DigestKey(manifest.Unit)
	name := func(file string) string {
		if file == unit || strings.HasPrefix(file, unit+"/") {
			return file
		}
		return file + " (imported)"
	}
	list := func(what string, files []string) string {
		if len(files) == 0 {
			return ""
		}
		names := make([]string, 0, shown+1)
		limit := len(files)
		if limit > shown {
			limit = shown
		}
		for _, file := range files[:limit] {
			names = append(names, name(file))
		}
		if len(files) > shown {
			names = append(names, fmt.Sprintf("%d more", len(files)-shown))
		}
		return what + " " + strings.Join(names, ", ")
	}
	which := ""
	if changes != nil {
		var parts []string
		for _, item := range []string{
			list("changed:", changes.Changed),
			list("added:", changes.Added),
			list("removed:", changes.Removed),
		} {
			if item != "" {
				parts = append(parts, item)
			}
		}
		if len(parts) > 0 {
			which = " (" + strings.Join(parts, "; ") + ")"
		}
	}
	return fmt.Sprintf(
		"%s changed since it was recorded%s: re-run `rust-anything record %s` so the port is "+
			"checked against what the original does now",
		manifest.Unit, which, crateDir,
	)
}

// verifyLoosening refuses a recording whose comparison was loosened after record, so the
// recording and its verdicts agree.
func verifyLoosening(v *Verification, saved map[string]any, manifest VerifyManifest) {
	was, ok := saved["loosened"].(map[string]any)
	if !ok {
		return
	}
	tolerance := asFloat(was["float_tolerance"])
	keyOrder, _ := was["ignore_key_order"].(bool)
	if !sameFloatValue(tolerance, manifest.FloatTolerance) || keyOrder != manifest.IgnoreKeyOrder {
		v.Problems = append(v.Problems, fmt.Sprintf(
			"the comparison was loosened after `record`: float tolerance %s -> %s, key order "+
				"ignored %t -> %t; record again with the setting you mean, so the recording and "+
				"its verdicts agree",
			formatTolerance(tolerance), formatTolerance(manifest.FloatTolerance), keyOrder, manifest.IgnoreKeyOrder,
		))
	}
	wasNoMessages, _ := was["no_messages"].(bool)
	if manifest.NoMessages && !wasNoMessages && byText(manifest.Language) {
		v.Problems = append(v.Problems,
			"the comparison was loosened after `record`: error text was compared and no longer is; "+
				"record again with `--no-messages`, so the recording and its verdicts agree")
	}
	wasMessages, _ := was["messages"].(bool)
	if wasMessages && !manifest.Messages {
		v.Problems = append(v.Problems, "the comparison was loosened after `record`: error messages "+
			"were compared and no longer are; record again with the setting you mean, so the "+
			"recording and its verdicts agree")
	}
}

func sameFloatValue(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func formatTolerance(value *float64) string {
	if value == nil {
		return "none"
	}
	return strconv.FormatFloat(*value, 'g', -1, 64)
}

// legacyMarked reports a recording made before recorded-from.json kept fingerprints:
// `"legacy_recording": true` in rust-anything.json. The recording is used as it is and every
// verdict says so.
func legacyMarked(crateDir string) bool {
	data, err := os.ReadFile(filepath.Join(crateDir, ManifestFile))
	if err != nil {
		return false
	}
	decoded, err := decodeJSONValue(data)
	if err != nil {
		return false
	}
	manifest, ok := decoded.(map[string]any)
	if !ok {
		return false
	}
	legacy, _ := manifest["legacy_recording"].(bool)
	return legacy
}

func readRecordedFrom(crateDir string) (map[string]any, bool) {
	data, err := os.ReadFile(filepath.Join(crateDir, RecordedFromFile))
	if err != nil {
		return nil, false
	}
	decoded, err := decodeJSONValue(data)
	if err != nil {
		return nil, false
	}
	saved, ok := decoded.(map[string]any)
	return saved, ok
}

// casesHashOf is FNV-1a over the first n lines of cases.jsonl, each with its line end.
func casesHashOf(text string, n int) string {
	hash := uint64(0xcbf29ce484222325)
	for i, line := range rustLines(text) {
		if i >= n {
			break
		}
		for _, b := range []byte(line + "\n") {
			hash ^= uint64(b)
			hash *= 0x0100000001b3
		}
	}
	return fmt.Sprintf("%016x", hash)
}

// unitFiles lists the original's own files: the file, or every file under the folder,
// skipping dependency and build folders. It does not follow imports.
func unitFiles(root, unit string) ([]string, bool, error) {
	if unit == "" {
		return nil, false, nil
	}
	path := filepath.Join(root, filepath.FromSlash(unit))
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, true, err
	}
	if info.IsDir() {
		var files []string
		walkErr := filepath.WalkDir(path, func(current string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				switch entry.Name() {
				case "node_modules", "target", ".git", "__pycache__":
					if current != path {
						return filepath.SkipDir
					}
				}
				return nil
			}
			relative, err := filepath.Rel(root, current)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(relative))
			return nil
		})
		if walkErr != nil {
			return nil, true, walkErr
		}
		sort.Strings(files)
		return files, true, nil
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return nil, true, err
	}
	return []string{filepath.ToSlash(relative)}, true, nil
}
