package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// modernRecordedFrom reports whether recorded-from.json uses the fingerprint and case-hash
// fields recording.Verify checks. Older Go recordings keep their historical checks; a damaged
// modern file still takes this path so invalid evidence can never silently become legacy.
func modernRecordedFrom(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, recording.RecordedFromFile))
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

// verifyRecording checks the recorded original, cases and comparison settings before a report
// turns them into a claim. New-format recordings are verified and refused when stale or edited;
// notes are carried onto the card. Historical recordings retain the older report path.
func verifyRecording(dir string, m manifest) ([]string, error) {
	if !modernRecordedFrom(dir) {
		return nil, nil
	}
	root, err := reportRoot(dir, m)
	if err != nil {
		return nil, err
	}
	exports := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked == "" {
			exports = append(exports, e.Name)
		}
	}
	classes := make([]string, 0, len(m.Classes))
	for _, c := range m.Classes {
		classes = append(classes, c.Name)
	}
	files := append([]string(nil), m.Files...)
	if len(files) == 0 {
		files = nil
	}
	verified := recording.Verify(dir, recording.VerifyManifest{
		InspectionManifest: recording.InspectionManifest{
			Language: reportLanguage(m.Language, m.Unit, files),
			Kind:     m.Kind,
			Exports:  exports,
			Classes:  classes,
		},
		Root:           root,
		Unit:           m.Unit,
		FloatTolerance: m.FloatTolerance,
		IgnoreKeyOrder: m.IgnoreKeyOrder,
		Messages:       m.Messages,
		NoMessages:     m.NoMessages,
		Files:          files,
	}, recording.VerifyOptions{})
	if !verified.OK() {
		return nil, fmt.Errorf("no report for a recording that cannot be trusted:\n%s", verified.Refusal())
	}
	return append([]string(nil), verified.Notes...), nil
}

// reportRoot resolves the folder the unit is relative to. Manifests written by record may name
// it directly; older manifests locate it by walking up from the crate to the unit's file.
func reportRoot(dir string, m manifest) (string, error) {
	if strings.TrimSpace(m.Unit) == "" {
		return "", fmt.Errorf("golang-anything.json has no unit")
	}
	root := strings.TrimSpace(m.Root)
	if root != "" {
		root = filepath.FromSlash(root)
		if !filepath.IsAbs(root) {
			root = filepath.Join(dir, root)
		}
	} else {
		root = locateRoot(dir, m.Unit, m.Files)
		if root == "" {
			return "", fmt.Errorf(
				"cannot locate the original unit %s from %s; re-scaffold or record the crate again",
				m.Unit, dir)
		}
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve original root: %w", err)
	}
	return root, nil
}

func locateRoot(dir, unit string, files []string) string {
	start, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	var byUnit, byFile string
	for current := start; ; {
		if byUnit == "" && exists(filepath.Join(current, filepath.FromSlash(unit))) {
			byUnit = current
		}
		if byFile == "" && len(files) > 0 && exists(filepath.Join(current, filepath.FromSlash(files[0]))) {
			byFile = current
		}
		if byUnit != "" && (len(files) == 0 || exists(filepath.Join(byUnit, filepath.FromSlash(files[0])))) {
			return byUnit
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	if byUnit != "" {
		return byUnit
	}
	return byFile
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// reportLanguage maps the report manifest's display names and the unit extension onto the
// recording verifier's language ids.
func reportLanguage(declared, unit string, files []string) recording.Language {
	normalize := func(value string) recording.Language {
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
	if language := normalize(declared); language != "" {
		return language
	}
	for _, candidate := range append([]string{unit}, files...) {
		if language := normalize(strings.TrimPrefix(filepath.Ext(candidate), ".")); language != "" {
			return language
		}
	}
	return ""
}
