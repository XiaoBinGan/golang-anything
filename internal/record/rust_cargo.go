package record

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// The cargo harness exists because a Rust unit usually is not a file on its own: it says `use serde_json::Value;`
// or `use crate::Engine;`, and `rustc` on one file answers "unresolved import". So when the unit sits in a crate,
// the recorder builds a tiny cargo package beside it that carries the crate's own dependency table, and `cargo`
// resolves exactly what the project resolves.
//
// The package is written to `<crate>/.golang-anything/` and declares its own empty `[workspace]` table: without
// that, cargo refuses a package that sits inside a workspace without being one of its members.

const harnessDir = ".golang-anything"

// RustCrateRoot walks up from a unit to the nearest Cargo.toml that describes a package (not just a workspace).
// It is exported for `bench`, which builds the same cargo package the recorder does.
func RustCrateRoot(unitPath string) string {
	return rustCrateRoot(unitPath)
}

func rustCrateRoot(unitPath string) string {
	dir := filepath.Dir(unitPath)
	for {
		manifest := filepath.Join(dir, "Cargo.toml")
		if data, err := os.ReadFile(manifest); err == nil {
			text := string(data)
			if strings.Contains(text, "[package]") {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// dep is one line of a dependency table, kept as written plus where a `path` dependency lands.
type dep struct {
	Name string
	// Spec is the right-hand side of the table entry: a version string or an inline table.
	Spec string
}

// rustDeps reads `[dependencies]` from a manifest. Only single-line entries are read: every manifest in the wild
// that was tried writes them that way, and a multi-line entry is skipped with a note rather than guessed at.
func rustDeps(manifest string) ([]dep, error) {
	data, err := os.ReadFile(manifest)
	if err != nil {
		return nil, err
	}
	var out []dep
	inDeps := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inDeps = trimmed == "[dependencies]"
			continue
		}
		if !inDeps || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		name, spec, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		spec = strings.TrimSpace(spec)
		if strings.HasPrefix(spec, "{") && !strings.HasSuffix(spec, "}") {
			// A table spread over several lines: skipped, and the caller says so if the build then fails.
			continue
		}
		out = append(out, dep{Name: name, Spec: spec})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// workspaceDeps reads `[workspace.dependencies]` — the table a crate refers to with `{ workspace = true }`.
func workspaceDeps(manifest string) map[string]string {
	data, err := os.ReadFile(manifest)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	inTable := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inTable = trimmed == "[workspace.dependencies]"
			continue
		}
		if !inTable || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if name, spec, ok := strings.Cut(trimmed, "="); ok {
			out[strings.TrimSpace(name)] = strings.TrimSpace(spec)
		}
	}
	return out
}

// workspaceRoot walks up from a crate to the manifest that owns `[workspace.dependencies]`.
func workspaceRoot(crateRoot string) string {
	dir := crateRoot
	for {
		manifest := filepath.Join(dir, "Cargo.toml")
		if data, err := os.ReadFile(manifest); err == nil && strings.Contains(string(data), "[workspace.dependencies]") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

var pathInSpecOnce sync.Once
var pathInSpecCache *regexp.Regexp

// pathInSpec compiles once on first use; zero-value vars keep record init-task free.
func pathInSpec() *regexp.Regexp {
	pathInSpecOnce.Do(func() { pathInSpecCache = regexp.MustCompile(`path\s*=\s*"([^"]+)"`) })
	return pathInSpecCache
}

// rustHarnessManifest answers the generated package's Cargo.toml.
//
// Every `path = "…"` is rewritten to an absolute path, because the generated package does not sit where the crate
// does: `path = "../formats"` means "the sibling of this crate", and copying it verbatim would point at nothing.
func RustHarnessManifest(crateRoot, unitPath, binary string) (string, error) {
	return rustHarnessManifest(crateRoot, unitPath, binary)
}

func rustHarnessManifest(crateRoot, unitPath, binary string) (string, error) {
	deps, err := rustDeps(filepath.Join(crateRoot, "Cargo.toml"))
	if err != nil {
		return "", err
	}
	ws := ""
	var wsTable map[string]string
	if root := workspaceRoot(crateRoot); root != "" {
		ws = root
		wsTable = workspaceDeps(filepath.Join(root, "Cargo.toml"))
	}
	var b strings.Builder
	b.WriteString("# Generated by golang-anything to record a Rust unit with the crate's own dependencies.\n")
	b.WriteString("[package]\nname = \"" + binary + "\"\nversion = \"0.0.0\"\nedition = \"2021\"\npublish = false\n\n")
	b.WriteString("[workspace]\n\n")
	b.WriteString("[[bin]]\nname = \"" + binary + "\"\npath = \"src/main.rs\"\n\n")
	b.WriteString("[dependencies]\n")
	for _, d := range deps {
		spec := d.Spec
		if strings.Contains(spec, "workspace = true") {
			inherited, ok := wsTable[d.Name]
			if !ok {
				continue
			}
			spec = inherited
		}
		spec = pathInSpec().ReplaceAllStringFunc(spec, func(m string) string {
			rel := pathInSpec().FindStringSubmatch(m)[1]
			base := crateRoot
			if strings.Contains(d.Spec, "workspace = true") {
				base = ws
			}
			if rel == "" || strings.HasPrefix(rel, "/") || base == "" {
				return m
			}
			abs := filepath.Clean(filepath.Join(base, rel))
			return `path = "` + abs + `"`
		})
		b.WriteString(d.Name + " = " + spec + "\n")
	}
	return b.String(), nil
}
