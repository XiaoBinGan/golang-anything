package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// modernRecordingManifest is the part of golang-anything.json that recording.Verify needs. The
// Go manifest grew out of upstream's, but its unit paths and crate layout are its own; this
// adapter supplies the root and language upstream keeps in its manifest. Settings are optional
// so a manifest written before they existed keeps the exact-comparison defaults.
type modernRecordingManifest struct {
	Root           string   `json:"root"`
	Unit           string   `json:"unit"`
	Language       string   `json:"language"`
	Kind           string   `json:"kind"`
	Files          []string `json:"files"`
	FloatTolerance *float64 `json:"float_tolerance"`
	IgnoreKeyOrder bool     `json:"ignore_key_order"`
	Messages       bool     `json:"messages"`
	NoMessages     bool     `json:"no_messages"`
	Exports        []struct {
		Name    string `json:"name"`
		Blocked string `json:"blocked"`
	} `json:"exports"`
	Classes []struct {
		Name string `json:"name"`
	} `json:"classes"`
}

// modernRecordedFrom reports whether recorded-from.json uses the fingerprint/case-hash format
// recording.Verify checks. The older Go recorder wrote unit, sha256 and the separate
// cases_sha256/manifest_sha256 fields; those stay with the CLI's existing freshness checks so
// current fixtures and their error text do not change. Any modern-only field marks the file as
// modern, including a damaged one that is missing a required field: that must fail
// verification instead of falling back to weaker checks.
func modernRecordedFrom(crateDir string) bool {
	raw, err := os.ReadFile(filepath.Join(crateDir, recording.RecordedFromFile))
	if err != nil {
		return false
	}
	var saved map[string]json.RawMessage
	if json.Unmarshal(raw, &saved) != nil {
		return false
	}
	for _, field := range []string{
		"fingerprint", "files", "file_sha256", "coverage", "cases_hash", "closure",
		"loosened", "time_zone", "locale", "runtime", "generated", "dropped",
		"minimized", "ran",
	} {
		if _, present := saved[field]; present {
			return true
		}
	}
	return false
}

// modernRecordingVerifyManifest builds the recording.Verify input from a Go crate manifest.
// Go manifests do not name the repository root, so it is found by walking up from the crate to
// the nearest directory holding the unit (and, when possible, its first listed file).
func modernRecordingVerifyManifest(crateDir string) (recording.VerifyManifest, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return recording.VerifyManifest{}, fmt.Errorf("cannot read golang-anything.json: %w", err)
	}
	var doc modernRecordingManifest
	if err := json.Unmarshal(raw, &doc); err != nil {
		return recording.VerifyManifest{}, fmt.Errorf("golang-anything.json: %w", err)
	}
	if strings.TrimSpace(doc.Unit) == "" {
		return recording.VerifyManifest{}, fmt.Errorf("golang-anything.json has no unit")
	}
	root := strings.TrimSpace(doc.Root)
	if root != "" {
		root = filepath.FromSlash(root)
		if !filepath.IsAbs(root) {
			root = filepath.Join(crateDir, root)
		}
	} else {
		root = recordingRoot(crateDir, doc.Unit, doc.Files)
		if root == "" {
			return recording.VerifyManifest{}, fmt.Errorf(
				"cannot locate the original unit %s from %s; re-scaffold or record the crate again",
				doc.Unit, crateDir,
			)
		}
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return recording.VerifyManifest{}, fmt.Errorf("resolve original root: %w", err)
	}

	exports := make([]string, 0, len(doc.Exports))
	for _, export := range doc.Exports {
		// A blocked export stays in the original. Per-export verification asks only about the
		// functions this port actually carries.
		if export.Blocked == "" {
			exports = append(exports, export.Name)
		}
	}
	classes := make([]string, 0, len(doc.Classes))
	for _, class := range doc.Classes {
		classes = append(classes, class.Name)
	}
	files := append([]string(nil), doc.Files...)
	if len(files) == 0 {
		files = nil
	}
	return recording.VerifyManifest{
		InspectionManifest: recording.InspectionManifest{
			Language: recordingLanguage(doc.Language, doc.Unit, files),
			Kind:     doc.Kind,
			Exports:  exports,
			Classes:  classes,
		},
		Root:           root,
		Unit:           doc.Unit,
		FloatTolerance: doc.FloatTolerance,
		IgnoreKeyOrder: doc.IgnoreKeyOrder,
		Messages:       doc.Messages,
		NoMessages:     doc.NoMessages,
		Files:          files,
	}, nil
}

