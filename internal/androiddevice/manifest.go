package androiddevice

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// androidManifest is the part of golang-anything.json the Android driver and
// builder need. Language, Kind, Symbols and Exports are optional so crates
// scaffolded before those fields existed keep working; when present they are
// checked against the unit instead of being trusted.
type androidManifest struct {
	Crate    string          `json:"crate"`
	Unit     string          `json:"unit"`
	Files    []string        `json:"files"`
	LibName  string          `json:"lib_name"`
	Language string          `json:"language"`
	Kind     string          `json:"kind"`
	Symbols  []string        `json:"symbols"`
	Exports  []androidExport `json:"exports"`
}

type androidExport struct {
	Name    string `json:"name"`
	Blocked string `json:"blocked"`
}

// AndroidManifest is the checked manifest data used to generate the JNI
// driver. Symbols is the ordered list of callable exports. Explicit is false
// for manifests that predate symbols/exports: the driver then dispatches by
// name without a generated allow-list, preserving older crates.
type AndroidManifest struct {
	Crate    string
	Unit     string
	LibName  string
	Language recording.Language
	Kind     string
	Symbols  []string
	Explicit bool
}

func readAndroidManifest(crateDir string) (androidManifest, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return androidManifest{}, fmt.Errorf("reading Android manifest: %w", err)
	}
	var manifest androidManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return androidManifest{}, fmt.Errorf("reading Android manifest: %w", err)
	}
	return manifest, nil
}

// androidManifestLanguage maps the manifest's unit extension to the language the
// Android profile runs. A language field, when present, has to agree with it.
func androidManifestLanguage(manifest androidManifest) (recording.Language, error) {
	inferred, err := androidLanguage(manifest.Unit)
	if err != nil {
		return "", err
	}
	declared := strings.ToLower(strings.TrimSpace(manifest.Language))
	if declared == "" {
		return inferred, nil
	}
	if declared != "java" && declared != "kotlin" {
		return "", fmt.Errorf("--profile android needs a JVM crate whose manifest language is java or kotlin, not %q", manifest.Language)
	}
	if recording.Language(declared) != inferred {
		return "", fmt.Errorf("golang-anything.json language %q does not match its unit %q (%s)", manifest.Language, manifest.Unit, inferred)
	}
	return inferred, nil
}

func validAndroidKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "jni", "ffi":
		return true
	}
	return false
}

// validJNISymbol accepts the identifiers that can be named from generated
// Java/Kotlin code. Dots and slashes are not accepted: the manifest's symbols
// are call names in the port registry, not JVM signatures.
func validJNISymbol(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if i > 0 {
			ok = ok || c >= '0' && c <= '9'
		}
		if !ok {
			return false
		}
	}
	return true
}

// manifestSymbols checks the manifest's callable symbols. When exports are
// listed, symbols must name exactly the exports that are not blocked; that
// stops a generated driver from advertising (or missing) a function the crate
// records. A manifest with neither field keeps the unconditional dispatcher.
func manifestSymbols(manifest androidManifest) ([]string, bool, error) {
	seen := map[string]bool{}
	add := func(name string) error {
		if name == "" {
			return fmt.Errorf("golang-anything.json has an empty Android symbol — re-scaffold")
		}
		if name != strings.TrimSpace(name) {
			return fmt.Errorf("golang-anything.json Android symbol %q has surrounding whitespace — re-scaffold", name)
		}
		if !validJNISymbol(name) {
			return fmt.Errorf("golang-anything.json Android symbol %q is not a Java/Kotlin identifier — re-scaffold", name)
		}
		if seen[name] {
			return fmt.Errorf("golang-anything.json repeats Android symbol %q — re-scaffold", name)
		}
		seen[name] = true
		return nil
	}

	exported := make([]string, 0, len(manifest.Exports))
	blocked := map[string]bool{}
	exportNames := map[string]bool{}
	for _, export := range manifest.Exports {
		name := export.Name
		if name == "" {
			return nil, false, fmt.Errorf("golang-anything.json has an export with no name — re-scaffold")
		}
		if name != strings.TrimSpace(name) {
			return nil, false, fmt.Errorf("golang-anything.json export name %q has surrounding whitespace — re-scaffold", name)
		}
		if exportNames[name] {
			return nil, false, fmt.Errorf("golang-anything.json repeats export %q — re-scaffold", name)
		}
		exportNames[name] = true
		if export.Blocked == "" {
			exported = append(exported, name)
		} else {
			blocked[name] = true
		}
	}
	hasExports := len(manifest.Exports) > 0
	hasSymbols := manifest.Symbols != nil

	if !hasExports && !hasSymbols {
		return nil, false, nil
	}
	symbols := make([]string, 0)
	if hasSymbols {
		for _, name := range manifest.Symbols {
			if err := add(name); err != nil {
				return nil, false, err
			}
			symbols = append(symbols, name)
		}
	}
	if hasExports {
		if hasSymbols {
			// A blocked export stays in the original, so it must not appear in
			// the JNI symbol table. Every callable export must appear once.
			for name := range blocked {
				if seen[name] {
					return nil, false, fmt.Errorf("golang-anything.json lists blocked export %q as an Android symbol", name)
				}
			}
			missing := make([]string, 0)
			for _, name := range exported {
				if !seen[name] {
					missing = append(missing, name)
				}
			}
			extra := make([]string, 0)
			callable := map[string]bool{}
			for _, name := range exported {
				callable[name] = true
			}
			for name := range seen {
				if !callable[name] {
					extra = append(extra, name)
				}
			}
			if len(missing) > 0 || len(extra) > 0 {
				sortStrings(missing)
				sortStrings(extra)
				return nil, false, fmt.Errorf("golang-anything.json symbols do not match its exports (missing: %s; extra: %s)", joinOrNone(missing), joinOrNone(extra))
			}
		} else {
			for _, name := range exported {
				if err := add(name); err != nil {
					return nil, false, err
				}
				symbols = append(symbols, name)
			}
		}
	}
	return symbols, true, nil
}

func sortStrings(list []string) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func joinOrNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

// CheckAndroidManifest reads and checks the manifest fields that decide
// whether Java/Kotlin JNI generation is possible. A missing manifest is not an
// error for callers that build bare portlib crates (the build then uses the
// generic library name and no symbol table).
func CheckAndroidManifest(crateDir string) (AndroidManifest, bool, error) {
	manifest, err := readAndroidManifest(crateDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return AndroidManifest{}, false, nil
		}
		return AndroidManifest{}, false, err
	}
	language, err := androidManifestLanguage(manifest)
	if err != nil {
		return AndroidManifest{}, true, err
	}
	if !validAndroidKind(manifest.Kind) {
		return AndroidManifest{}, true, fmt.Errorf("--profile android needs a JNI crate (manifest kind jni or ffi), not %q", manifest.Kind)
	}
	symbols, explicit, err := manifestSymbols(manifest)
	if err != nil {
		return AndroidManifest{}, true, err
	}
	return AndroidManifest{
		Crate:    manifest.Crate,
		Unit:     manifest.Unit,
		LibName:  androidLibName(manifest, crateDir),
		Language: language,
		Kind:     strings.ToLower(strings.TrimSpace(manifest.Kind)),
		Symbols:  symbols,
		Explicit: explicit,
	}, true, nil
}
