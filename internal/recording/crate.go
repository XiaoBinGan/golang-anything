package recording

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type crateManifest struct {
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

func crateLanguage(declared, unit string, files []string) Language {
	normalize := func(value string) Language {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "ts", "typescript", "js", "javascript", "mts", "cts", "tsx", "jsx", "mjs", "cjs", "vue", "svelte", "astro":
			return LangTS
		case "py", "python":
			return LangPython
		case "c", "h", "cc", "cpp", "cxx", "hpp", "hh", "c++":
			return LangC
		case "go", "golang":
			return LangGo
		case "rb", "ruby":
			return LangRuby
		case "java":
			return LangJava
		case "kt", "kts", "kotlin":
			return LangKotlin
		case "php":
			return LangPhp
		case "cs", "csharp", "c#":
			return LangCSharp
		case "ps1", "psm1", "powershell", "pwsh":
			return LangPowerShell
		case "swift":
			return LangSwift
		default:
			return Language(strings.ToLower(strings.TrimSpace(value)))
		}
	}
	if value := normalize(declared); value != "" {
		return value
	}
	for _, candidate := range append([]string{unit}, files...) {
		if value := normalize(strings.TrimPrefix(filepath.Ext(candidate), ".")); value != "" {
			return value
		}
	}
	return ""
}

func crateRoot(crateDir, unit string, files []string) string {
	start, err := filepath.Abs(crateDir)
	if err != nil {
		return ""
	}
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	var byUnit, byFile string
	for dir := start; ; {
		if byUnit == "" && exists(filepath.Join(dir, filepath.FromSlash(unit))) {
			byUnit = dir
		}
		if byFile == "" && len(files) > 0 {
			if exists(filepath.Join(dir, filepath.FromSlash(files[0]))) {
				byFile = dir
			}
		}
		if byUnit != "" && (len(files) == 0 || exists(filepath.Join(byUnit, filepath.FromSlash(files[0])))) {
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

// VerifyManifestForCrate reconstructs the recording.Verify input from a Go crate's
// golang-anything.json, locating the original root by walking up to the unit.
func VerifyManifestForCrate(crateDir string) (VerifyManifest, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return VerifyManifest{}, fmt.Errorf("cannot read golang-anything.json: %w", err)
	}
	var doc crateManifest
	if err := json.Unmarshal(raw, &doc); err != nil {
		return VerifyManifest{}, fmt.Errorf("golang-anything.json: %w", err)
	}
	if strings.TrimSpace(doc.Unit) == "" {
		return VerifyManifest{}, fmt.Errorf("golang-anything.json has no unit")
	}
	root := strings.TrimSpace(doc.Root)
	if root != "" {
		root = filepath.FromSlash(root)
		if !filepath.IsAbs(root) {
			root = filepath.Join(crateDir, root)
		}
	} else {
		root = crateRoot(crateDir, doc.Unit, doc.Files)
		if root == "" {
			return VerifyManifest{}, fmt.Errorf("cannot locate the original unit %s from %s; re-scaffold or record the crate again", doc.Unit, crateDir)
		}
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return VerifyManifest{}, fmt.Errorf("resolve original root: %w", err)
	}
	exports := make([]string, 0, len(doc.Exports))
	for _, export := range doc.Exports {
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
	return VerifyManifest{
		InspectionManifest: InspectionManifest{
			Language: crateLanguage(doc.Language, doc.Unit, files),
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

// SaveCrateRecording writes modern recorded-from metadata (snapshot digest, case count and
// prefix hash, settings, timezone) for a crate, retaining legacy keys from counts so older
// freshness checks keep working.
func SaveCrateRecording(crateDir string, counts map[string]any) error {
	manifest, err := VerifyManifestForCrate(crateDir)
	if err != nil {
		return err
	}
	snapshot, ok := snapshotForSave(manifest)
	if !ok {
		return nil
	}
	return SaveRecordedFrom(crateDir, manifest, snapshot, nil, counts)
}
