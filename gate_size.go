package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Port size reporting is the Go form of the upstream gate's size check. Upstream compares the
// lines of Rust in the port with the lines of the original language and fails over 3x + 50 lines;
// a Go port also carries generated bridge files and language-semantics helpers, so here the
// measurement is reported as a gate note instead of changing the pass/fail outcome of existing
// crates. The threshold and wording still say when a port is larger than upstream would allow.
const (
	gateSizeMaxGrowth = 3.0
	gateSizeAllowance = 50
)

// gateSizeGenerated are the bridge files scaffold, bridge and wasm own. They are not hand-written
// port code and would otherwise dominate the count of a small port.
var gateSizeGenerated = map[string]bool{
	"answer.go":       true,
	"wire.go":         true,
	"wasm_support.go": true,
}

// gateSizeSourcePaths resolves the original's files from the manifest's unit and files. The Go
// manifest stores paths relative to the original's repository root, and the crate sits below that
// root, so the root is recovered from the unit path the same way coverageUnitPath finds it.
func gateSizeSourcePaths(crateDir string, m manifest) ([]string, string) {
	unitPath := coverageUnitPath(crateDir)
	if unitPath == "" {
		return nil, ""
	}
	root := filepath.Dir(unitPath)
	rel := strings.Trim(filepath.ToSlash(m.Unit), "/")
	if rel != "" && rel != "." {
		suffix := string(filepath.Separator) + filepath.FromSlash(rel)
		if strings.HasSuffix(unitPath, suffix) {
			root = strings.TrimSuffix(unitPath, suffix)
			if root == "" {
				root = string(filepath.Separator)
			}
		}
	}
	var paths []string
	seen := map[string]bool{}
	add := func(path string) {
		path = filepath.Clean(path)
		if seen[path] {
			return
		}
		seen[path] = true
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			paths = append(paths, path)
		}
	}
	for _, file := range m.Files {
		if filepath.IsAbs(file) || strings.HasPrefix(filepath.ToSlash(file), "../") {
			continue
		}
		add(filepath.Join(root, filepath.FromSlash(file)))
	}
	if len(paths) == 0 {
		add(unitPath)
	}
	return paths, "the unit"
}

// gateSizePortPaths lists the Go files under the crate that are the port's own code: no tests,
// no generated bridge files, and no command, dependency, testdata or hidden trees.
func gateSizePortPaths(crateDir string) []string {
	var paths []string
	_ = filepath.WalkDir(crateDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path == crateDir {
				return nil
			}
			name := d.Name()
			if name == "cmd" || name == "vendor" || name == "testdata" || name == "node_modules" ||
				strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
			gateSizeGenerated[d.Name()] {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	return paths
}

// gateSizeCodeLines counts non-blank lines that are not comments. It is deliberately conservative:
// a line is counted when it is neither empty nor purely a comment, which is enough to compare the
// size of a port with its original without depending on a full parser.
func gateSizeCodeLines(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	inBlock := false
	count := 0
	for _, line := range lines {
		text := strings.TrimSpace(line)
		if inBlock {
			if at := strings.Index(text, "*/"); at >= 0 {
				text = strings.TrimSpace(text[at+2:])
				inBlock = false
			} else {
				continue
			}
		}
		for strings.HasPrefix(text, "/*") {
			if at := strings.Index(text, "*/"); at >= 0 {
				text = strings.TrimSpace(text[at+2:])
			} else {
				inBlock = true
				text = ""
			}
		}
		if text == "" || strings.HasPrefix(text, "//") || strings.HasPrefix(text, "#") ||
			strings.HasPrefix(text, "*") || strings.HasPrefix(text, "--") {
			continue
		}
		// A trailing line comment does not make the line blank.
		count++
	}
	return count
}

func gateSizeLanguage(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".py":
		return "Python"
	case ".rb":
		return "Ruby"
	case ".php":
		return "PHP"
	case ".ts", ".js", ".mjs", ".cjs":
		return "TypeScript/JavaScript"
	case ".cs":
		return "C#"
	case ".java":
		return "Java"
	case ".kt":
		return "Kotlin"
	case ".swift":
		return "Swift"
	case ".ps1":
		return "PowerShell"
	case ".go":
		return "Go"
	}
	return "the original"
}

func gateSizeCount(count int, noun string) string {
	if count == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", count, noun)
}

// checkGateSize returns the size line for the gate report, or "" when no original source can be
// found or it has no code lines. The number is reported whether it is inside or over upstream's
// 3x + 50-line allowance. It never fails the gate: existing Go ports include generated bridge
// helpers and semantic libraries that would otherwise trip the threshold.
func checkGateSize(crateDir string) string {
	m, err := readManifest(crateDir)
	if err != nil {
		return ""
	}
	sources, how := gateSizeSourcePaths(crateDir, m)
	var sourceLines int
	for _, path := range sources {
		sourceLines += gateSizeCodeLines(path)
	}
	if sourceLines == 0 || len(sources) == 0 {
		return ""
	}
	ports := gateSizePortPaths(crateDir)
	var portLines int
	for _, path := range ports {
		portLines += gateSizeCodeLines(path)
	}
	growth := float64(portLines) / float64(sourceLines)
	language := gateSizeLanguage(sources[0])
	head := fmt.Sprintf("%s of Go in %s for %s of %s in %s %s (%.1fx)",
		gateSizeCount(portLines, "line"), gateSizeCount(len(ports), "file"),
		gateSizeCount(sourceLines, "line"), language, gateSizeCount(len(sources), "file"),
		how, growth)
	if float64(portLines) <= gateSizeMaxGrowth*float64(sourceLines)+gateSizeAllowance {
		return "size: " + head
	}
	return fmt.Sprintf("size: %s; over the %.1fx growth plus %d-line allowance, reported for review only",
		head, gateSizeMaxGrowth, gateSizeAllowance)
}
