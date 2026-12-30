package profile

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// hotpathCopySources mirrors upstream copy_sources: copy src/ without lib.rs, main.rs and bin/,
// instrumenting port.rs and port/*.rs in the copy. The returned lines are the 1-based measure
// lines by slash-separated path under src/.
func hotpathCopySources(from, to string) (map[string][]int, error) {
	info, err := os.Stat(from)
	if err != nil {
		return nil, fmt.Errorf("copying hotpath sources: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("copying hotpath sources: %s is not a directory", from)
	}
	measured := map[string][]int{}
	err = filepath.WalkDir(from, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == from {
			return nil
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		top := !strings.Contains(slash, "/")
		if top && (entry.Name() == "lib.rs" || entry.Name() == "main.rs" || entry.Name() == "bin") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(to, filepath.FromSlash(slash))
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		port := slash == "port.rs" || strings.HasPrefix(slash, "port/")
		if port && strings.HasSuffix(slash, ".rs") {
			text, lines := instrumentHotpathSource(string(raw))
			if err := os.WriteFile(target, []byte(text), 0o644); err != nil {
				return err
			}
			measured["src/"+slash] = lines
			return nil
		}
		perm := os.FileMode(0o644)
		if entryInfo, err := entry.Info(); err == nil {
			perm = entryInfo.Mode().Perm()
		}
		return os.WriteFile(target, raw, perm)
	})
	if err != nil {
		return nil, fmt.Errorf("copying hotpath sources: %w", err)
	}
	return measured, nil
}

type hotpathManifestSection struct {
	header string
	lines  []string
}

// hotpathManifestSections splits a Cargo manifest at table headers. The parser is deliberately
// bounded: it keeps each table's lines verbatim and reads only the package and dependency keys
// this runner rewrites. Generated bridge crates use one-line entries and standard tables.
func hotpathManifestSections(text string) (preamble string, sections []hotpathManifestSection) {
	var pre []string
	current := -1
	valueDepth := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		trimmed := strings.TrimSpace(line)
		if valueDepth == 0 && strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") &&
			!strings.HasPrefix(trimmed, "#") {
			sections = append(sections, hotpathManifestSection{header: trimmed})
			current = len(sections) - 1
			continue
		}
		if current < 0 {
			pre = append(pre, line)
		} else {
			sections[current].lines = append(sections[current].lines, line)
		}
		// A multi-line array or inline table can itself have lines that look like [table]
		// headers. Track the value's nesting so a line such as ["a", "b"] stays inside its key.
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if valueDepth > 0 {
			valueDepth += hotpathTomlValueDepth(line)
		} else if _, _, ok := strings.Cut(line, "="); ok {
			valueDepth = hotpathTomlValueDepth(line[strings.IndexByte(line, '=')+1:])
		}
		if valueDepth < 0 {
			valueDepth = 0
		}
	}
	return strings.Join(pre, "\n"), sections
}

func hotpathManifestScalar(lines []string, key string) (string, bool) {
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(name) != key {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && value[0] == '"' {
			var b strings.Builder
			for i := 1; i < len(value); i++ {
				if value[i] == '\\' && i+1 < len(value) {
					i++
					b.WriteByte(value[i])
					continue
				}
				if value[i] == '"' {
					return b.String(), true
				}
				b.WriteByte(value[i])
			}
		}
	}
	return "", false
}

var hotpathTomlPathOnce sync.Once
var hotpathTomlPathCache *regexp.Regexp

func hotpathTomlPath() *regexp.Regexp {
	hotpathTomlPathOnce.Do(func() { hotpathTomlPathCache = regexp.MustCompile(`(\bpath\s*=\s*")([^"]*)(")`) })
	return hotpathTomlPathCache
}

var hotpathTomlSimpleKeyOnce sync.Once
var hotpathTomlSimpleKeyCache *regexp.Regexp

func hotpathTomlSimpleKey() *regexp.Regexp {
	hotpathTomlSimpleKeyOnce.Do(func() { hotpathTomlSimpleKeyCache = regexp.MustCompile(`^[A-Za-z0-9_-]+$`) })
	return hotpathTomlSimpleKeyCache
}

// hotpathAbsolutePaths rewrites every path dependency value to an absolute path. The shadow
// crate lives under target/hotpath, so a relative path copied verbatim would point elsewhere.
func hotpathAbsolutePaths(text, crateDir string) string {
	return hotpathTomlPath().ReplaceAllStringFunc(text, func(match string) string {
		parts := hotpathTomlPath().FindStringSubmatch(match)
		rel := parts[2]
		if rel == "" || filepath.IsAbs(rel) {
			return match
		}
		abs := filepath.Clean(filepath.Join(crateDir, filepath.FromSlash(rel)))
		abs = strings.ReplaceAll(abs, `\`, `\\`)
		abs = strings.ReplaceAll(abs, `"`, `\"`)
		return parts[1] + abs + parts[3]
	})
}

func hotpathTomlEntryKey(line string) (string, bool) {
	if line == "" || line[0] == ' ' || line[0] == '\t' || strings.HasPrefix(line, "#") {
		return "", false
	}
	key, _, ok := strings.Cut(line, "=")
	if !ok {
		return "", false
	}
	key = strings.TrimSpace(key)
	if !hotpathTomlSimpleKey().MatchString(key) {
		return "", false
	}
	return key, true
}

func hotpathTomlValueDepth(text string) int {
	depth := 0
	inString := false
	escaped := false
	for _, r := range text {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
			} else if r == '"' {
				inString = false
			}
			continue
		}
		switch r {
		case '"':
			inString = true
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		}
	}
	return depth
}