// recordingRoot finds the directory the manifest's relative unit path belongs to. The unit is
// the strongest signal because removed imported files make a manifest's full file list stale.
func recordingRoot(crateDir, unit string, files []string) string {
	start, err := filepath.Abs(crateDir)
	if err != nil {
		return ""
	}
	var byUnit, byFile string
	for dir := start; ; {
		if byUnit == "" && pathExists(filepath.Join(dir, filepath.FromSlash(unit))) {
			byUnit = dir
		}
		if byFile == "" && len(files) > 0 {
			if pathExists(filepath.Join(dir, filepath.FromSlash(files[0]))) {
				byFile = dir
			}
		}
		if byUnit != "" && (len(files) == 0 || pathExists(filepath.Join(byUnit, filepath.FromSlash(files[0])))) {
			return byUnit
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if byUnit != "" {
		return byUnit
	}
	return byFile
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// recordingLanguage prefers the manifest's declaration and otherwise infers from the unit or
// first source file. JavaScript spellings share TypeScript's number semantics; the other names
// follow recording.Language's values rather than file extensions such as .py or .cs.
func recordingLanguage(declared, unit string, files []string) recording.Language {
	if value := normalizeRecordingLanguage(declared); value != "" {
		return value
	}
	for _, candidate := range append([]string{unit}, files...) {
		if value := normalizeRecordingLanguage(strings.TrimPrefix(filepath.Ext(candidate), ".")); value != "" {
			return value
		}
	}
	return ""
}

func normalizeRecordingLanguage(value string) recording.Language {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return ""
	case "ts", "typescript", "js", "javascript", "mts", "cts", "tsx", "jsx", "mjs", "cjs", "vue", "svelte", "astro":
		return recording.LangTS
	case "py", "python":
		return recording.LangPython
	case "c", "h", "cc", "cpp", "cxx", "hpp", "hh", "c++":
		return recording.LangC
	case "go", "golang":
		return recording.LangGo
	case "rb", "ruby":
		return recording.LangRuby
	case "java":
		return recording.LangJava
	case "kt", "kts", "kotlin":
		return recording.LangKotlin
	case "php":
		return recording.LangPhp
	case "cs", "csharp", "c#":
		return recording.LangCSharp
	case "ps1", "psm1", "powershell", "pwsh":
		return recording.LangPowerShell
	case "swift":
		return recording.LangSwift
	default:
		return recording.Language(strings.ToLower(strings.TrimSpace(value)))
	}
}

// verifyModernRecording runs recording.Verify when the crate has modern recording metadata.
// present is false for the older Go metadata and for a crate with no recorded-from.json; the
// caller then keeps the existing CLI checks. An error means the modern recording exists but the
// Go manifest or original root could not be resolved, which is itself a refusal to verify.
func verifyModernRecording(crateDir string, perExport bool) (
	verification *recording.Verification, present bool, err error,
) {
	return verifyModernRecordingWith(crateDir, perExport, nil)
}

// verifyModernRecordingWith is the same verification with the owner's accepted dropped-input
// count. The older entry point above keeps the prior no-acceptance behavior for its callers.
func verifyModernRecordingWith(crateDir string, perExport bool, acceptDropped *uint64) (
	verification *recording.Verification, present bool, err error,
) {
	if !modernRecordedFrom(crateDir) {
		return nil, false, nil
	}
	manifest, err := modernRecordingVerifyManifest(crateDir)
	if err != nil {
		return nil, true, err
	}
	verified := recording.Verify(crateDir, manifest, recording.VerifyOptions{
		PerExport:     perExport,
		AcceptDropped: acceptDropped,
		Runtime:       true,
	})
	return &verified, true, nil
}

// modernRecordingVerdictNote is the one-line evidence a successful modern verification adds.
// It mirrors upstream gate.rs's recording detail, including the distinction between a count of
// zero dropped cases and a recording that predates the generated/dropped fields.
func modernRecordingVerdictNote(v *recording.Verification) string {
	if v == nil {
		return ""
	}
	how := "; this recording does not say how many cases record dropped"
	if v.Generated != nil && v.Dropped != nil {
		how = fmt.Sprintf("; record generated %d and dropped %d", *v.Generated, *v.Dropped)
	}
	legacy := ""
	if v.Legacy {
		legacy = " (legacy recording: not verified)"
	}
	return fmt.Sprintf(
		"%d recorded, unchanged since `record` wrote it, from an original that has not changed%s%s",
		v.Cases, legacy, how,
	)
}