// hotpathFilterDependencyTable removes an existing hotpath dependency (the shadow manifest sets
// its own version and features) and reports which top-level dependency names remain.
func hotpathFilterDependencyTable(lines []string) (string, map[string]bool) {
	names := map[string]bool{}
	var out strings.Builder
	skipDepth := 0
	for _, line := range lines {
		if skipDepth > 0 {
			skipDepth += hotpathTomlValueDepth(line)
			continue
		}
		if key, ok := hotpathTomlEntryKey(line); ok {
			if key == "hotpath" {
				skipDepth = hotpathTomlValueDepth(line)
				continue
			}
			names[key] = true
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return strings.TrimRight(out.String(), "\n"), names
}

func hotpathDependencySubtableNames(sections []hotpathManifestSection) map[string]bool {
	names := map[string]bool{}
	for _, section := range sections {
		if strings.HasPrefix(section.header, "[dependencies.") && strings.HasSuffix(section.header, "]") {
			name := strings.TrimSuffix(strings.TrimPrefix(section.header, "[dependencies."), "]")
			name = strings.Trim(name, `"'`)
			if name != "" {
				names[name] = true
			}
		}
	}
	return names
}

// hotpathShadowManifest is upstream shadow_manifest without a full TOML round trip. It keeps the
// crate's dependencies (path dependencies made absolute), features and release profile, adds
// hotpath 0.33 with timing and allocation measuring, and writes a binary that replays the cases.
func hotpathShadowManifest(text, crateDir string) (string, string, error) {
	if strings.Contains(text, "workspace = true") {
		return "", "", fmt.Errorf("%s inherits settings from a workspace (`workspace = true`), which `profile --hotpath` does not copy yet",
			filepath.Join(crateDir, "Cargo.toml"))
	}
	_, sections := hotpathManifestSections(text)
	var packageLines []string
	foundPackage := false
	for _, section := range sections {
		if section.header == "[package]" {
			packageLines = section.lines
			foundPackage = true
			break
		}
	}
	if !foundPackage {
		return "", "", fmt.Errorf("the crate's Cargo.toml has no package name")
	}
	name, ok := hotpathManifestScalar(packageLines, "name")
	if !ok || name == "" {
		return "", "", fmt.Errorf("the crate's Cargo.toml has no package name")
	}
	edition, ok := hotpathManifestScalar(packageLines, "edition")
	if !ok || edition == "" {
		edition = "2021"
	}
	packageName := "rust-anything-hotpath-" + name

	var out strings.Builder
	fmt.Fprintf(&out, "[package]\nname = %q\nversion = \"0.0.0\"\nedition = %q\npublish = false\n\n", packageName, edition)
	out.WriteString("[workspace]\n\n")
	fmt.Fprintf(&out, "[[bin]]\nname = %q\npath = \"src/main.rs\"\n\n", packageName)

	var depLines []string
	var depSections []hotpathManifestSection
	var targetSections []hotpathManifestSection
	var featureSection, releaseSection *hotpathManifestSection
	for _, section := range sections {
		switch {
		case section.header == "[dependencies]":
			depLines = append(depLines, section.lines...)
		case strings.HasPrefix(section.header, "[dependencies."):
			depSections = append(depSections, section)
		case strings.HasPrefix(section.header, "[target.") &&
			(strings.HasSuffix(section.header, ".dependencies]") || strings.Contains(section.header, ".dependencies.")):
			targetSections = append(targetSections, section)
		case section.header == "[features]":
			copy := section
			featureSection = &copy
		case section.header == "[profile.release]":
			copy := section
			releaseSection = &copy
		}
	}

	filteredDeps, depNames := hotpathFilterDependencyTable(depLines)
	subDeps := hotpathDependencySubtableNames(depSections)
	for name := range subDeps {
		depNames[name] = true
	}
	out.WriteString("[dependencies]\n")
	if strings.TrimSpace(filteredDeps) != "" {
		out.WriteString(hotpathAbsolutePaths(filteredDeps, crateDir))
		out.WriteByte('\n')
	}
	out.WriteString("hotpath = { version = \"0.33\", features = [\"hotpath\", \"hotpath-alloc\"] }\n")
	if !depNames["serde"] {
		out.WriteString("serde = \"1\"\n")
	}
	if !depNames["serde_json"] {
		out.WriteString("serde_json = \"1\"\n")
	}
	out.WriteByte('\n')

	for _, section := range depSections {
		if section.header == "[dependencies.hotpath]" {
			continue
		}
		if strings.TrimSpace(hotpathAbsolutePaths(strings.Join(section.lines, "\n"), crateDir)) == "" {
			continue
		}
		out.WriteString(section.header + "\n")
		out.WriteString(strings.TrimRight(hotpathAbsolutePaths(strings.Join(section.lines, "\n"), crateDir), "\n") + "\n\n")
	}
	for _, section := range targetSections {
		out.WriteString(section.header + "\n")
		out.WriteString(strings.TrimRight(hotpathAbsolutePaths(strings.Join(section.lines, "\n"), crateDir), "\n") + "\n\n")
	}
	if featureSection != nil {
		out.WriteString("[features]\n")
		out.WriteString(strings.TrimRight(strings.Join(featureSection.lines, "\n"), "\n") + "\n\n")
	}
	if releaseSection != nil {
		out.WriteString("[profile.release]\n")
		out.WriteString(strings.TrimRight(strings.Join(releaseSection.lines, "\n"), "\n") + "\n\n")
	}
	return packageName, strings.TrimRight(out.String(), "\n") + "\n", nil
}
